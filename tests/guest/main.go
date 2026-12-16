// Command baseline-guest runs inside a disposable Baseline test machine and checks it
// from within, so that the system itself needs no scripting language. The tests on
// the host build it, copy it in and run it with the guest agent. It checks; it never
// repairs.
//
//	baseline-guest snapshot seed|check USER MARKER   files that must outlive an update
//	baseline-guest copy-cache                        the packages kept after installing (disk password on stdin)
//	baseline-guest healthy                           whether this boot is confirmed and healthy
//	baseline-guest slot-secrets a|b                  no password in a read-only system copy
//	baseline-guest installed --user U --slot a|b     the installed system, all of it
//	baseline-guest password USER                     the user's password is the one on stdin
//	baseline-guest mirror TEXT                       write pacman's mirror list
//	baseline-guest machine                           this is a Baseline virtual machine with a disk
//	baseline-guest terminal ARGV ANSWERS SECONDS     a program in a terminal, answered as it asks
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("which check?"))
	}
	args := os.Args[2:]
	var err error
	switch os.Args[1] {
	case "snapshot":
		err = snapshot(args)
	case "copy-cache":
		err = copyCache()
	case "healthy":
		if !healthy() {
			os.Exit(1)
		}
	case "slot-secrets":
		err = slotSecrets(args)
	case "installed":
		err = installed(args)
	case "password":
		err = password(args)
	case "mirror":
		err = mirror(args)
	case "machine":
		err = machine()
	case "terminal":
		err = terminal(args)
	default:
		err = errors.New("no check named " + os.Args[1])
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "baseline-guest:", err)
	os.Exit(1)
}

func need(ok bool, format string, a ...any) {
	if !ok {
		fail(fmt.Errorf(format, a...))
	}
}

// command runs a program and gives what it printed, trimmed.
func command(name string, args ...string) (string, error) {
	var out, errs bytes.Buffer
	c := exec.Command(name, args...)
	c.Stdout, c.Stderr = &out, &errs
	if err := c.Run(); err != nil {
		text := strings.TrimSpace(errs.String())
		if text == "" {
			text = strings.TrimSpace(out.String())
		}
		return "", fmt.Errorf("%s %s failed: %v: %s", name, strings.Join(args, " "), err, text)
	}
	return strings.TrimSpace(out.String()), nil
}

