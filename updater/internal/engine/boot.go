package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// buildBoot makes a new system's boot files: its kernel and initramfs, and, when the
// machine has Secure Boot keys in keys, a unified kernel image signed with them.
func buildBoot(root, esp, keys string, d *Deployment) error {
	paths, err := filepath.Glob(filepath.Join(root, "usr/lib/modules/*/vmlinuz"))
	if err != nil {
		return err
	}
	if len(paths) != 1 {
		return fmt.Errorf("expected exactly one candidate kernel, found %d", len(paths))
	}
	d.Kernel = filepath.Base(filepath.Dir(paths[0]))
	if err = idOK(d.Kernel); err != nil {
		return err
	}
	inside := filepath.Join(root, "boot/baseline", d.Core)
	if err = os.MkdirAll(inside, 0755); err != nil {
		return err
	}
	if err = copyFile(paths[0], filepath.Join(inside, "vmlinuz-linux")); err != nil {
		return err
	}
	if err = sandbox(root, "/usr/bin/depmod", "-a", d.Kernel); err != nil {
		return err
	}
	build := []string{"/usr/bin/mkinitcpio", "-k", d.Kernel, "-g", "/boot/baseline/" + d.Core + "/initramfs-linux.img"}
	names := []string{"vmlinuz-linux", "initramfs-linux.img"}
	signed := withSecureBoot(keys)
	if signed {
		// The same command line as the entry's: Secure Boot ignores the entry's.
		if err = durableWrite(filepath.Join(inside, "cmdline"), []byte(kernelOptions(*d)+"\n"), 0644); err != nil {
			return err
		}
		build = append(build, "-U", "/boot/baseline/"+d.Core+"/"+ukiName, "--cmdline", "/boot/baseline/"+d.Core+"/cmdline")
		names = append(names, ukiName)
	}
	if err = sandbox(root, build...); err != nil {
		return err
	}
	if signed {
		if err = os.Remove(filepath.Join(inside, "cmdline")); err != nil {
			return err
		}
		if err = sbctl(keys, "--quiet", "sign", filepath.Join(inside, ukiName)); err != nil {
			return err
		}
	}
	dst := filepath.Join(esp, "baseline", d.Core)
	if filepath.Clean(dst) != filepath.Clean(inside) {
		if err = copyTree(inside, dst); err != nil {
			return err
		}
	}
	d.BootHashes = map[string]string{}
	for _, name := range names {
		h, err := hashFile(filepath.Join(dst, name))
		if err != nil {
			return err
		}
		d.BootHashes[name] = h
	}
	return nil
}

func entryText(d Deployment) string {
	name := d.Name
	if name == "" {
		name = "Baseline Linux"
	}
	if d.BootHashes[ukiName] != "" {
		return fmt.Sprintf("title %s %s\nefi /baseline/%s/%s\noptions %s\n", name, d.ID, d.Core, ukiName, kernelOptions(d))
	}
	return fmt.Sprintf("title %s %s\nlinux /baseline/%s/vmlinuz-linux\ninitrd /baseline/%s/initramfs-linux.img\noptions %s\n", name, d.ID, d.Core, d.Core, kernelOptions(d))
}

// kernelOptions is a system's kernel command line. It is the same for its trial and
// once it is accepted, as a signed image holds it.
func kernelOptions(d Deployment) string {
	return fmt.Sprintf("root=PARTUUID=%s ro rootfstype=ext4 panic=30 baseline.deployment=%s baseline.core=%s baseline.state=%s console=tty0 console=ttyS0,115200", d.PartUUID, d.ID, d.Core, d.StateOrCore())
}
func writeBootEntry(esp string, d Deployment) error {
	return durableWrite(filepath.Join(esp, "loader/entries", "baseline-"+d.ID+".conf"), []byte(entryText(d)), 0644)
}

