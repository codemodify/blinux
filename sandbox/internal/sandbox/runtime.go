package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type launchRequest struct {
	Root        string      `json:"root"`
	Data        string      `json:"data"`
	Permissions Permissions `json:"permissions"`
	Args        []string    `json:"args"`
	Runtime     string      `json:"runtime"`
	Wayland     string      `json:"wayland"`
	Term        string      `json:"term"`
	Ready       string      `json:"ready"`
	Own         []string    `json:"own,omitempty"`
	Log         string      `json:"log,omitempty"`
	// System runs on the system's own software.
	System bool `json:"system,omitempty"`
	// Shared is the folder all runs of the sandbox share as their runtime folder,
	// and SharedTmp as /tmp, so that a program started again finds the one already
	// running and hands over to it, as it would outside, instead of both opening
	// the same profile.
	Shared    string `json:"shared,omitempty"`
	SharedTmp string `json:"shared_tmp,omitempty"`
	// Import is a folder of the person's that the run sees, read-only, at /mnt/import.
	Import string `json:"import,omitempty"`
}

type runResult struct {
	Error string `json:"error,omitempty"`
	Exit  int    `json:"exit"`
}

func (m *Manager) unitPrefix(name string) string {
	h := sha256.Sum256([]byte(m.Store))
	return "system-sandbox-" + hex.EncodeToString(h[:4]) + "-" + name + "-"
}
func userCommand(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }
func (m *Manager) units(name string) ([]string, error) {
	out, err := userCommand("systemctl", "--user", "list-units", "--all", "--plain", "--no-legend", m.unitPrefix(name)+"*.service").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("a running systemd user manager is required: %w: %s", err, out)
	}
	var units []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && strings.HasPrefix(f[0], m.unitPrefix(name)) && (f[2] == "active" || f[2] == "activating" || f[2] == "deactivating") {
			units = append(units, f[0])
		}
	}
	return units, nil
}

// ended reports whether a unit has no processes left: inactive, failed or gone.
func ended(unit string) bool {
	out, err := userCommand("systemctl", "--user", "show", unit, "--property=ActiveState").Output()
	if err != nil {
		return false
	}
	state := strings.TrimSpace(strings.TrimPrefix(string(out), "ActiveState="))
	return state == "inactive" || state == "failed"
}

