package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func command(ctx context.Context, name string, args ...string) error {
	c := exec.CommandContext(ctx, name, args...)
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s failed: %w", name, err)
	}
	return nil
}
func output(name string, args ...string) (string, error) {
	b, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(b)))
	}
	return strings.TrimSpace(string(b)), nil
}
func run(name string, args ...string) error { return command(context.Background(), name, args...) }
func exists(p string) bool                  { _, err := os.Stat(p); return err == nil }
func copyTree(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	return run("rsync", "-aHAX", "--numeric-ids", src+"/", dst+"/")
}
func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	return run("cp", "--reflink=auto", "--preserve=all", "--no-dereference", "--", src, dst)
}
func rootOnly() error {
	if os.Geteuid() != 0 {
		return errors.New("run this command as root (sudo baseline-update)")
	}
	return nil
}
func cmdline() map[string]string {
	b, _ := os.ReadFile("/proc/cmdline")
	m := map[string]string{}
	for _, arg := range strings.Fields(string(b)) {
		k, v, ok := strings.Cut(arg, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}

func Main(args []string) error {
	if len(args) > 0 && (args[0] == "--help" || args[0] == "help" || args[0] == "-h") {
		fmt.Println("Usage: baseline-update [status [--json]|back] [--yes]\n\n  (no command)  Build a new system from the latest packages, check it in a virtual\n                machine and use it from the next restart\n  back          Return to the system used before the last update\n  status        Show the systems on this machine\n  disk          Show or change encryption and hibernation, see disk --help\n  secure-boot   Show Secure Boot, or give the firmware this machine's keys\n\nThe running system and sandboxed apps are never modified.")
		return nil
	}
	if len(args) > 0 && strings.HasPrefix(args[0], "internal-") {
		intent := args[0]
		args = args[1:]
		if intent == "internal-distro" { // the build runs this as an ordinary user
			return checkDistro(args)
		}
		if err := rootOnly(); err != nil {
			return err
		}
		switch intent {
		case "internal-init":
			fs := flag.NewFlagSet(intent, flag.ContinueOnError)
			root := fs.String("root", "", "installation root")
			disk := fs.String("disk", "", "installation disk")
			slot := fs.String("slot", "a", "initial slot")
			if err := fs.Parse(args); err != nil {
				return err
			}
			return initialize(*root, *disk, *slot)
		case "internal-install":
			return install(args)
		case "internal-health":
			return health()
		case "internal-verify":
			return guestVerify()
		case "internal-watchdog":
			return watchdog()
		case "internal-hibernate":
			if len(args) != 1 {
				return errors.New("expected pre or post")
			}
			return aroundHibernation(args[0])
		default:
			return errors.New("unknown internal command")
		}
	}
	if len(args) > 0 && args[0] == "disk" {
		return diskCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "disks" {
		return disksCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "secure-boot" {
		return secureBootCommand(args[1:])
	}
	intent, asJSON := "system", false
	for _, arg := range args {
		switch arg {
		case "--json":
			asJSON = true
		case "--yes":
			assumeYes = true
		case "status":
			if intent != "system" {
				return errors.New("choose one command")
			}
			intent = "status"
		case "back":
			if intent != "system" {
				return errors.New("choose one command")
			}
			intent = "back"
		default:
			return errors.New("expected status, back or --yes")
		}
	}
	if asJSON && intent != "status" {
		return errors.New("--json is for status")
	}
	if intent == "status" && assumeYes {
		return errors.New("--yes has no meaning for status")
	}
	s := Store{Metadata}
	st, err := s.state()
	if err != nil {
		return err
	}
	if intent == "status" && asJSON {
		return statusJSON(s, st)
	}
	if intent == "status" {
		return status(s, st)
	}
	if err := rootOnly(); err != nil {
		return err
	}
	lock, err := s.lockAfterStart(startCheck, time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	st, err = s.state()
	if err != nil {
		return err
	}
	if err = reconcileBoot(s, &st); err != nil {
		return err
	}
	if intent == "back" {
		return goBack(s, st)
	}
	err = update(s, st, intent)
	if errors.Is(err, errNothingNew) {
		fmt.Println("baseline-update:", err)
		return nil
	}
	return err
}

func status(s Store, st State) error {
	fmt.Println("Baseline system updates")
	for _, r := range []struct{ label, id string }{{"Running", cmdline()["baseline.deployment"]}, {"Confirmed", st.Confirmed}, {"Next boot", st.Pending}, {"Fallback", st.Fallback}} {
		if r.id == "" {
			continue
		}
		d, err := s.deployment(r.id)
		if err != nil {
			return err
		}
		fmt.Printf("  %s: system %s (slot %s, kernel %s)\n", r.label, d.Core, d.Slot, d.Kernel)
	}
	if st.Operation != nil {
		fmt.Printf("  Operation: %s — %s\n", st.Operation.Intent, st.Operation.Phase)
		if st.Operation.Error != "" {
			fmt.Println("  Last error:", st.Operation.Error)
		}
	}
	if st.Pending != "" {
		fmt.Println("  Ready for your next reboot; successful boot health checks confirm it automatically.")
	}
	return nil
}

type systemInfo struct {
	Kernel  string    `json:"kernel"`
	Created time.Time `json:"created"`
}

// statusJSON is the status for other programs, such as system-config.
func statusJSON(s Store, st State) error {
	var out struct {
		Running  *systemInfo `json:"running,omitempty"`
		Next     *systemInfo `json:"next,omitempty"`
		Previous *systemInfo `json:"previous,omitempty"`
		Working  bool        `json:"working"`
		Phase    string      `json:"phase,omitempty"`
		Error    string      `json:"error,omitempty"`
	}
	runningID := cmdline()["baseline.deployment"]
	info := func(id string) (*systemInfo, error) {
		if id == "" {
			return nil, nil
		}
		d, err := s.deployment(id)
		return &systemInfo{d.Kernel, d.Created}, err
	}
	var err error
	if out.Running, err = info(runningID); err != nil {
		return err
	}
	if out.Next, err = info(st.Pending); err != nil {
		return err
	}
	// Only a system that "back" would accept is offered as the previous one.
	if previous, backErr := previousSystem(s, st, runningID); backErr == nil {
		out.Previous = &systemInfo{previous.Kernel, previous.Created}
	}
	if op := st.Operation; op != nil {
		out.Phase, out.Error = op.Phase, op.Error
		switch op.Phase {
		case "preparing", "writing inactive core", "verifying in local QEMU":
			out.Working = true
		}
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func running(s Store) (Deployment, error) {
	id := cmdline()["baseline.deployment"]
	if id == "" {
		return Deployment{}, errors.New("not booted from a generation installation; legacy mutation is unsupported")
	}
	d, err := s.deployment(id)
	if err != nil {
		return d, err
	}
	b, err := os.ReadFile("/usr/lib/baseline/core-id")
	if err != nil || strings.TrimSpace(string(b)) != d.Core {
		return d, errors.New("running immutable core identity does not match deployment")
	}
	actual, err := output("findmnt", "-n", "-o", "PARTUUID", "/")
	if err != nil {
		return d, err
	}
	if !strings.EqualFold(actual, d.PartUUID) {
		return d, errors.New("running root partition differs from deployment")
	}
	opts, err := output("findmnt", "-n", "-o", "OPTIONS", "/")
	if err != nil {
		return d, err
	}
	if !strings.Contains(","+opts+",", ",ro,") {
		return d, errors.New("running core is writable; reliable verification requires an immutable root")
	}
	return d, nil
}

var assumeYes bool

func reviewPlan(before, after map[string]string) bool {
	fmt.Println("Proposed system update:")
	for _, name := range sortedKeys(after) {
		switch {
		case before[name] == "":
			fmt.Printf("  add %s %s\n", name, after[name])
		case before[name] != after[name]:
			fmt.Printf("  %s: %s -> %s\n", name, before[name], after[name])
		}
	}
	for _, name := range sortedKeys(before) {
		if _, ok := after[name]; !ok {
			fmt.Println("  remove", name)
		}
	}
	return confirm("Prepare this update? [y/N] ")
}

func confirm(question string) bool {
	if assumeYes {
		return true
	}
	fmt.Print(question)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	return err == nil && (strings.EqualFold(strings.TrimSpace(line), "y") || strings.EqualFold(strings.TrimSpace(line), "yes"))
}

func phase(s Store, st *State, name string) error {
	st.Operation.Phase = name
	fmt.Println("baseline-update:", name)
	return s.save(*st)
}

func update(s Store, st State, intent string) (result error) {
	i, err := s.installation()
	if err != nil {
		return err
	}
	r, err := running(s)
	if err != nil {
		return err
	}
	if !r.PhysicalHealthy {
		return errors.New("initial boot health has not passed; inspect baseline-update-health.service before updating")
	}
	if err = checkBootSelection(st); err != nil {
		return err
	}
	if st.Operation != nil && st.Operation.Phase == "publishing" {
		return errors.New("interrupted boot publication requires reconciliation before another update")
	}
	// The exclusive updater lock proves no prior constructor is still running.
	// Publication has its own journal; abandoned pre-publication work is failed
	// before artifact cleanup so it cannot remain protected as a live transaction.
	if st.Operation != nil {
		switch st.Operation.Phase {
		case "preparing", "writing inactive core", "verifying in local QEMU":
			st.Operation.Phase = "failed"
			st.Operation.Error = "Previous construction was interrupted before publication; boot selections retained."
			if err = s.save(st); err != nil {
				return err
			}
		}
	}
	if err = cleanupObsoleteArtifacts(s, st, r.ID); err != nil {
		return err
	}
	selected := r
	if st.Pending != "" {
		selected, err = s.deployment(st.Pending)
		if err != nil {
			return err
		}
	}
	if st.Pending == r.ID {
		return errors.New("this deployment is awaiting physical health assessment; previous configuration remains protected")
	}
	slot, err := s.coreTarget(st, r)
	if err != nil {
		return err
	}
	if err = checkTools(); err != nil {
		return err
	}
	if err = requireSpace(Data, 4<<30, 100000, "update construction and verification"); err != nil {
		return err
	}
	op := Operation{ID: newID(), Intent: intent, Phase: "preparing", Started: time.Now().UTC()}
	st.Operation = &op
	if err = s.save(st); err != nil {
		return err
	}
	defer func() {
		if result != nil {
			st.Operation.Error = result.Error()
			if st.Operation.Phase != "publishing" {
				st.Operation.Phase = "failed"
			}
			_ = s.save(st)
		}
	}()
	work := filepath.Join(s.Root, "operations", op.ID)
	if err = os.MkdirAll(work, 0700); err != nil {
		return err
	}
	if err = recordOperationWorkspace(work, op); err != nil {
		return err
	}
	distro, err := readDistro("/" + distroFile)
	if err != nil {
		return err
	}
	d := Deployment{Schema: Schema, Name: distro.Name, ID: op.ID, Core: op.ID, Slot: slot, PartUUID: i.Slots[slot], Packages: selected.Packages, BootHashes: selected.BootHashes, Created: time.Now().UTC()}
	d.State = op.ID
	if err = prepareCore(s, &st, i, &d, selected, work, intent); err != nil {
		return err
	}
	if err = cannotVerify(); err != nil {
		fmt.Println("baseline-update: skipping the virtual machine check:", err)
		fmt.Println("  The new system is still tried once at the next restart, and this one returns if it fails.")
		d.VerificationSkipped = true
	} else {
		if err = phase(s, &st, "verifying in local QEMU"); err != nil {
			return err
		}
		if err = verifyVM(s, i, &d, work); err != nil {
			return err
		}
		d.Verified = true
	}
	if err = s.put(d); err != nil {
		return err
	}
	if err = phase(s, &st, "publishing"); err != nil {
		return err
	}
	if err = publishTrial(s, i, d); err != nil {
		return err
	}
	st.Pending = d.ID
	st.Fallback = st.Confirmed
	st.Operation.Phase = "scheduled"
	if err = s.save(st); err != nil {
		return err
	}
	fmt.Println("The new system is ready. Restart when it suits you; the current one stays available.")
	return nil
}

func checkBootSelection(st State) error {
	observation, err := observeBoot()
	if err != nil {
		return err
	}
	if observation.OneShot != "" && observation.OneShot != entryID(st.Pending) {
		return errors.New("another boot is selected outside Baseline; refusing to replace a core or change the boot selection")
	}
	if err = checkDefaultSelection(entryID(st.Confirmed)); err != nil {
		return fmt.Errorf("cannot establish the protected default boot selection: %w", err)
	}
	return nil
}

func checkTools() error {
	for _, n := range []string{"pacman", "bwrap", "unshare", "setpriv", "rsync", "mkfs.ext4", "mkfs.fat", "sgdisk", "bootctl", "bsdtar", "sbctl"} {
		if _, err := exec.LookPath(n); err != nil {
			return fmt.Errorf("required updater tool %s is missing", n)
		}
	}
	return nil
}

// cannotVerify explains why this machine cannot start the new system in a VM.
func cannotVerify() error {
	if _, err := exec.LookPath("qemu-system-x86_64"); err != nil {
		return errors.New("QEMU is not installed")
	}
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return errors.New("this machine has no hardware virtualization, or it is turned off in the firmware")
	}
	return f.Close()
}