func publishTrial(s Store, i Installation, d Deployment) error {
	if !d.startable() {
		return errors.New("refusing activation without successful local verification")
	}
	dev, err := resolvePartition(i, d.PartUUID)
	if err != nil {
		return err
	}
	// A system that has already run here proves itself again in its trial. The
	// installer's first system has no recorded hash.
	if !d.PhysicalHealthy {
		if d.CoreHash == "" {
			return errors.New("verified core content hash is missing")
		}
		coreHash, err := hashFile(dev)
		if err != nil {
			return err
		}
		if coreHash != d.CoreHash {
			return errors.New("core content changed after verification")
		}
	}
	if _, err := resolvePartition(i, i.ESP); err != nil {
		return err
	}
	actual, err := output("findmnt", "-n", "-o", "PARTUUID", "/boot")
	if err != nil {
		return err
	}
	if !strings.EqualFold(actual, i.ESP) {
		return errors.New("mounted ESP differs from installation identity")
	}
	if len(d.BootHashes) < 2 || len(d.BootHashes) > 3 || d.BootHashes["vmlinuz-linux"] == "" || d.BootHashes["initramfs-linux.img"] == "" || len(d.BootHashes) == 3 && d.BootHashes[ukiName] == "" {
		return errors.New("incomplete verified boot artifact manifest")
	}
	bootSource := filepath.Join(s.Root, "operations", d.ID, "boot/baseline", d.Core)
	if exists(bootSource) {
		if err = bootPublicationSpace(bootSource); err != nil {
			return err
		}
	} else if err = requireSpace("/boot", 64<<10, 2, "system boot selection"); err != nil {
		return err
	}
	for name, want := range d.BootHashes {
		p := filepath.Join("/boot/baseline", d.Core, name)
		src := filepath.Join(s.Root, "operations", d.ID, "boot/baseline", d.Core, name)
		if !exists(src) {
			src = p
		}
		got, err := hashFile(src)
		if err != nil {
			return err
		}
		if got != want {
			return errors.New("boot artifact changed after verification")
		}
		if src != p {
			if err = copyFile(src, p); err != nil {
				return err
			}
		}
	}
	if err = run("sync", "-f", "/boot"); err != nil {
		return err
	}
	st, err := s.state()
	if err != nil {
		return err
	}
	if err = writeBootEntry("/boot", d); err != nil {
		return err
	}
	if err = run("sync", "-f", "/boot"); err != nil {
		return err
	}
	o, err := observeBoot()
	if err != nil {
		return err
	}
	if o.OneShot != "" && o.OneShot != entryID(st.Pending) {
		return errors.New("another boot is selected outside Baseline; previous selection retained")
	}
	j := bootJournal{Kind: "publishing", Target: d.ID, Confirmed: st.Confirmed, PreviousPending: st.Pending, PreviousFallback: st.Fallback, BootID: o.BootID}
	if err = writeJSON(journalPath(s), j); err != nil {
		return err
	}
	if err = writeJSON(trialPath(s), trialRecord{d.ID, o.BootID}); err != nil {
		return err
	}
	// Default always remains confirmed until real-machine health succeeds.
	if err = (firmwareSelection{}).setDefault(st.Confirmed); err != nil {
		return err
	}
	if err = (firmwareSelection{}).setOneShot(d.ID); err != nil {
		return err
	}
	st.Pending, st.Fallback = d.ID, st.Confirmed
	setOperationResult(&st, "scheduled", "")
	if err = s.save(st); err != nil {
		return err
	}
	return removeDurable(journalPath(s))
}

