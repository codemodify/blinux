package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", src)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func prepareTrust(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for _, n := range []string{"pubring.gpg", "trustdb.gpg"} {
		if err := copyFile(filepath.Join("/etc/pacman.d/gnupg", n), filepath.Join(dir, n), 0600); err != nil {
			return fmt.Errorf("initialized host Arch public keyring required: %w", err)
		}
	}
	return os.WriteFile(filepath.Join(dir, "gpg.conf"), []byte("no-auto-key-retrieve\nno-auto-check-trustdb\n"), 0600)
}
func mirrors() ([]string, error) {
	b, err := os.ReadFile("/etc/pacman.d/mirrorlist")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Server") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				u := strings.TrimSpace(parts[1])
				if strings.HasPrefix(u, "https://") && strings.Contains(u, "$repo") {
					out = append(out, u)
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no HTTPS official-repository mirrors configured")
	}
	if len(out) > 5 {
		out = out[:5]
	}
	return out, nil
}

func runEngine(work string, req engineRequest, stdout, stderr io.Writer) (Plan, error) {
	var plan Plan
	if err := writeJSON(filepath.Join(work, "request.json"), req); err != nil {
		return plan, err
	}
	result := filepath.Join(work, "result")
	if err := os.MkdirAll(result, 0700); err != nil {
		return plan, err
	}
	binary, err := os.Executable()
	if err != nil {
		return plan, err
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil {
		return plan, err
	}
	root := filepath.Join(work, "root")
	// A sandbox has no service manager. Package scripts that talk to one are told that
	// all is well, unless the sandbox has the real program.
	args := []string{"bwrap", "--unshare-ipc", "--unshare-uts", "--unshare-pid", "--hostname", "system-installer", "--tmpfs", "/", "--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/bin", "/sbin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib", "/lib64", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/run", "--tmpfs", "/tmp", "--dir", "/etc", "--symlink", "/proc/self/mounts", "/etc/mtab", "--ro-bind", "/etc/ssl", "/etc/ssl", "--ro-bind", "/etc/ca-certificates", "/etc/ca-certificates", "--bind", root, "/target", "--proc", "/target/proc", "--dev", "/target/dev", "--tmpfs", "/target/run", "--symlink", "/usr/bin/true", "/target/run/system-sandbox/systemctl", "--tmpfs", "/target/tmp", "--bind", filepath.Join(work, "keyring"), "/keyring", "--bind", filepath.Join(work, "cache"), "/cache", "--ro-bind", filepath.Join(work, "request.json"), "/request", "--bind", result, "/result", "--ro-bind", binary, "/engine", "--ro-bind", filepath.Join(work, "files"), "/files", "--clearenv", "--setenv", "PATH", "/usr/bin:/run/system-sandbox", "--setenv", "HOME", "/tmp", "--setenv", "LANG", "C.UTF-8", "--chdir", "/"}
	if req.Phase == "apply" || req.Operation == "remove" {
		args = append(args, "--unshare-net")
	} else {
		r, err := filepath.EvalSymlinks("/etc/resolv.conf")
		if err != nil {
			return plan, err
		}
		args = append(args, "--ro-bind", r, "/etc/resolv.conf")
	}
	args = append(args, "--", "/engine", "__engine")
	c := namespaceCommand(args...)
	c.Stdout = stdout
	c.Stderr = stderr
	if err = c.Run(); err != nil {
		return plan, fmt.Errorf("isolated package %s failed: %w", req.Phase, err)
	}
	b, err := os.ReadFile(filepath.Join(result, "plan.json"))
	if err != nil {
		return plan, err
	}
	err = json.Unmarshal(b, &plan)
	return plan, err
}

func (m *Manager) showPlan(name string, p Plan) {
	fmt.Fprintf(m.Out, "Package plan for %s:\n", name)
	for _, name := range p.Explicit {
		fmt.Fprintln(m.Out, "  mark explicitly installed:", name)
	}
	for _, c := range p.Add {
		if c.Old != "" {
			fmt.Fprintf(m.Out, "  upgrade %-25s %s -> %s\n", c.Name, c.Old, c.New)
		} else {
			fmt.Fprintf(m.Out, "  install %-25s %s\n", c.Name, c.New)
		}
	}
	for _, c := range p.Remove {
		fmt.Fprintf(m.Out, "  remove  %-25s %s\n", c.Name, c.Old)
	}
	fmt.Fprintf(m.Out, "Download at most %.1f MiB; installed-size change %+.1f MiB. Candidate generation also requires space for the existing software.\n", float64(p.Download)/(1<<20), float64(p.Installed)/(1<<20))
}

func (m *Manager) packageOperation(name, op string, pkgs []string) error {
	review := func(plan Plan, meta *Metadata) (string, error) {
		if op == "remove" {
			for _, p := range pkgs {
				delete(meta.AUR, p)
			}
		}
		m.showPlan(name, plan)
		return "Apply this complete package plan?", nil
	}
	switch op {
	case "install":
		return m.withAUR(name, op, pkgs, review)
	case "update":
		if err := m.changeWith(name, op, pkgs, nil, review); err != nil {
			return err
		}
		return m.updateAUR(name)
	}
	return m.changeWith(name, op, pkgs, nil, review)
}

// installFiles installs package files into a sandbox, with what they need from Arch.
// Their signatures are not checked here: the caller has checked them (App Katalog's
// script checks its publisher's). They change only this sandbox.
func (m *Manager) installFiles(name string, files []string) error {
	return m.changeWith(name, "install", nil, files, func(plan Plan, _ *Metadata) (string, error) {
		m.showPlan(name, plan)
		return "Apply this complete package plan?", nil
	})
}

// change makes a new software generation. review shows the plan and returns the question.
func (m *Manager) change(name, op string, pkgs []string, review func(Plan, *Metadata) (string, error)) error {
	return m.changeWith(name, op, pkgs, nil, review)
}

func (m *Manager) changeWith(name, op string, pkgs, files []string, review func(Plan, *Metadata) (string, error)) error {
	lock, err := m.lock(name)
	if err != nil {
		return err
	}
	defer unlock(lock)
	var meta Metadata
	if op == "new" {
		if exists(m.dir(name)) {
			return fmt.Errorf("sandbox %s already exists; refusing to overwrite", name)
		}
		meta = Metadata{Schema: schema, Name: name, Created: time.Now().UTC(), Permissions: freshPermissions()}
		pkgs = append(append([]string(nil), essential...), pkgs...)
	} else {
		meta, err = m.read(name)
		if err != nil {
			return err
		}
		if meta.System {
			return fmt.Errorf("%s is part of the system: it is installed and updated with the system", name)
		}
	}
	for _, p := range pkgs {
		if !packagePattern.MatchString(p) {
			return fmt.Errorf("invalid package name %q", p)
		}
	}
	work := filepath.Join(m.Store, ".work", name+"-"+token())
	if err = os.Mkdir(work, 0700); err != nil {
		return err
	}
	defer func() {
		if err := removeTree(work); err != nil {
			fmt.Fprintln(m.Out, "Candidate cleanup requires attention:", work, err)
		}
	}()
	root := filepath.Join(work, "root")
	if err = os.Mkdir(root, 0755); err != nil {
		return err
	}
	if op != "new" {
		fmt.Fprintln(m.Out, "Preparing an independent software generation...")
		if err = copyTree(m.root(meta), root); err != nil {
			return err
		}
	}
	if err = prepareTrust(filepath.Join(work, "keyring")); err != nil {
		return err
	}
	if err = os.Mkdir(filepath.Join(work, "cache"), 0700); err != nil {
		return err
	}
	if err = os.Mkdir(filepath.Join(work, "files"), 0700); err != nil {
		return err
	}
	var fileNames []string
	for _, file := range files {
		base := filepath.Base(file)
		if !strings.HasSuffix(base, ".pkg.tar.zst") || slices.Contains(fileNames, base) {
			return fmt.Errorf("%s is not a package file (NAME.pkg.tar.zst), or is named twice", file)
		}
		if err = copyFile(file, filepath.Join(work, "files", base), 0600); err != nil {
			return err
		}
		fileNames = append(fileNames, base)
	}
	urls, err := mirrors()
	if err != nil {
		return err
	}
	req := engineRequest{Phase: "plan", Operation: op, Packages: pkgs, Mirrors: urls, Files: fileNames}
	fmt.Fprintln(m.Out, "Resolving official Arch packages...")
	plan, err := runEngine(work, req, m.Out, m.Out)
	if err != nil {
		return err
	}
	question, err := review(plan, &meta)
	if err != nil {
		return err
	}
	if len(plan.Add) == 0 && len(plan.Remove) == 0 && len(plan.Explicit) == 0 {
		fmt.Fprintln(m.Out, "Already up to date.")
		return nil
	}
	if err = m.confirm(question); err != nil {
		return err
	}
	req.Expected = plan.Digest
	if op != "remove" {
		req.Phase = "fetch"
		fmt.Fprintln(m.Out, "Downloading and verifying packages...")
		if _, err = runEngine(work, req, m.Out, m.Out); err != nil {
			return err
		}
	}
	req.Phase = "apply"
	fmt.Fprintln(m.Out, "Installing into the isolated candidate (network disabled)...")
	if _, err = runEngine(work, req, m.Out, m.Out); err != nil {
		return err
	}
	if err = checkRoot(root); err != nil {
		return err
	}
	// Where the system's letters are lent, with the screen (runtime.go).
	if err = os.MkdirAll(filepath.Join(root, hostFonts), 0755); err != nil {
		return err
	}
	if err = linkOSRelease(root); err != nil {
		return err
	}
	if op != "new" {
		if err = m.ensureIdle(name); err != nil {
			return err
		}
	}
	// Build fresh environments entirely under .work. A power loss before the
	// publication rename cannot leave a half-created public sandbox name.
	publish := m.dir(name)
	if op == "new" {
		publish = filepath.Join(work, "publish")
		for _, d := range []string{"", "generations", "data", "data/home", "data/state", "data/cache", "logs"} {
			if err = os.MkdirAll(filepath.Join(publish, d), 0700); err != nil {
				return err
			}
		}
	}
	gen := token()
	dest := filepath.Join(publish, "generations", gen)
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	// Some packages take away the right to write to /, which moving it needs.
	if err = os.Chmod(root, 0755); err != nil {
		return err
	}
	if err = os.Rename(root, filepath.Join(dest, "root")); err != nil {
		return err
	}
	// Flush candidate files and renamed generation directories before publishing
	// metadata. A durable pointer must never precede the software it names.
	if err = syncFilesystem(dest); err != nil {
		return err
	}
	meta.Previous = meta.Generation
	meta.Generation = gen
	if err = writeJSON(filepath.Join(publish, "metadata.json"), meta); err != nil {
		return err
	}
	if op == "new" {
		if err = os.Rename(publish, m.dir(name)); err != nil {
			return err
		}
		if err = syncDirectory(m.Store); err != nil {
			return err
		}
	}
	if err = m.saveWithLaunchers(&meta); err != nil {
		fmt.Fprintln(m.Out, "The apps could not be added to the launcher:", err)
	}
	if err = m.collectGenerations(meta); err != nil {
		fmt.Fprintln(m.Out, "Old software cleanup requires attention:", err)
	}

	fmt.Fprintf(m.Out, "%s: generation %s active. User data retained; previous software generation retained when present.\n", name, gen)
	return nil
}

func materializeRoot(root string) error {
	// Only software-owned configuration is inside a generation. App HOME and
	// XDG state are separately mounted by the runtime.
	for _, d := range []string{"home/sandbox", "run", "tmp", "proc", "dev", "mnt", "var/tmp", "var/lib/system-sandbox", "var/cache/system-sandbox"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
			return err
		}
	}
	for p, v := range map[string]string{"etc/passwd": "sandbox:x:1000:1000:sandbox:/home/sandbox:/bin/bash\n", "etc/group": "sandbox:x:1000:\n", "etc/hostname": "system-sandbox\n"} {
		path := filepath.Join(root, p)
		st, err := os.Lstat(path)
		if err == nil && st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing package configuration symlink %s", p)
		}
		if p == "etc/passwd" || p == "etc/group" {
			old, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			var lines []string
			for _, line := range strings.Split(string(old), "\n") {
				if line == "" || strings.HasPrefix(line, "sandbox:") {
					continue
				}
				fields := strings.Split(line, ":")
				if len(fields) > 2 && fields[2] == "1000" {
					return errors.New("package account conflicts with reserved sandbox UID/GID 1000")
				}
				lines = append(lines, line)
			}
			v = strings.Join(lines, "\n") + "\n" + v
		}
		if err = os.WriteFile(path, []byte(v), 0644); err != nil {
			return err
		}
	}
	return nil
}
func checkRoot(root string) error {
	cmd := exec.Command("bwrap", "--unshare-all", "--uid", "1000", "--gid", "1000", "--ro-bind", root, "/", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/run", "--clearenv", "--setenv", "PATH", "/usr/bin", "--", "/bin/bash", "-c", "set -eu; /usr/bin/true; test -d /var/lib/pacman/local")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("candidate execution check failed: %w: %s", err, out)
	}
	return nil
}

// linkOSRelease gives the sandbox's system its /etc/os-release, which programs read
// to know what system they are on (App Katalog, to name the package a library comes
// in). On Arch systemd-tmpfiles links it at boot; nothing boots a sandbox.
func linkOSRelease(root string) error {
	link := filepath.Join(root, "etc/os-release")
	if _, err := os.Lstat(link); err == nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(root, "usr/lib/os-release")); err != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		return err
	}
	return os.Symlink("../usr/lib/os-release", link)
}