func must(name string, args ...string) string {
	out, err := command(name, args...)
	if err != nil {
		fail(err)
	}
	return out
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// cmdline is the kernel's command line, the settings with a value.
func cmdline() map[string]string {
	data, _ := os.ReadFile("/proc/cmdline")
	out := map[string]string{}
	for _, f := range strings.Fields(string(data)) {
		if k, v, ok := strings.Cut(f, "="); ok {
			out[k] = v
		}
	}
	return out
}

// running is the state of updates and the deployment this boot is.
func running() (state, deployment map[string]any, err error) {
	if err = readJSON("/baseline/update/state.json", &state); err != nil {
		return
	}
	id := cmdline()["baseline.deployment"]
	if id == "" {
		return nil, nil, errors.New("missing deployment boot selection")
	}
	err = readJSON(filepath.Join("/baseline/update/deployments", id+".json"), &deployment)
	return
}

func healthy() bool {
	state, d, err := running()
	if err != nil {
		return false
	}
	pending, _ := state["pending"].(string)
	ok, _ := d["physical_healthy"].(bool)
	return state["confirmed"] == d["id"] && pending == "" && ok
}

func account(name string) (u *user.User, uid, gid int) {
	u, err := user.Lookup(name)
	if err != nil {
		fail(err)
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return u, uid, gid
}

func snapshot(args []string) error {
	need(len(args) == 3, "snapshot seed|check USER MARKER")
	mode, name, marker := args[0], args[1], args[2]
	u, uid, gid := account(name)
	paths := []string{
		filepath.Join(u.HomeDir, ".baseline-e2e-home"), "/etc/baseline/e2e-persistent.conf",
		"/var/lib/iwd/baseline-e2e-" + marker + ".psk", "/var/lib/bluetooth/baseline-e2e-marker",
		"/var/lib/systemd/rfkill/baseline-e2e-marker",
	}
	if mode == "seed" {
		for _, p := range paths {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			text, perm := marker+"\n", os.FileMode(0o644)
			if strings.HasSuffix(p, ".psk") {
				text, perm = "[Security]\nPassphrase="+marker+"\n[Settings]\nAutoConnect=false\n", 0o600
			}
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
			if err != nil {
				return err
			}
			_, err = f.WriteString(text)
			if err = errors.Join(err, f.Close(), os.Chmod(p, perm)); err != nil {
				return err
			}
			if filepath.Dir(p) == u.HomeDir {
				if err := os.Chown(p, uid, gid); err != nil {
					return err
				}
			}
		}
	}
	files := map[string]any{}
	for _, p := range append(paths, "/etc/machine-id") {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var st syscall.Stat_t
		if err := syscall.Stat(p, &st); err != nil {
			return err
		}
		files[p] = map[string]any{"sha256": digest(data), "uid": st.Uid, "gid": st.Gid, "mode": st.Mode & 0o7777}
	}
	persistent := map[string]any{"uid": uid, "gid": gid, "files": files}
	for _, file := range []string{"passwd", "shadow", "subuid", "subgid"} {
		data, err := os.ReadFile(filepath.Join("/etc", file))
		if err != nil {
			return err
		}
		var lines []string
		for _, line := range strings.Split(string(data), "\n") {
			if first, _, _ := strings.Cut(line, ":"); first == name {
				lines = append(lines, line)
			}
		}
		need(len(lines) == 1, "missing or duplicate user identity in %s", file)
		persistent[file] = digest([]byte(lines[0]))
	}
	state, d, err := running()
	if err != nil {
		return err
	}
	inventory, err := exec.Command("pacman", "-Q").Output()
	if err != nil {
		return err
	}
	var uts syscall.Utsname
	if err := syscall.Uname(&uts); err != nil {
		return err
	}
	return printJSON(map[string]any{
		"persistent": persistent,
		"running": map[string]any{"deployment": d["id"], "core": d["core"], "kernel": text(uts.Release[:]),
			"slot": d["slot"], "package_inventory": digest(inventory)},
		"state": state, "deployment": d,
	})
}

func text(b []int8) string {
	var out []byte
	for _, c := range b {
		if c == 0 {
			break
		}
		out = append(out, byte(c))
	}
	return string(out)
}

func copyCache() error {
	mount := "/mnt/baseline-e2e-cache"
	if err := os.MkdirAll(mount, 0o755); err != nil {
		return err
	}
	pass, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	device := "/dev/vda4"
	locked := exec.Command("cryptsetup", "isLuks", device).Run() == nil
	need(locked == (len(pass) > 0), "the disk is not locked as asked")
	if locked {
		c := exec.Command("cryptsetup", "open", "--key-file=-", device, "e2e-data")
		c.Stdin = bytes.NewReader(pass)
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("cryptsetup open: %v: %s", err, out)
		}
		device = "/dev/mapper/e2e-data"
		defer command("cryptsetup", "close", "e2e-data")
	}
	need(must("blkid", "-s", "LABEL", "-o", "value", device) == "baseline-data", "the data partition is not Baseline's")
	must("mount", device, mount)
	defer command("umount", mount)
	dest := filepath.Join(mount, "cache/arch")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	var manifest map[string]string
	if err := readJSON(filepath.Join(mount, "update/initial-transaction/archives.json"), &manifest); err != nil {
		return err
	}
	count := 0
	for name, want := range manifest {
		need(filepath.Base(name) == name, "a kept package names a folder: %s", name)
		data, err := os.ReadFile(filepath.Join(dest, name))
		if err != nil {
			return err
		}
		need(digest(data) == want, "cache changed after authenticated install")
		_, err = os.Stat(filepath.Join(dest, name) + ".sig")
		need(err == nil, "missing authenticated archive signature")
		count++
	}
	need(count > 0, "no verified install archives found")
	must("sync", "-f", mount)
	return printJSON(map[string]int{"retained_archives": count})
}

func slotSecrets(args []string) error {
	need(len(args) == 1, "slot-secrets a|b")
	mount := "/run/baseline-e2e-slot"
	if err := os.MkdirAll(mount, 0o755); err != nil {
		return err
	}
	must("mount", "-o", "ro", "/dev/disk/by-partlabel/baseline-"+args[0], mount)
	defer command("umount", mount)
	for _, name := range []string{"shadow", "gshadow"} {
		data, err := os.ReadFile(filepath.Join(mount, "etc", name))
		if err != nil {
			return err
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			fields := strings.Split(line, ":")
			need(len(fields) > 1 && fields[1] == "!*", "a credential is stored in the system slot: %s", name)
		}
	}
	_, err := os.Stat(filepath.Join(mount, "etc/shadow-"))
	need(errors.Is(err, os.ErrNotExist), "a backup of the passwords is in the system slot")
	return nil
}

// password checks the user's password with the system's own checker, run as that
// user, so that no hash is read here.
func password(args []string) error {
	need(len(args) == 1, "password USER")
	_, uid, gid := account(args[0])
	pass, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	pass = bytes.TrimRight(pass, "\n")
	c := exec.Command("/usr/bin/unix_chkpwd", args[0], "nullok")
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	c.Stdin = bytes.NewReader(append(pass, 0))
	if err := c.Run(); err != nil {
		return errors.New("installed password differs from supplied credential")
	}
	fmt.Println("Supplied account password verified without exposing its value.")
	return nil
}

func mirror(args []string) error {
	need(len(args) == 1, "mirror TEXT")
	p := "/etc/pacman.d/mirrorlist"
	if err := os.WriteFile(p, []byte(args[0]), 0o644); err != nil {
		return err
	}
	return os.Chmod(p, 0o644)
}

func machine() error {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return err
	}
	need(strings.Contains(string(data), "ID=baselinelinux"), "not a Baseline system")
	virt, _ := command("systemd-detect-virt", "--vm")
	need(virt == "qemu" || virt == "kvm", "not a virtual machine: %q", virt)
	need(must("lsblk", "-dn", "-o", "TYPE", "/dev/vda") == "disk", "no disk at /dev/vda")
	return nil
}

