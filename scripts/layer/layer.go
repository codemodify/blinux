// Package layer builds blinux on alinux: blinux's own packages first, then alinux's
// build with them. blinux's scripts/build-packages.gos and scripts/build-iso.gos use it.
package layer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Folders finds blinux, from a script in its scripts folder, and alinux: ALINUX, or the
// folder beside blinux.
func Folders(script string) (root, alinux string, err error) {
	if script, err = filepath.Abs(script); err != nil {
		return "", "", err
	}
	root = filepath.Dir(filepath.Dir(script))
	alinux = os.Getenv("ALINUX")
	if alinux == "" {
		alinux = filepath.Join(root, "../alinux")
	}
	if alinux, err = filepath.Abs(alinux); err != nil {
		return "", "", err
	}
	if alinux, err = filepath.EvalSymlinks(alinux); err != nil {
		return "", "", fmt.Errorf("alinux: %w", err)
	}
	return root, alinux, nil
}

// Alinux runs one of alinux's scripts in Go Script, through alinux's scripts/gos.sh.
func Alinux(alinux, script string, args ...string) error {
	c := exec.Command(filepath.Join(alinux, "scripts/gos.sh"), append([]string{filepath.Join(alinux, "scripts", script)}, args...)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("alinux's %s: %w", script, err)
	}
	return nil
}

// Version is the version the arguments name: build-iso's --version VERSION, or
// build-packages' bare VERSION. Every other option takes a value.
func Version(args []string) string {
	version := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--version" && i+1 < len(args):
			version = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--"):
			i++
		default:
			version = args[i]
		}
	}
	return version
}

// Build builds blinux's own packages into build/layer-packages and returns that folder.
// It also points alinux's build at blinux's build folder (ALINUX_BUILD) and names the
// layer (ALINUX_LAYER). Unnamed, the version is alinux's: blinux's packages move with it.
func Build(root, alinux, version string) (string, error) {
	build := filepath.Join(root, "build")
	os.Setenv("ALINUX_BUILD", build)
	os.Setenv("ALINUX_LAYER", "blinux")
	if version == "" {
		count, err := exec.Command("git", "-C", alinux, "rev-list", "--count", "HEAD").Output()
		if err != nil {
			return "", fmt.Errorf("counting alinux's commits: %w", err)
		}
		version = "0.1." + strings.TrimSpace(string(count))
	}
	if err := os.MkdirAll(build, 0o755); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(build, "makepkg.")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	pkgbuild, err := os.ReadFile(filepath.Join(root, "packaging/PKGBUILD"))
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(work, "PKGBUILD"), pkgbuild, 0o644); err != nil {
		return "", err
	}
	// Go Script is worked on in its own repository. blinux ships the commit alinux's
	// scripts build with (its scripts/gos.sh).
	commit, err := gosCommit(alinux)
	if err != nil {
		return "", err
	}
	gos := os.Getenv("GOS")
	if gos == "" {
		gos = filepath.Join(root, "../gos")
	}
	source := filepath.Join(work, "gos")
	if err := os.Mkdir(source, 0o755); err != nil {
		return "", err
	}
	archive := exec.Command("sh", "-c", `git -C "$1" archive "$2" | tar -x -C "$3"`, "sh", gos, commit, source)
	archive.Stderr = os.Stderr
	if err := archive.Run(); err != nil {
		return "", fmt.Errorf("gos %s from %s: %w", commit, gos, err)
	}
	terminal, err := terminalSources(root, work)
	if err != nil {
		return "", err
	}
	makepkg := exec.Command("makepkg", "--nodeps", "--noconfirm")
	makepkg.Dir, makepkg.Stdout, makepkg.Stderr = work, os.Stderr, os.Stderr
	makepkg.Env = append(os.Environ(), "GOS_SOURCE="+source, "BLINUX_SOURCE="+root, "BLINUX_VERSION="+version,
		"PKGDEST="+filepath.Join(work, "out"), "SRCDEST="+work, "BUILDDIR="+filepath.Join(work, "tmp"),
		"PACKAGER=blinux development", "PKGEXT=.pkg.tar.zst",
		"TERMINAL_SOURCE="+terminal.source, "TERMINAL_VERSION="+terminal.version, "WORKSPACE_SOURCE="+terminal.workspace)
	if err := makepkg.Run(); err != nil {
		return "", fmt.Errorf("blinux's packages: %w", err)
	}
	layer := filepath.Join(build, "layer-packages")
	if err := os.RemoveAll(layer); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(work, "out"), layer); err != nil {
		return "", err
	}
	return layer, nil
}

