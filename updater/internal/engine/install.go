package engine

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func install(args []string) error {
	distro, err := readDistro("/" + imageDistroFile)
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("baseline-install", flag.ContinueOnError)
	disk := fs.String("disk", "", "disk to erase")
	user := fs.String("user", "user", "administrator account")
	var machine machineSettings
	fs.StringVar(&machine.Hostname, "hostname", distro.Defaults.Hostname, "name of the machine")
	fs.StringVar(&machine.Language, "language", "C.UTF-8", "language of programs, such as en_US.UTF-8")
	fs.StringVar(&machine.Keyboard, "keyboard", "us", "keyboard layout of the terminal")
	fs.StringVar(&machine.Zone, "timezone", "UTC", "time zone, such as Europe/Paris")
	encrypt := fs.Bool("encrypt", false, "encrypt files and settings; the disk password begins as the account's")
	passwordStdin := fs.Bool("password-stdin", false, "read account password from stdin")
	yes := fs.Bool("yes", false, "explicitly authorize erasing the selected disk")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *disk == "" || !*yes {
		return errors.New("fresh installation requires --disk /dev/DEVICE and explicit --yes after reviewing the disk")
	}
	if !regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}$`).MatchString(*user) {
		return errors.New("invalid user name")
	}
	// The installer image has the same choices as the system it installs.
	if err := machine.check("/"); err != nil {
		return err
	}
	if !*passwordStdin {
		return errors.New("provide the initial user password with --password-stdin; root login stays locked")
	}
	password, err := bufio.NewReader(io.LimitReader(os.Stdin, 4096)).ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	password = strings.TrimSuffix(password, "\n")
	if password == "" || strings.ContainsAny(password, "\r\x00") {
		return errors.New("initial user password must be nonempty and contain no control delimiters")
	}
	diskPath, err := filepath.EvalSymlinks(*disk)
	if err != nil {
		return err
	}
	kind, err := output("lsblk", "-n", "-d", "-o", "TYPE", diskPath)
	if err != nil || kind != "disk" {
		return errors.New("target must be an explicit whole disk")
	}
	mounts, err := output("lsblk", "-n", "-r", "-o", "MOUNTPOINTS", diskPath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(mounts) != "" {
		return errors.New("target disk contains mounted filesystems or swap; refusing to wipe it")
	}
	sizeText, err := output("blockdev", "--getsize64", diskPath)
	if err != nil {
		return err
	}
	var size int64
	if _, err = fmt.Sscan(sizeText, &size); err != nil {
		return err
	}
	if size < distro.minimumDisk() {
		return fmt.Errorf("%s needs a disk of at least %d GiB", distro.Name, distro.minimumDisk()>>30)
	}
	fmt.Println("Erasing explicitly selected installation disk:", diskPath)
	if err = run("sgdisk", "--zap-all", diskPath); err != nil {
		return err
	}
	system := fmt.Sprintf("+%dG", distro.Disk.SystemGiB)
	if err = run("sgdisk", "-n", "1:0:+1G", "-t", "1:EF00", "-c", "1:baseline-esp", "-n", "2:0:"+system, "-t", "2:8300", "-c", "2:baseline-a", "-n", "3:0:"+system, "-t", "3:8300", "-c", "3:baseline-b", "-n", "4:0:0", "-t", "4:8300", "-c", "4:baseline-data", diskPath); err != nil {
		return err
	}
	if err = run("partprobe", diskPath); err != nil {
		return err
	}
	if err = run("udevadm", "settle"); err != nil {
		return err
	}
	i, err := discover(diskPath)
	if err != nil {
		return err
	}
	parts := map[string]string{}
	for key, uuid := range map[string]string{"esp": i.ESP, "a": i.Slots["a"], "b": i.Slots["b"], "data": i.Data} {
		p, err := resolvePartition(i, uuid)
		if err != nil {
			return err
		}
		if key == "data" && *encrypt {
			if p, err = encryptData(p, password, machine.Keyboard); err != nil {
				return err
			}
			defer func() { _ = run("cryptsetup", "close", filepath.Base(p)) }()
		}
		parts[key] = p
		if key == "esp" {
			err = run("mkfs.fat", "-F32", p)
		} else {
			args := []string{"-F", "-L", "baseline-" + key}
			if key == "data" {
				args = append(args, dataFormat...)
			}
			err = run("mkfs.ext4", append(args, p)...)
		}
		if err != nil {
			return err
		}
	}
	runtime, err := os.MkdirTemp("/run", "baseline-install-")
	if err != nil {
		return err
	}
	// Remove only empty mountpoint directories during cleanup. A recursive
	// removal must never cross into the selected disk if an unmount fails.
	defer os.Remove(runtime)
	dataMount := filepath.Join(runtime, "data")
	root := filepath.Join(runtime, "root")
	for _, path := range []string{dataMount, root} {
		if err = os.MkdirAll(path, 0755); err != nil {
			return err
		}
	}
	defer os.Remove(dataMount)
	defer os.Remove(root)
	if err = run("mount", parts["data"], dataMount); err != nil {
		return err
	}
	defer func() { _ = run("umount", dataMount) }()
	work, err := os.MkdirTemp(dataMount, ".baseline-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	cache := filepath.Join(dataMount, "cache/arch")
	fmt.Println("Preparing fresh complete system installation; logs:", work)
	fmt.Println("Authenticated package cache:", cache)
	archives, err := acquireOffline(work, cache, "/usr/share/baseline/offline-install")
	if err != nil {
		return err
	}
	if err = run("mount", parts["a"], root); err != nil {
		return err
	}
	defer func() { _ = run("umount", "-R", root) }()
	// Assemble directly in the selected system slot. The live ISO's RAM-backed
	// overlay is deliberately not used for either the tree or package archives.
	if err = assemble(root, work, archives, false); err != nil {
		return err
	}
	if err = checkOwnPrograms(root); err != nil {
		return err
	}
	if err = sandbox(root, "/usr/bin/useradd", "--create-home", "--groups", "wheel", "--shell", "/bin/bash", *user); err != nil {
		return err
	}
	hash, err := hashPassword(root, filepath.Join(runtime, "etc"), *user, password)
	if err != nil {
		return fmt.Errorf("setting initial password failed: %w", err)
	}
	if err = sandbox(root, "/usr/bin/passwd", "--lock", "root"); err != nil {
		return err
	}
	for p, content := range map[string]string{"etc/sudoers.d/baseline-wheel": "%wheel ALL=(ALL:ALL) ALL\n", "etc/systemd/network/20-baseline.network": "# system-config: default\n[Match]\nName=en* eth* wl*\n[Network]\nDHCP=yes\n", "etc/iwd/main.conf": "[General]\nEnableNetworkConfiguration=false\n", "usr/lib/os-release": distro.osRelease()} {
		mode := os.FileMode(0644)
		if strings.Contains(p, "sudoers") {
			mode = 0440
		}
		if err = durableWrite(filepath.Join(root, p), []byte(content), mode); err != nil {
			return err
		}
	}
	if err = machine.write(root); err != nil {
		return err
	}
	if err = sandbox(root, "/usr/bin/systemd-machine-id-setup"); err != nil {
		return err
	}
	for _, p := range []string{"boot", "baseline"} {
		if err = os.MkdirAll(filepath.Join(root, p), 0755); err != nil {
			return err
		}
	}
	if err = run("mount", "-o", "umask=0077", parts["esp"], filepath.Join(root, "boot")); err != nil {
		return err
	}
	if err = run("mount", "--bind", dataMount, filepath.Join(root, "baseline")); err != nil {
		return err
	}
	if err = copyTree(filepath.Join(root, "home"), filepath.Join(root, "baseline/home")); err != nil {
		return err
	}
	if err = copyTree(filepath.Join(root, "srv"), filepath.Join(root, "baseline/srv")); err != nil {
		return err
	}
	if err = run("bootctl", "--esp-path="+filepath.Join(root, "boot"), "--no-variables", "install"); err != nil {
		return err
	}
	// The machine's own Secure Boot keys: they sign its loader and every system.
	keys := filepath.Join(root, secureBootKeys)
	if err = makeSecureBootKeys(keys); err != nil {
		return err
	}
	if err = signLoader(keys, filepath.Join(root, "boot")); err != nil {
		return err
	}
	if err = initialize(root, diskPath, "a"); err != nil {
		return err
	}
	if err = setCredential(filepath.Join(root, "baseline/state/etc-overrides/shadow"), *user, hash); err != nil {
		return err
	}
	if err = copyTree("/usr/share/baseline/repository", filepath.Join(root, ownRepository)); err != nil {
		return err
	}
	transaction := filepath.Join(root, "baseline/update/initial-transaction")
	for _, name := range []string{"archives.json", "repositories.json", "package-urls.txt"} {
		if err = copyFile(filepath.Join(work, name), filepath.Join(transaction, name)); err != nil {
			return err
		}
	}
	if err = os.RemoveAll(work); err != nil {
		return err
	}
	if err = run("sync", "-f", dataMount); err != nil {
		return err
	}
	// Firmware in setup mode takes the keys now, and enforces Secure Boot from the
	// next start. Otherwise the machine starts as before, ready for later.
	if setupMode() {
		if err = sbctl(keys, "enroll-keys", "--microsoft"); err != nil {
			return fmt.Errorf("the firmware did not take the Secure Boot keys: %w", err)
		}
		fmt.Println("Secure Boot is on: the firmware starts only what this machine signed.")
	}
	fmt.Println(distro.Name+" is installed. Remove the installer and reboot; log in as", *user)
	return nil
}

// dataFormat prepares the data partition for per-sandbox disk limits. Adding this
// to a partition that is already in use needs an offline conversion.
var dataFormat = []string{"-O", "quota,project", "-E", "quotatype=prjquota"}

// hashPassword runs the new system's own password tool on a copy of /etc in
// memory, so that the hash is never written to the unencrypted system slot.
func hashPassword(root, scratch, user, password string) (string, error) {
	if err := os.Mkdir(scratch, 0700); err != nil {
		return "", err
	}
	defer os.Remove(scratch)
	if err := run("mount", "-t", "tmpfs", "-o", "mode=0700,size=64M", "tmpfs", scratch); err != nil {
		return "", err
	}
	defer func() { _ = run("umount", scratch) }()
	copied := filepath.Join(scratch, "etc")
	if err := copyTree(filepath.Join(root, "etc"), copied); err != nil {
		return "", err
	}
	if err := run("mount", "--bind", copied, filepath.Join(root, "etc")); err != nil {
		return "", err
	}
	c := sandboxCommand(context.Background(), root, "/usr/bin/chpasswd")
	c.Stdin = strings.NewReader(user + ":" + password + "\n")
	c.Stderr = os.Stderr
	err := c.Run()
	if unmountErr := run("umount", filepath.Join(root, "etc")); err == nil {
		err = unmountErr
	}
	if err != nil {
		return "", err
	}
	shadow, err := os.ReadFile(filepath.Join(copied, "shadow"))
	if err != nil {
		return "", err
	}
	fields := strings.Split(accountNames(string(shadow))[user], ":")
	if len(fields) < 2 || !strings.HasPrefix(fields[1], "$") {
		return "", errors.New("the password tool did not store a password")
	}
	return fields[1], nil
}
