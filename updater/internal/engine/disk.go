package engine

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// The data partition may be encrypted (LUKS2), chosen at installation. The early boot
// asks for its password, with the keyboard layout that is stored in the lock itself:
// nothing else on the disk can be read by then.

const (
	mappedData    = "baseline-data"
	keyboardToken = "7"
	swapFile      = Data + "/swap/hibernation"
	swapUnit      = "baseline-swap.service"
)

var layoutPattern = regexp.MustCompile(`^[A-Za-z0-9_.@-]+$`)

// feed runs a command that takes secrets on its standard input.
func feed(input, name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin = strings.NewReader(input)
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// encryptData locks an empty partition and returns the opened device.
func encryptData(device, password, layout string) (string, error) {
	if err := feed(password, "cryptsetup", "luksFormat", "--type", "luks2", "--batch-mode", "--key-file=-", device); err != nil {
		return "", err
	}
	if err := storeLayout(device, layout); err != nil {
		return "", err
	}
	// Telling an SSD which blocks are free is kept in the lock for every later start.
	const name = "baseline-install-data"
	if err := feed(password, "cryptsetup", "open", "--type", "luks2", "--key-file=-", "--allow-discards", "--persistent", device, name); err != nil {
		return "", err
	}
	return "/dev/mapper/" + name, nil
}

func storeLayout(device, layout string) error {
	if !layoutPattern.MatchString(layout) {
		return fmt.Errorf("invalid keyboard layout %q", layout)
	}
	token, err := json.Marshal(map[string]any{"type": "baseline-keyboard", "keyslots": []string{}, "layout": layout})
	if err != nil {
		return err
	}
	return feed(string(token), "cryptsetup", "token", "import", "--token-id", keyboardToken, "--token-replace", "--json-file=-", device)
}

// dataPartition is the partition of the running system's data, locked or not.
func dataPartition() (string, error) {
	uuid, err := os.ReadFile("/usr/lib/baseline/data-partuuid")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks("/dev/disk/by-partuuid/" + strings.TrimSpace(string(uuid)))
}

type diskStatus struct {
	Encrypted   bool   `json:"encrypted"`
	Hibernation bool   `json:"hibernation"`
	Needs       uint64 `json:"hibernation_bytes"`
}

func readDiskStatus() (diskStatus, error) {
	var s diskStatus
	_, err := os.Stat("/dev/mapper/" + mappedData)
	s.Encrypted = err == nil
	s.Hibernation = exists(swapFile)
	s.Needs, err = memoryBytes()
	return s, err
}

// memoryBytes is the machine's memory in whole GiB, as it was sold.
func memoryBytes() (uint64, error) {
	text, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	return parseMemory(string(text))
}

func parseMemory(text string) (uint64, error) {
	for _, line := range strings.Split(text, "\n") {
		var kib uint64
		if n, _ := fmt.Sscanf(line, "MemTotal: %d kB", &kib); n == 1 && kib > 0 {
			return (kib<<10 + 1<<30 - 1) >> 30 << 30, nil
		}
	}
	return 0, errors.New("the size of the memory is unknown")
}

const diskUsage = `Usage: baseline-update disk [status [--json]]
       baseline-update disk password            the old and the new one, a line each on standard input
       baseline-update disk keyboard LAYOUT     for typing the password at the start
       baseline-update disk hibernation on|off  on takes as much disk space as there is memory`

func diskCommand(args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	if err := rootOnly(); err != nil && args[0] != "--help" {
		return err
	}
	switch strings.Join(args, " ") {
	case "--help":
		fmt.Println(diskUsage)
		return nil
	case "status", "status --json":
		s, err := readDiskStatus()
		if err != nil {
			return err
		}
		if len(args) == 2 {
			return json.NewEncoder(os.Stdout).Encode(s)
		}
		fmt.Printf("Files and settings are encrypted: %t\nHibernation: %t\n", s.Encrypted, s.Hibernation)
		return nil
	case "password":
		return changeDiskPassword(os.Stdin)
	case "hibernation on":
		return hibernationOn()
	case "hibernation off":
		return hibernationOff()
	}
	if len(args) == 2 && args[0] == "keyboard" {
		device, err := lockedPartition()
		if err != nil || device == "" {
			return err
		}
		return storeLayout(device, args[1])
	}
	return errors.New(diskUsage)
}

// lockedPartition is the encrypted partition, or "" when the data is not encrypted.
func lockedPartition() (string, error) {
	if s, err := readDiskStatus(); err != nil || !s.Encrypted {
		return "", err
	}
	return dataPartition()
}

func changeDiskPassword(in io.Reader) error {
	device, err := lockedPartition()
	if err != nil {
		return err
	}
	if device == "" {
		return errors.New("this machine's disk is not encrypted")
	}
	lines := bufio.NewReader(io.LimitReader(in, 4096))
	var words [2]string
	for i := range words {
		line, err := lines.ReadString('\n')
		if err != nil && (err != io.EOF || line == "") {
			return errors.New("expected the old and the new password, a line each")
		}
		words[i] = strings.TrimSuffix(line, "\n")
	}
	if words[1] == "" || strings.ContainsAny(words[1], "\r\x00") {
		return errors.New("the new password must not be empty")
	}
	if err = feed(words[0], "cryptsetup", "open", "--test-passphrase", "--key-file=-", device); err != nil {
		return errors.New("the old password is wrong")
	}
	// Without a terminal both are read from standard input, a line each.
	return feed(words[0]+"\n"+words[1]+"\n", "cryptsetup", "luksChangeKey", "--batch-mode", device)
}

func hibernationOn() error {
	if exists(swapFile) {
		return nil
	}
	if !exists("/sys/firmware/efi/efivars") {
		return errors.New("hibernation needs a machine that started through UEFI")
	}
	size, err := memoryBytes()
	if err != nil {
		return err
	}
	var fs syscall.Statfs_t
	if err = syscall.Statfs(Data, &fs); err != nil {
		return err
	}
	const spare = 8 << 30 // an update must still fit
	if free := fs.Bavail * uint64(fs.Bsize); free < size+spare {
		return fmt.Errorf("hibernation needs %d GB of disk space and 8 GB to spare; %d GB are free", size>>30, free>>30)
	}
	if err = os.MkdirAll(filepath.Dir(swapFile), 0700); err != nil {
		return err
	}
	fresh := swapFile + ".new"
	defer os.Remove(fresh)
	if err = os.RemoveAll(fresh); err != nil {
		return err
	}
	f, err := os.OpenFile(fresh, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	err = syscall.Fallocate(int(f.Fd()), 0, 0, int64(size))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("reserving disk space: %w", err)
	}
	if _, err = output("mkswap", fresh); err != nil {
		return err
	}
	if err = os.Rename(fresh, swapFile); err != nil {
		return err
	}
	if _, err = output("systemctl", "restart", swapUnit); err != nil {
		return errors.Join(err, os.Remove(swapFile))
	}
	return nil
}

func hibernationOff() error {
	if !exists(swapFile) {
		return nil
	}
	// This fails when the memory can not take back what was moved to the disk.
	if _, err := output("systemctl", "stop", swapUnit); err != nil {
		return err
	}
	return os.Remove(swapFile)
}

// aroundHibernation makes the next start use the running system, the only one that can
// continue the hibernated programs, and puts a waiting trial back afterwards. It also
// turns hardware watchdogs off meanwhile: their timers lose their settings with the
// power, and would reset the machine shortly after it has come back.
func aroundHibernation(when string) error {
	const folder = "/run/baseline-update/hibernation/"
	switch when {
	case "pre":
		o, err := observeBoot()
		if err != nil {
			return err
		}
		timer, err := output("busctl", append([]string{"get-property"}, watchdogProperty...)...)
		if err != nil {
			return err
		}
		if err = durableWrite(folder+"watchdog", []byte(strings.TrimPrefix(timer, "t ")), 0600); err != nil {
			return err
		}
		if err = durableWrite(folder+"one-shot", []byte(o.OneShot), 0600); err != nil {
			return err
		}
		err = setWatchdog("0")
		stopWatchdogs("/dev")
		return errors.Join(err, (firmwareSelection{}).setOneShot(o.Running))
	case "post":
		defer os.RemoveAll(folder)
		timer, err := os.ReadFile(folder + "watchdog")
		if err == nil {
			err = setWatchdog(string(timer))
		}
		before, readErr := os.ReadFile(folder + "one-shot")
		if readErr != nil {
			return errors.Join(err, readErr)
		}
		return errors.Join(err, run("bootctl", "--esp-path=/boot", "set-oneshot", string(before)))
	}
	return errors.New("expected pre or post")
}

var watchdogProperty = []string{"org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager", "RuntimeWatchdogUSec"}

func setWatchdog(microseconds string) error {
	args := append([]string{"set-property"}, watchdogProperty...)
	_, err := output("busctl", append(args, "t", microseconds)...)
	return err
}

// stopWatchdogs stops every timer, those nobody uses as well: one that the firmware
// left running is kept quiet by the kernel, which does not set it up anew. Closing
// after a V is the way to stop one.
func stopWatchdogs(dev string) {
	all, _ := filepath.Glob(filepath.Join(dev, "watchdog[0-9]*"))
	for _, name := range all {
		f, err := os.OpenFile(name, os.O_WRONLY, 0)
		if err != nil {
			fmt.Fprintln(os.Stderr, "A watchdog stays on:", err)
			continue
		}
		_, err = f.WriteString("V")
		if err = errors.Join(err, f.Close()); err != nil {
			fmt.Fprintln(os.Stderr, "A watchdog stays on:", err)
		}
	}
}