func installed(args []string) error {
	f := flag.NewFlagSet("installed", flag.ExitOnError)
	name := f.String("user", "", "the user made at installation")
	slot := f.String("slot", "", "a or b")
	dns := f.String("dns-name", "archive.archlinux.org", "a name to look up")
	offline := f.Bool("expect-no-network", false, "require only loopback and no routes instead of checking DNS")
	f.Parse(args)
	need(*name != "" && (*slot == "a" || *slot == "b"), "installed --user U --slot a|b")
	core, err := os.ReadFile("/usr/lib/baseline/core-id")
	need(err == nil && os.Geteuid() == 0, "run as root inside a freshly installed Baseline test guest")
	evidence := map[string]any{}
	id := strings.TrimSpace(string(core))
	got, _ := os.ReadFile("/usr/lib/baseline/slot")
	need(strings.TrimSpace(string(got)) == *slot, "expected slot %s, found %s", *slot, got)
	kernel := must("uname", "-r")
	evidence["core"], evidence["slot"], evidence["kernel"] = id, *slot, kernel
	need(cmdline()["baseline.core"] == id, "kernel command line and immutable core identity differ")
	state, d, err := running()
	if err != nil {
		return err
	}
	need(d["kernel"] == kernel, "running kernel differs from deployment manifest")
	pending, _ := state["pending"].(string)
	need(state["confirmed"] == d["id"] && pending == "", "boot was not automatically confirmed")
	ok, _ := d["physical_healthy"].(bool)
	need(ok, "initial/trial boot lacks physical health evidence")
	evidence["deployment"] = d["id"]
	options := strings.Split(must("findmnt", "-n", "-o", "OPTIONS", "/"), ",")
	need(slices.Contains(options, "ro") && !slices.Contains(options, "rw"), "core root is writable")
	partuuid, _ := d["partuuid"].(string)
	need(strings.EqualFold(must("findmnt", "-n", "-o", "PARTUUID", "/"), partuuid), "running partition differs from deployment")
	varSource := must("findmnt", "-n", "-o", "FSROOT", "--target", "/var/lib/pacman")
	generation, _ := d["state_generation"].(string)
	if generation == "" {
		generation = id
	}
	need(strings.Contains(varSource, "/state/cores/"+generation+"/var"), "pacman database is not private to this deployment")
	evidence["var_source"] = varSource
	for _, p := range []string{"/etc", "/var", "/home", "/srv"} {
		f, err := os.CreateTemp(p, ".baseline-state-check-")
		if err != nil {
			return err
		}
		f.Close()
		os.Remove(f.Name())
	}
	for _, p := range []string{"/etc", "/var", "/home", "/srv", "/etc/passwd"} {
		var st syscall.Stat_t
		if err := syscall.Stat(p, &st); err != nil {
			return err
		}
		need(st.Uid == 0 && st.Mode&0o022 == 0, "unsafe machine path ownership/mode: %s", p)
	}
	u, uid, _ := account(*name)
	need(uid != 0, "administrator account must not be root")
	var st syscall.Stat_t
	need(syscall.Stat(u.HomeDir, &st) == nil && int(st.Uid) == uid, "home missing, or not the user's")
	must("runuser", "-u", *name, "--", "/usr/bin/bash", "-c", `test -r /etc/passwd && test -w "$HOME"`)
	must("sudo", "-l", "-U", *name)
	must("pacman", "-Qk", "linux", "bash", "systemd")
	for _, s := range []string{"systemd-networkd", "systemd-resolved", "iwd", "getty@tty1", "getty@tty2", "systemd-timesyncd"} {
		must("systemctl", "is-active", "--quiet", s+".service")
	}
	start := "terminal"
	var definition map[string]any
	if readJSON("/usr/lib/baseline/distro.json", &definition) == nil {
		if s, ok := definition["start"].(string); ok && s != "" {
			start = s
		}
	}
	target := map[string]string{"terminal": "multi-user.target", "graphical": "graphical.target"}[start]
	need(must("systemctl", "get-default") == target, "this system must start %s", start)
	if *offline {
		entries, err := os.ReadDir("/sys/class/net")
		if err != nil {
			return err
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		routes := must("ip", "-o", "route", "show")
		need(slices.Equal(names, []string{"lo"}), "unexpected network interfaces: %v", names)
		need(routes == "", "unexpected network routes: %s", routes)
		evidence["network"] = map[string]any{"interfaces": names, "routes": []string{}}
	} else {
		must("getent", "ahosts", *dns)
		evidence["dns"] = *dns
	}
	evidence["packages"] = strings.Split(must("pacman", "-Q", "linux", "bash", "systemd"), "\n")
	evidence["result"] = "passed"
	return printJSON(evidence)
}

// terminal runs a program in a terminal of its own, answers what it asks, in order,
// and prints all it showed. It ends as the program does, or with 99 when a question
// never came.
func terminal(args []string) error {
	need(len(args) == 3, "terminal ARGV ANSWERS SECONDS")
	var argv []string
	var answers [][2]string
	if err := errors.Join(json.Unmarshal([]byte(args[0]), &argv), json.Unmarshal([]byte(args[1]), &answers)); err != nil {
		return err
	}
	limit, err := strconv.ParseFloat(args[2], 64)
	if err != nil {
		return err
	}
	ptm, tty, err := openPTY()
	if err != nil {
		return err
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdin, c.Stdout, c.Stderr = tty, tty, tty
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := c.Start(); err != nil {
		return err
	}
	tty.Close()
	output := make(chan []byte)
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := ptm.Read(buf)
			if n > 0 {
				output <- slices.Clone(buf[:n])
			}
			if err != nil {
				close(output)
				return
			}
		}
	}()
	var seen, all []byte
	end := time.After(time.Duration(limit * float64(time.Second)))
	timedOut := false
read:
	for {
		select {
		case data, ok := <-output:
			if !ok {
				break read
			}
			seen, all = append(seen, data...), append(all, data...)
		case <-time.After(200 * time.Millisecond):
		case <-end:
			timedOut = true
			c.Process.Kill()
			break read
		}
		if len(answers) > 0 {
			if _, after, ok := bytes.Cut(seen, []byte(answers[0][0])); ok {
				seen = after
				time.Sleep(300 * time.Millisecond)
				ptm.Write([]byte(answers[0][1]))
				answers = answers[1:]
			}
		}
	}
	c.Wait()
	os.Stdout.Write(all)
	if timedOut && len(answers) == 0 {
		os.Exit(-1 & 0xff)
	}
	if len(answers) > 0 {
		os.Exit(99)
	}
	os.Exit(c.ProcessState.ExitCode() & 0xff)
	return nil
}

// openPTY opens a terminal pair: the side this program holds, and the one the program
// in it gets.
func openPTY() (ptm, tty *os.File, err error) {
	ptm, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	var unlock int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, ptm.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		return nil, nil, e
	}
	var n uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, ptm.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		return nil, nil, e
	}
	tty, err = os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	return ptm, tty, err
}
