// baseline-install-tui asks what baseline-install needs to know, and runs it.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/codemodify/baselinelinux/system-config/settings"
	ui "goframework.io/terminal-ui"
)

// distro is what the installer says about the system it installs. The image's
// definition file has every value filled in by the build.
type distro struct {
	Name string
	Disk struct {
		SystemGiB int `json:"system_gib"`
	}
	Defaults struct{ Hostname, Language string }
}

func readDistro(path string) distro {
	d := distro{Name: "Baseline Linux"}
	d.Disk.SystemGiB, d.Defaults.Hostname, d.Defaults.Language = 12, "baseline", "en_US.UTF-8"
	if text, err := os.ReadFile(path); err == nil {
		// baseline-install reads the same file and refuses a damaged one.
		_ = json.Unmarshal(text, &d)
	}
	return d
}

func (d distro) minimumDisk() int { return 1 + 2*d.Disk.SystemGiB + 9 }

func main() {
	err := errors.New("run the installer as root")
	if os.Geteuid() == 0 {
		w := &window{machine: live{}, distro: readDistro("/usr/share/baseline/distro.json")}
		err = w.run(ui.Options{Title: "Install " + w.distro.Name, Mouse: ui.MouseClicks})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "baseline-install-tui:", err)
		os.Exit(1)
	}
}

// machine is what the window needs from the computer it installs on.
type machine interface {
	// choices returns the disks, keyboards, languages and time zones.
	choices() (disks, keyboards, languages, zones []settings.Option, err error)
	// keyboard uses a layout at once, so that the password is typed with it.
	keyboard(layout string) error
	install(ctx context.Context, values settings.Values, output func(string)) error
	restart() error
}

type live struct{}

func lines(name string, args ...string) ([]string, error) {
	c := exec.Command(name, args...)
	var failure bytes.Buffer
	c.Stderr = &failure
	out, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(failure.String()))
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' }), nil
}

func (live) choices() (disks, keyboards, languages, zones []settings.Option, err error) {
	found, err := lines("/usr/lib/baseline/baseline-install-layout.py", "list", "--installation-candidates")
	if err != nil {
		return
	}
	for _, line := range found {
		parts := strings.Split(line, "\t")
		if len(parts) != 3 {
			continue
		}
		bytes, _ := strconv.ParseFloat(parts[1], 64)
		disks = append(disks, settings.Option{Value: parts[0], Title: fmt.Sprintf("%s  %.0f GB  %s", parts[0], bytes/1e9, parts[2])})
	}
	maps, err := lines("localectl", "list-keymaps")
	if err != nil {
		return
	}
	places, err := lines("timedatectl", "list-timezones")
	if err != nil {
		return
	}
	supported, err := os.ReadFile("/usr/share/i18n/SUPPORTED")
	if err != nil {
		return
	}
	languages = settings.Options("C.UTF-8")
	for _, line := range strings.Split(string(supported), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == "UTF-8" && f[0] != "C.UTF-8" && strings.HasSuffix(f[0], ".UTF-8") {
			languages = append(languages, settings.Option{Value: f[0]})
		}
	}
	return disks, settings.Options(maps...), languages, settings.Options(places...), nil
}

func (live) keyboard(layout string) error {
	out, err := exec.Command("loadkeys", layout).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return nil
}

type writer func(string)

func (w writer) Write(b []byte) (int, error) { w(string(b)); return len(b), nil }

func (live) install(ctx context.Context, v settings.Values, output func(string)) error {
	args := []string{"--disk", v["disk"], "--user", v["user"], "--hostname", v["hostname"],
		"--language", v["language"], "--keyboard", v["keyboard"], "--timezone", v["timezone"], "--yes", "--password-stdin"}
	if v["encrypt"] == settings.On {
		args = append(args, "--encrypt")
	}
	c := exec.CommandContext(ctx, "baseline-install", args...)
	c.Stdin = io.MultiReader(strings.NewReader(v["password"]), strings.NewReader("\n"))
	c.Stdout = writer(output)
	c.Stderr = c.Stdout
	return c.Run()
}

func (live) restart() error { return exec.Command("systemctl", "reboot").Run() }
