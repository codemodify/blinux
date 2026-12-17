package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// System apps are installed in the system by its packages, and updated with it. Each
// still runs in an environment of its own: the system's software read-only, a private
// home, and only the access it was given. Their environments hold no software.

// systemFiles is where the system's software is read from; a test has its own.
var systemFiles = "/"

// installedPackages says which of the packages the system has.
var installedPackages = func(pkgs []string) error {
	out, err := exec.Command("pacman", append([]string{"-Q", "--"}, pkgs...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("not installed in the system: %s", out)
	}
	return nil
}

// addSystem makes the environment of a system app. With ask, the access is shown and
// confirmed first, as for any app; a default app of the system is added without asking.
func (m *Manager) addSystem(name string, profile *Profile, access []string, ask bool) error {
	if access == nil {
		access = defaultAccess()
	}
	p, err := accessPermissions(access)
	if err != nil {
		return err
	}
	for _, pkg := range profile.Packages {
		if !packagePattern.MatchString(pkg) {
			return fmt.Errorf("invalid package name %q", pkg)
		}
	}
	if err = installedPackages(profile.Packages); err != nil {
		return fmt.Errorf("%s: %w", profile.Title, err)
	}
	lock, err := m.lock(name)
	if err != nil {
		return err
	}
	defer unlock(lock)
	if exists(m.dir(name)) {
		return fmt.Errorf("sandbox %s already exists; refusing to overwrite", name)
	}
	if ask {
		fmt.Fprintf(m.Out, "%s is part of the system.\nIt may use: %s.\n", profile.Title, describeAccess(access))
		if err = m.confirm("Give " + profile.Title + " this access?"); err != nil {
			return err
		}
	}
	limits := appLimits
	if profile.Limits != nil {
		limits = *profile.Limits
	}
	meta := Metadata{Schema: schema, Name: name, Created: time.Now().UTC(), Generation: "system", System: true,
		Permissions: p, Limits: &limits,
		App: &App{Name: name, Title: profile.Title, Own: profile.Own, Start: profile.Start, Packages: profile.Packages}}
	// Made entirely under .work, then published with one rename, as other environments.
	work := filepath.Join(m.Store, ".work", name+"-"+token())
	for _, d := range []string{"", "generations", "data", "data/home", "data/state", "data/cache", "logs"} {
		if err = os.MkdirAll(filepath.Join(work, d), 0700); err != nil {
			removeTree(work)
			return err
		}
	}
	if err = writeJSON(filepath.Join(work, "metadata.json"), meta); err == nil {
		err = os.Rename(work, m.dir(name))
	}
	if err != nil {
		removeTree(work)
		return err
	}
	if err = syncDirectory(m.Store); err != nil {
		return err
	}
	if err = m.saveWithLaunchers(&meta); err != nil {
		fmt.Fprintln(m.Out, "The app could not be added to the launcher:", err)
	}
	fmt.Fprintf(m.Out, "%s: added, with %s.\n", name, describeAccess(access))
	return nil
}

// defaults adds every default app of the system that this user does not have yet. An
// app the user deleted is added again: the system's defaults are the user's starting
// point, and its own launcher would otherwise start it unconfined.
func (m *Manager) defaults() error {
	failed := 0
	for _, n := range profileNames() {
		p, err := readProfile(n)
		if err != nil || p == nil || !p.System || !p.Default {
			continue
		}
		if exists(m.dir(n)) || installedPackages(p.Packages) != nil {
			continue
		}
		if err = m.addSystem(n, p, nil, false); err != nil {
			fmt.Fprintln(m.Out, n, "FAILED:", err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d default apps were not added", failed)
	}
	return nil
}

// systemEtc is what of /etc a system app reads: how programs are found and linked,
// letters, certificates, names of users and machines, file types. Nothing more of the
// machine's settings, and none of its secrets.
var systemEtc = []string{"ld.so.cache", "ld.so.conf", "ld.so.conf.d", "fonts", "ssl", "ca-certificates", "pki",
	"passwd", "group", "nsswitch.conf", "host.conf", "hosts", "gai.conf", "machine-id", "os-release", "xdg",
	"mime.types", "mailcap", "locale.conf", "vulkan", "drirc", "gtk-3.0", "gtk-4.0", "libva.conf", "pipewire"}

// systemRoot is the root of a system app: the system's software, read-only.
func systemRoot() []string {
	args := []string{"--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/bin", "/sbin",
		"--symlink", "usr/lib", "/lib", "--symlink", "usr/lib", "/lib64", "--dir", "/etc"}
	for _, name := range systemEtc {
		if _, err := os.Lstat(filepath.Join("/etc", name)); err == nil {
			args = append(args, "--ro-bind", filepath.Join("/etc", name), filepath.Join("/etc", name))
		}
	}
	return args
}

// sharedRuntime is the runtime folder that one app's runs share, in the user's own.
func sharedRuntime(runtime, prefix string) (string, error) {
	if !filepath.IsAbs(runtime) {
		return "", fmt.Errorf("a system app needs the session's runtime folder")
	}
	dir := filepath.Join(runtime, "baseline-sandbox", prefix)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, os.Chmod(dir, 0700)
}

// goframeworkLook lets a goframework app follow the desktop's look, read-only: the file
// that the desktop gives every such program.
func goframeworkLook() []string {
	home, err := os.UserHomeDir()
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		if err != nil {
			return nil
		}
		config = filepath.Join(home, ".config")
	}
	look := filepath.Join(config, "goframework-desktop-ui", "look.json")
	if st, err := os.Lstat(look); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	return []string{"--ro-bind", look, "/home/sandbox/.config/goframework-desktop-ui/look.json"}
}