// gosCommit reads the gos commit that alinux's scripts/gos.sh pins.
func gosCommit(alinux string) (string, error) {
	data, err := os.ReadFile(filepath.Join(alinux, "scripts/gos.sh"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if commit, ok := strings.CutPrefix(line, "gos_commit="); ok && commit != "" {
			return commit, nil
		}
	}
	return "", fmt.Errorf("alinux's scripts/gos.sh names no gos commit")
}

// TerminalCommit is the Terminal's commit blinux builds terminald from
// (packaging/terminal.commit); clinux builds the Terminal's window from the same one.
func TerminalCommit(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "packaging/terminal.commit"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			return line, nil
		}
	}
	return "", fmt.Errorf("packaging/terminal.commit names no commit")
}

type terminalBuild struct{ source, version, workspace string }

// terminalSources puts the Terminal's pinned commit and a copy of the Terminal Workspace
// in work, each with a go.work on the local goframework (GOFRAMEWORK, or
// ~/go/src/goframework.io) until it is published; the workspace's names the Terminal's
// copy too, and a copy of blinux's display module (the console's screen, seat and mouse).
func terminalSources(root, work string) (terminalBuild, error) {
	var b terminalBuild
	commit, err := TerminalCommit(root)
	if err != nil {
		return b, err
	}
	apps := os.Getenv("SUITE") // the suite's apps, beside blinux unless named
	if apps == "" {
		apps = filepath.Join(root, "..")
	}
	repository := filepath.Join(apps, "terminal")
	framework := os.Getenv("GOFRAMEWORK")
	if framework == "" {
		framework = filepath.Join(os.Getenv("HOME"), "go/src/goframework.io")
	}
	b.source = filepath.Join(work, "src/github.com/codemodify/terminal")
	b.workspace = filepath.Join(work, "src/github.com/codemodify/blinux/workspace")
	for _, dir := range []string{b.source, filepath.Dir(b.workspace)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return b, err
		}
	}
	steps := [][]string{
		{"sh", "-c", `git -C "$1" archive "$2" | tar -x -C "$3"`, "sh", repository, commit, b.source},
		{"cp", "-a", filepath.Join(root, "workspace"), b.workspace},
		{"cp", "-a", filepath.Join(root, "display"), filepath.Join(filepath.Dir(b.workspace), "display")},
		{"rm", "-f", filepath.Join(b.workspace, "go.work"), filepath.Join(b.workspace, "go.work.sum"), filepath.Join(filepath.Dir(b.workspace), "display", "go.work"), filepath.Join(filepath.Dir(b.workspace), "display", "go.work.sum")},
		{"python3", filepath.Join(framework, "tools/app-workspace.py"), b.source},
		{"python3", filepath.Join(framework, "tools/app-workspace.py"), b.workspace},
	}
	for _, step := range steps {
		c := exec.Command(step[0], step[1:]...)
		c.Stdout, c.Stderr = os.Stderr, os.Stderr
		if err := c.Run(); err != nil {
			return b, fmt.Errorf("the Terminal's sources (%s): %w", strings.Join(step, " "), err)
		}
	}
	use := exec.Command("go", "work", "use", b.source, "../display")
	use.Dir, use.Stderr = b.workspace, os.Stderr
	use.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if err := use.Run(); err != nil {
		return b, fmt.Errorf("go work use the Terminal: %w", err)
	}
	date, err := exec.Command("git", "-C", repository, "log", "-1", "--format=%cd", "--date=format:%Y.%m.%d.%H%M", commit).Output()
	if err != nil {
		return b, fmt.Errorf("the date of the Terminal's %s: %w", commit, err)
	}
	b.version = strings.TrimSpace(string(date))
	return b, nil
}