func healthChecks(s Store) (Deployment, error) {
	d, err := running(s)
	if err != nil {
		return d, err
	}
	k, err := output("uname", "-r")
	if err != nil {
		return d, err
	}
	if k != d.Kernel {
		return d, fmt.Errorf("running kernel %s differs from tested kernel %s", k, d.Kernel)
	}
	for _, unit := range []string{"systemd-networkd.service", "systemd-resolved.service", "iwd.service", "getty@tty1.service", "getty@tty2.service"} {
		if _, err = output("systemctl", "is-active", "--quiet", unit); err != nil {
			return d, fmt.Errorf("required service %s is unhealthy", unit)
		}
	}
	pkgs, err := packageInventory("/")
	if err != nil {
		return d, err
	}
	for name, version := range d.Packages {
		if pkgs[name] != version {
			return d, fmt.Errorf("candidate package database mismatch: %s", name)
		}
	}
	for _, p := range []string{"/etc", "/var", "/home", "/srv"} {
		f, err := os.CreateTemp(p, ".baseline-health-")
		if err != nil {
			return d, fmt.Errorf("required writable state %s: %w", p, err)
		}
		f.Close()
		os.Remove(f.Name())
		info, err := os.Stat(p)
		if err != nil {
			return d, err
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !info.IsDir() || !ok || owner.Uid != 0 || owner.Gid != 0 || info.Mode().Perm()&0022 != 0 {
			return d, fmt.Errorf("unsafe writable state directory %s", p)
		}
	}
	if _, err = output("/usr/bin/tmux", "-V"); err != nil {
		return d, errors.New("terminal administration baseline is incomplete")
	}
	if _, err = output("/usr/lib/baseline/baseline-sandbox", "--help"); err != nil {
		return d, errors.New("sandbox controller cannot start with the selected core libraries")
	}
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return d, err
	}
	for _, line := range strings.Split(string(passwd), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) != 7 || !strings.HasPrefix(fields[5], "/home/") {
			continue
		}
		uid, parseErr := strconv.ParseUint(fields[2], 10, 32)
		if parseErr != nil {
			return d, parseErr
		}
		info, statErr := os.Stat(fields[5])
		if statErr != nil {
			return d, fmt.Errorf("account %s has no usable home: %w", fields[0], statErr)
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !info.IsDir() || !ok || uint64(owner.Uid) != uid {
			return d, fmt.Errorf("account %s home ownership is incorrect", fields[0])
		}
		if _, err = output("runuser", "-u", fields[0], "--", "/usr/bin/test", "-w", fields[5]); err != nil {
			return d, fmt.Errorf("account %s cannot write its home", fields[0])
		}
	}
	if err = extraHealthChecks(healthDirectory, 0, cmdline()["baseline.verify"] != "", healthCheckTimeout); err != nil {
		return d, err
	}
	return d, nil
}

func health() error {
	if cmdline()["baseline.verify"] != "" {
		return nil
	}
	s := Store{Metadata}
	lock, err := s.lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	st, err := s.state()
	if err != nil {
		return err
	}
	if err = reconcileBoot(s, &st); err != nil {
		return err
	}
	var d Deployment
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		d, err = healthChecks(s)
		if err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		if st.Pending == cmdline()["baseline.deployment"] && st.Confirmed != st.Pending {
			return failTrial(s, &st, err)
		}
		return err
	}
	if st.Pending == "" || st.Pending != d.ID {
		if st.Confirmed != d.ID {
			return errors.New("healthy boot is neither confirmed nor scheduled")
		}
		d.PhysicalHealthy = true
		if err = s.put(d); err != nil {
			return err
		}
		if err = (firmwareSelection{}).setDefault(d.ID); err != nil {
			return err
		}
		return markBootHealthy(d.ID)
	}
	if !d.startable() {
		return errors.New("trial deployment lacks local QEMU verification")
	}
	o, err := observeBoot()
	if err != nil {
		return err
	}
	j := bootJournal{Kind: "confirming", Target: d.ID, Confirmed: st.Confirmed, PreviousPending: st.Pending, PreviousFallback: st.Fallback, BootID: o.BootID}
	if err = writeJSON(journalPath(s), j); err != nil {
		return err
	}
	setOperationResult(&st, "confirming", "")
	if err = s.save(st); err != nil {
		return err
	}
	if err = (firmwareSelection{}).setDefault(d.ID); err != nil {
		return err
	}
	d.PhysicalHealthy = true
	if err = s.put(d); err != nil {
		return err
	}
	st.Fallback, st.Confirmed, st.Pending = st.Confirmed, d.ID, ""
	setOperationResult(&st, "confirmed", "")
	if err = s.save(st); err != nil {
		return err
	}
	if err = removeDurable(journalPath(s)); err != nil {
		return err
	}
	if err = removeDurable(trialPath(s)); err != nil {
		return err
	}
	fmt.Println("Baseline deployment healthy and confirmed:", d.ID)
	return markBootHealthy(d.ID)
}