func stopUnits(units []string) error {
	for _, u := range units {
		out, err := userCommand("systemctl", "--user", "kill", "--signal=SIGTERM", "--kill-whom=all", u).CombinedOutput()
		if err != nil && !ended(u) { // a unit that ended on its own since it was listed is stopped
			return fmt.Errorf("graceful stop %s: %w: %s", u, err, out)
		}
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		alive := false
		for _, u := range units {
			out, err := userCommand("systemctl", "--user", "show", u, "--property=ControlGroup,LoadState,ActiveState").Output()
			if err != nil {
				return fmt.Errorf("cannot establish shutdown state for %s: %w", u, err)
			}
			props := map[string]string{}
			for _, line := range strings.Split(string(out), "\n") {
				kv := strings.SplitN(line, "=", 2)
				if len(kv) == 2 {
					props[kv[0]] = kv[1]
				}
			}
			if props["LoadState"] == "not-found" || props["ActiveState"] == "inactive" {
				continue
			}
			cg := props["ControlGroup"]
			if cg != "" {
				b, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", cg, "cgroup.events"))
				if errors.Is(err, os.ErrNotExist) {
					alive = true
					continue
				}
				if errors.Is(err, syscall.ENODEV) {
					continue // removed while it was read: empty
				}
				if err != nil {
					return fmt.Errorf("cannot verify cgroup empty: %w", err)
				}
				if strings.Contains(string(b), "populated 1") {
					alive = true
				}
			} else {
				alive = true
			}
		}
		if !alive {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("programs did not exit after SIGTERM within 15 seconds; operation aborted without force-killing")
}
func (m *Manager) ensureIdle(name string) error {
	units, err := m.units(name)
	if err != nil {
		return err
	}
	if len(units) == 0 {
		return nil
	}
	fmt.Fprintln(m.Out, "Running sandbox units (including descendant/background processes):")
	for _, u := range units {
		fmt.Fprintln(m.Out, " ", u)
		c := userCommand("systemctl", "--user", "status", u, "--no-pager", "--lines=0")
		c.Stdout = m.Out
		c.Stderr = m.Out
		c.Run()
	}
	if err = m.confirm("Ask these programs to stop before continuing? Unsaved work may be lost."); err != nil {
		return err
	}
	return stopUnits(units)
}

func (m *Manager) run(name string, args []string, background bool) error {
	return m.runWith(name, args, background, "")
}

// importInto copies the folder source, from outside, into the sandbox's home, at dest
// below it. The copy is made inside the sandbox: what the sandbox has put in its home,
// links included, can only lead to its own files.
func (m *Manager) importInto(name, source, dest string) error {
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("import copies a folder: " + source)
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return err
	}
	dest = filepath.Clean("/" + dest)
	target := filepath.Join("/home/sandbox", dest)
	return m.runWith(name, []string{"/bin/sh", "-c", `mkdir -p "$1" && cp -R /mnt/import/. "$1"/`, "import", target}, false, source)
}

func (m *Manager) runWith(name string, args []string, background bool, importDir string) error {
	if len(args) == 0 {
		return errors.New("run requires a command")
	}
	// Two apps started together: the second waits for the first to be started.
	lock, err := m.lockWait(name, 30*time.Second)
	if err != nil {
		return err
	}
	defer func() { unlock(lock) }()
	meta, err := m.read(name)
	if err != nil {
		return err
	}
	if _, err = m.units(name); err != nil {
		return err
	}
	if !meta.System && meta.Permissions.Wayland {
		// What a program installed into the home since the last start.
		if err = m.saveWithLaunchers(&meta); err != nil {
			return err
		}
	}
	id := token()
	control := filepath.Join(m.Store, ".work", "run-"+id)
	if err = os.Mkdir(control, 0700); err != nil {
		return err
	}
	req := launchRequest{Root: m.root(meta), Data: filepath.Join(m.dir(name), "data"), Permissions: meta.Permissions, Args: args, Runtime: os.Getenv("XDG_RUNTIME_DIR"), Wayland: os.Getenv("WAYLAND_DISPLAY"), Term: os.Getenv("TERM"), Ready: filepath.Join(control, "ready"), Import: importDir}
	if meta.App != nil {
		req.Own = meta.App.Own
	}
	req.System = meta.System
	if filepath.IsAbs(req.Runtime) {
		if req.Shared, err = sharedRuntime(req.Runtime, m.unitPrefix(name)); err != nil {
			return err
		}
		if req.SharedTmp, err = sharedRuntime(req.Runtime, m.unitPrefix(name)+"tmp"); err != nil {
			return err
		}
	} else if meta.System {
		return fmt.Errorf("a system app needs the session's runtime folder")
	}
	if meta.Permissions.Wayland {
		// An app that cannot be read has no names.
		entries, _ := m.sandboxEntries(meta)
		req.Own = append(append([]string(nil), req.Own...), ownNames(entries)...)
	}
	limits := defaultLimits
	if meta.Limits != nil {
		limits = *meta.Limits
	}
	if err = limits.valid(); err != nil {
		return err
	}
	if background {
		req.Log, err = m.prepareLog(name, id)
		if err != nil {
			return err
		}
	}
	if err = writeJSON(filepath.Join(control, "request.json"), req); err != nil {
		return err
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil {
		return err
	}
	unit := m.unitPrefix(name) + id + ".service"
	systemdArgs := []string{"--user", "--quiet", "--collect", "--service-type=exec", "--unit=" + unit, "--expand-environment=no", "--property=ExitType=cgroup", "--property=KillMode=control-group", "--property=SendSIGKILL=no", "--property=TimeoutStopSec=15s", "--property=UMask=0077"}
	systemdArgs = append(systemdArgs, limits.properties()...)
	if background {
		systemdArgs = append(systemdArgs, "--no-block")
	} else {
		systemdArgs = append(systemdArgs, "--wait")
		if hasTerminal() {
			systemdArgs = append(systemdArgs, "--pty")
		} else {
			systemdArgs = append(systemdArgs, "--pipe")
		}
	}
	systemdArgs = append(systemdArgs, "--", binary, "__runtime", filepath.Join(control, "request.json"))
	c := userCommand("systemd-run", systemdArgs...)
	c.Stdout = m.Out
	c.Stderr = m.Out
	if m.Err != nil {
		c.Stderr = m.Err
	}
	if !background {
		c.Stdin = m.In
	}
	if err = c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	if background {
		if err = <-done; err != nil {
			return err
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for !exists(req.Ready) {
		if b, e := os.ReadFile(filepath.Join(control, "result.json")); e == nil {
			var result runResult
			if json.Unmarshal(b, &result) == nil && result.Error != "" {
				if !background {
					// The reason, and the unit's exit status, which the command passes on.
					if err = <-done; err != nil {
						return fmt.Errorf("%s (%w)", result.Error, err)
					}
				}
				return errors.New(result.Error)
			}
		}
		if !background {
			select {
			case err = <-done:
				return err
			default:
			}
		}
		if time.Now().After(deadline) {
			stopUnits([]string{unit})
			return errors.New("sandbox runtime did not become ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	unlock(lock)
	lock = nil
	if background {
		time.Sleep(75 * time.Millisecond)
		if b, e := os.ReadFile(filepath.Join(control, "result.json")); e == nil {
			var result runResult
			if json.Unmarshal(b, &result) == nil && result.Error != "" {
				return errors.New(result.Error)
			}
		}
		fmt.Fprintf(m.Out, "Background unit: %s\nUse status/logs/stop %s. Cross-logout persistence follows the user manager; no startup at boot was enabled.\n", unit, name)
		return nil
	}
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	select {
	case err = <-done:
		if !meta.System && meta.Permissions.Wayland {
			// What the program installed into the home, as App Katalog does.
			if e := m.export(name); e != nil {
				fmt.Fprintln(os.Stderr, "system-sandbox: the launcher's entries:", e)
			}
		}
		return err
	case <-sigs:
		stopErr := stopUnits([]string{unit})
		if stopErr != nil {
			return stopErr
		}
		return <-done
	}
}

func runtimeMain(path string) (retErr error) {
	defer func() {
		r := runResult{}
		if retErr != nil {
			r.Error = retErr.Error()
			r.Exit = 1
			var e *exec.ExitError
			if errors.As(retErr, &e) {
				r.Exit = e.ExitCode()
			}
		}
		writeJSON(filepath.Join(filepath.Dir(path), "result.json"), r)
	}()
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var r launchRequest
	if err = json.Unmarshal(b, &r); err != nil {
		return err
	}
	if _, err = networkPolicy(r.Permissions.Network); err != nil {
		return err
	}
	filter, err := seccompFile()
	if err != nil {
		return err
	}
	defer filter.Close()
	root := []string{"--ro-bind", r.Root, "/"}
	if r.System {
		root = systemRoot()
	}
	args := append([]string{"--unshare-all", "--uid", "1000", "--gid", "1000", "--cap-drop", "ALL"}, root...)
	tmp := []string{"--tmpfs", "/tmp"}
	if r.SharedTmp != "" {
		tmp = []string{"--bind", r.SharedTmp, "/tmp"}
	}
	args = append(args, "--proc", "/proc", "--dev", "/dev")
	args = append(args, tmp...)
	args = append(args, "--tmpfs", "/run", "--tmpfs", "/var/tmp", "--bind", filepath.Join(r.Data, "home"), "/home/sandbox", "--bind", filepath.Join(r.Data, "state"), "/var/lib/system-sandbox", "--bind", filepath.Join(r.Data, "cache"), "/var/cache/system-sandbox", "--clearenv", "--setenv", "PATH", "/usr/local/bin:/usr/bin", "--setenv", "HOME", "/home/sandbox", "--setenv", "USER", "sandbox", "--setenv", "LOGNAME", "sandbox", "--setenv", "LANG", "C.UTF-8", "--setenv", "XDG_CONFIG_HOME", "/home/sandbox/.config", "--setenv", "XDG_DATA_HOME", "/home/sandbox/.local/share", "--setenv", "XDG_STATE_HOME", "/var/lib/system-sandbox", "--setenv", "XDG_CACHE_HOME", "/var/cache/system-sandbox", "--setenv", "XDG_RUNTIME_DIR", "/run/user/1000", "--chdir", "/home/sandbox", "--seccomp", "3")
	if r.Shared != "" {
		args = append(args, "--bind", r.Shared, "/run/user/1000")
	} else {
		args = append(args, "--perms", "0700", "--dir", "/run/user/1000")
	}
	args = append(args, "--tmpfs", "/mnt", "--tmpfs", "/sys")
	if r.Import != "" {
		args = append(args, "--ro-bind", r.Import, "/mnt/import")
	}
	// GNOME programs keep their settings in a file in their home. The desktop's
	// settings service is out of reach, and without this nothing would be saved.
	args = append(args, "--setenv", "GSETTINGS_BACKEND", "keyfile")
	if r.Term != "" {
		args = append(args, "--setenv", "TERM", r.Term)
	}
	// Its own system has no time zone file, and cannot be given one: it is read-only.
	if zone, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(zone, "/zoneinfo/"); ok {
			args = append(args, "--setenv", "TZ", name)
		}
	}
	var grantFiles []*os.File
	defer func() {
		for _, f := range grantFiles {
			f.Close()
		}
	}()
	for _, grant := range r.Permissions.Folders {
		if err = validateGrant(grant); err != nil {
			return err
		}
		f, err := grantDirectory(grant.Source)
		if err != nil {
			return err
		}
		grantFiles = append(grantFiles, f)
		flag := "--ro-bind-fd"
		if grant.Write {
			flag = "--bind-fd"
		}
		args = append(args, flag, strconv.Itoa(6+len(grantFiles)), grant.Target)
	}
	work := filepath.Dir(path)
	var rules []string
	if r.Permissions.Wayland && (len(r.Own) > 0 || !usesGTK(r.Root)) {
		if st, err := os.Stat(filepath.Join(r.Runtime, "bus")); err == nil && st.Mode()&os.ModeSocket != 0 {
			rules = append(rules, lookRules...)
			rules = append(rules, shareRules...)
			rules = append(rules, trayRules...)
		}
	}
	if r.Permissions.Notifications || len(r.Own) > 0 || len(rules) > 0 {
		if r.Permissions.Notifications {
			rules = append(rules, "--talk=org.freedesktop.Notifications")
		}
		for _, name := range r.Own {
			if !busPattern.MatchString(name) {
				return fmt.Errorf("invalid bus name %q", name)
			}
			rules = append(rules, "--own="+name)
		}
		proxy, done, err := startProxy(r.Runtime, filepath.Join(work, "session-bus"), rules)
		if err != nil {
			return err
		}
		defer func() { proxy.Process.Kill(); <-done }()
		args = append(args, "--ro-bind", filepath.Join(work, "session-bus"), "/run/user/1000/bus", "--setenv", "DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus")
	}
	if r.Permissions.Wayland && r.System {
		args = append(args, goframeworkLook()...)
	}
	// Without a display, as in a service or on a text console, a program starts without
	// windows, as it would outside: the grant allows the screen, it does not need one.
	if r.Permissions.Wayland && r.Wayland != "" {
		if r.Runtime == "" || filepath.Base(r.Wayland) != r.Wayland {
			return errors.New("Wayland grant requires a local named Wayland socket in this session")
		}
		sock := filepath.Join(r.Runtime, r.Wayland)
		st, err := os.Stat(sock)
		if err != nil || st.Mode()&os.ModeSocket == 0 {
			return errors.New("Wayland socket unavailable")
		}
		args = append(args, "--ro-bind", sock, "/run/user/1000/wayland-0", "--setenv", "WAYLAND_DISPLAY", "wayland-0", "--setenv", "XDG_SESSION_TYPE", "wayland")
		// The system's letters, lent read-only beside the sandbox's own: an app with a
		// window needs no copy of its own (a system app has the system's /usr already).
		if st, err := os.Stat(filepath.Join(r.Root, hostFonts)); err == nil && st.IsDir() && !r.System {
			args = append(args, "--ro-bind", "/usr/share/fonts", "/"+hostFonts)
		}
		if prefersDark() {
			look := filepath.Join(work, "look")
			if err = writeLook(look); err != nil {
				return err
			}
			args = append(args, "--ro-bind", look, "/run/system-sandbox-look", "--setenv", "XDG_CONFIG_DIRS", "/run/system-sandbox-look:/etc/xdg")
		}
	}
	if r.Permissions.Audio || r.Permissions.Microphone {
		// Without the microphone, the sound server's socket that refuses recording
		// (pipewire/system-sandbox-sound-only.conf). The microphone comes with playing.
		sock := filepath.Join(r.Runtime, "pulse/native")
		if !r.Permissions.Microphone {
			sock = filepath.Join(r.Runtime, "pulse/sound-only")
		}
		st, err := os.Stat(sock)
		if err == nil && st.Mode()&os.ModeSocket != 0 {
			args = append(args, "--ro-bind", sock, "/run/user/1000/pulse/native", "--setenv", "PULSE_SERVER", "unix:/run/user/1000/pulse/native")
		} else {
			fmt.Fprintln(os.Stderr, "system-sandbox: this session's sound service has no", filepath.Base(sock), "socket; starting without sound")
		}
	}
	if r.Permissions.GPU {
		nodes, _ := filepath.Glob("/dev/dri/renderD*")
		if len(nodes) == 0 {
			fmt.Fprintln(os.Stderr, "system-sandbox: this machine has no graphics acceleration; starting without it")
		}
		for _, node := range nodes {
			args = append(args, "--dev-bind", node, node)
			args = append(args, deviceDescription(node)...)
		}
	}
	if r.Permissions.Camera {
		// V4L2's nodes: each camera's picture, and the media controller that sets it up.
		video, _ := filepath.Glob("/dev/video*")
		media, _ := filepath.Glob("/dev/media*")
		if len(video) == 0 {
			fmt.Fprintln(os.Stderr, "system-sandbox: this machine has no camera now; starting without one")
		}
		for _, node := range append(video, media...) {
			args = append(args, "--dev-bind", node, node)
			args = append(args, deviceDescription(node)...)
		}
	}
	infoR, infoW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer infoR.Close()
	blockR, blockW, err := os.Pipe()
	if err != nil {
		infoW.Close()
		return err
	}
	defer blockW.Close()
	dns, err := os.CreateTemp("", "system-sandbox-dns-")
	if err != nil {
		return err
	}
	os.Remove(dns.Name())
	defer dns.Close()
	dns.WriteString("nameserver 10.0.2.3\noptions timeout:2 attempts:1\n")
	dns.Seek(0, 0)
	self, err := os.Executable()
	if err != nil {
		return err
	}
	gate := filepath.Join(filepath.Dir(self), "system-sandbox-init")
	if _, err = os.Stat(gate); err != nil {
		return errors.New("mandatory system-sandbox-init gate is missing")
	}
	startFile := filepath.Join(filepath.Dir(path), "start")
	if err = os.WriteFile(startFile, []byte("waiting\n"), 0400); err != nil {
		return err
	}
	namespaceReady := filepath.Join(filepath.Dir(path), "namespace-ready")
	if err = os.WriteFile(namespaceReady, nil, 0600); err != nil {
		return err
	}
	args = append(args, "--ro-bind", gate, "/run/system-sandbox-init", "--ro-bind", startFile, "/run/system-sandbox-start")
	args = append(args, "--bind", namespaceReady, "/run/system-sandbox-namespace-ready")
	args = append(args, "--info-fd", "4", "--block-fd", "5", "--ro-bind-data", "6", "/etc/resolv.conf")
	args = append(args, "--")
	args = append(args, "/run/system-sandbox-init")
	args = append(args, r.Args...)
	c := exec.Command("bwrap", args...)
	c.ExtraFiles = []*os.File{filter, infoW, blockR, dns}
	c.ExtraFiles = append(c.ExtraFiles, grantFiles...)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if r.Log != "" {
		f, e := os.OpenFile(r.Log, os.O_WRONLY|os.O_APPEND, 0600)
		if e != nil {
			return e
		}
		defer f.Close()
		w := &boundedLog{file: f}
		c.Stdout = w
		c.Stderr = w
	}
	if err = c.Start(); err != nil {
		infoW.Close()
		blockR.Close()
		return err
	}
	infoW.Close()
	blockR.Close()
	finished := make(chan struct{})
	var ended error
	go func() { ended = c.Wait(); close(finished) }()
	wait := func() error { <-finished; return ended }
	complete := false
	defer func() {
		if !complete {
			c.Process.Kill()
			wait()
		}
	}()
	infoR.SetReadDeadline(time.Now().Add(15 * time.Second))
	var info struct {
		PID int `json:"child-pid"`
	}
	if err = json.NewDecoder(infoR).Decode(&info); err != nil {
		return fmt.Errorf("sandbox setup failed: %w", err)
	}
	if info.PID <= 0 {
		return errors.New("sandbox namespace PID missing")
	}
	child, err := os.FindProcess(info.PID)
	if err != nil {
		return err
	}
	defer child.Release()
	defer func() {
		if !complete {
			child.Kill()
		}
	}()
	if _, err = blockW.Write([]byte{1}); err != nil {
		return err
	}
	blockW.Close()
	deadline := time.Now().Add(15 * time.Second)
	for {
		contents, e := os.ReadFile(namespaceReady)
		if e != nil {
			return e
		}
		if string(contents) == "ready\n" {
			break
		}
		if string(contents) == "missing\n" {
			err = wait()
			complete = true
			return fmt.Errorf("command not found in this sandbox: %s: %w", r.Args[0], err)
		}
		select {
		case <-finished:
			return fmt.Errorf("the sandbox could not be set up, its log says why: %w", ended)
		default:
		}
		if time.Now().After(deadline) {
			return errors.New("sandbox namespace setup did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	helper, err := startNetwork(info.PID, r.Permissions.Network)
	if err != nil {
		return err
	}
	if helper != nil {
		defer helper.Close()
	}
	if err = os.WriteFile(r.Ready, []byte(strconv.Itoa(info.PID)), 0600); err != nil {
		return err
	}
	if err = os.Chmod(startFile, 0600); err != nil {
		return err
	}
	if err = os.WriteFile(startFile, []byte("start\n"), 0400); err != nil {
		return err
	}
	if err = os.Chmod(startFile, 0400); err != nil {
		return err
	}
	err = wait()
	complete = true
	return err
}

// deviceDescription shares what graphics drivers read to learn which card this is: the
// card's own folder in /sys and the link that leads to it, not the rest of /sys.
func deviceDescription(node string) []string {
	var st syscall.Stat_t
	if syscall.Stat(node, &st) != nil {
		return nil
	}
	link := fmt.Sprintf("/sys/dev/char/%d:%d", (st.Rdev>>8)&0xfff, st.Rdev&0xff|(st.Rdev>>12)&0xfff00)
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return nil
	}
	card, err := filepath.EvalSymlinks(filepath.Join(target, "device"))
	if err != nil || !strings.HasPrefix(card, "/sys/devices/") {
		return nil
	}
	return []string{"--ro-bind", card, card, "--symlink", target, link}
}

func validateGrant(g Grant) error {
	home, inHome := strings.CutPrefix(g.Target, "/home/sandbox/")
	inHome = inHome && home != "" && !strings.ContainsAny(home, "/") && !strings.HasPrefix(home, ".")
	if !filepath.IsAbs(g.Source) || filepath.Clean(g.Source) != g.Source || !(strings.HasPrefix(g.Target, "/mnt/") || inHome) || filepath.Clean(g.Target) != g.Target {
		return errors.New("folder grant needs an absolute source and a clean /mnt/NAME or /home/sandbox/NAME destination")
	}
	resolved, err := filepath.EvalSymlinks(g.Source)
	if err != nil {
		return err
	}
	if resolved != g.Source {
		return errors.New("symlink sources are not accepted for folder grants")
	}
	st, err := os.Stat(g.Source)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("folder grant source must be a directory")
	}
	return nil
}