func markBootHealthy(id string) error {
	if err := durableWrite("/run/baseline-update/healthy", []byte(id+"\n"), 0600); err != nil {
		return err
	}
	return run("systemctl", "stop", "--no-block", "baseline-update-watchdog.timer")
}

func failTrial(s Store, st *State, cause error) error {
	if st.Pending == "" || st.Pending == st.Confirmed {
		return cause
	}
	fmt.Fprintln(os.Stderr, "Trial health failed; rebooting into the confirmed system:", cause)
	// Do not clear pending here: the next boot reconciles the consumed trial.
	setOperationResult(st, "failed", cause.Error())
	if err := s.save(*st); err != nil {
		fmt.Fprintln(os.Stderr, "Could not record trial failure:", err)
	}
	return rebootFallback(st.Confirmed, cause)
}

func rebootFallback(id string, cause error) error {
	if err := idOK(id); err != nil {
		return err
	}
	// Recovery must not depend on writable data or loader.conf. Try the UEFI
	// one-shot first, then repair the default. A full disk must not block reboot.
	if err := (firmwareSelection{}).setOneShot(id); err != nil {
		fmt.Fprintln(os.Stderr, "Could not set fallback one-shot:", err)
	}
	if err := (firmwareSelection{}).setDefault(id); err != nil {
		fmt.Fprintln(os.Stderr, "Could not repair fallback default:", err)
	}
	if err := run("systemctl", "reboot", "--no-block"); err != nil {
		return err
	}
	return cause
}

// A timer independent of the normal boot target catches a blocked health unit.
// Hardware watchdog support is additionally enabled through PID1's configuration;
// machines without a working hardware watchdog cannot recover every kernel hang.
func watchdog() error {
	c := cmdline()
	current := c["baseline.deployment"]
	if c["baseline.verify"] != "" || current == "" {
		return nil
	}
	if b, err := os.ReadFile("/run/baseline-update/healthy"); err == nil && strings.TrimSpace(string(b)) == current {
		return nil
	}
	// The default entry is always the confirmed system, so a trial is a boot of any
	// other. This needs neither the data partition nor a changed kernel command line.
	var entry string
	text, err := os.ReadFile("/boot/loader/loader.conf")
	if err == nil {
		entry, err = parseLoaderDefault(text)
	}
	if err != nil {
		// The firmware keeps the same choice, for a boot partition that failed.
		if entry, err = readLoaderEntryVariable("Default"); err != nil {
			return err
		}
	}
	fallback, err := trialFallback(entry, current)
	if err != nil || fallback == "" {
		return err
	}
	s := Store{Metadata}
	lock, err := s.lock()
	if err != nil {
		// Stop any blocked health writers before restoring boot selection.
		_ = run("systemctl", "kill", "--signal=KILL", "--kill-whom=all", "baseline-update-health.service")
		return rebootFallback(fallback, errors.New("trial health exceeded its deadline"))
	}
	defer lock.Close()
	st, err := s.state()
	if err != nil || st.Pending != current {
		// The one-shot selection was consumed before this kernel started, so
		// even unavailable data does not require changing the fallback default.
		return rebootFallback(fallback, errors.New("trial state is unavailable"))
	}
	return failTrial(s, &st, errors.New("trial exceeded its boot-health deadline"))
}

// trialFallback returns the confirmed system while another one is being tried,
// or nothing when the confirmed system itself is running.
func trialFallback(entry, current string) (string, error) {
	id := strings.TrimSuffix(strings.TrimPrefix(entry, "baseline-"), ".conf")
	if entryID(id) != entry || idOK(id) != nil {
		return "", errors.New("the default boot entry does not belong to Baseline")
	}
	if id == current {
		return "", nil
	}
	return id, nil
}

func guestVerify() error {
	if cmdline()["baseline.verify"] == "" {
		return errors.New("guest verification is available only in the isolated verifier VM")
	}
	s := Store{Metadata}
	d, err := healthChecks(s)
	if err != nil {
		return err
	}
	fmt.Printf("BASELINE_VERIFIED %s %s\n", d.ID, cmdline()["baseline.verify"])
	return nil
}
