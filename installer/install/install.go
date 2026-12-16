// Package install is what every installer front end shares: what the image says about
// the system it installs, the questions to ask, how the answers are checked, and the
// machine they are carried out on. The front ends only draw; baseline-install does the
// work.
package install

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/codemodify/baselinelinux/system-config/settings"
)

// DistroFile is where the image keeps its definition.
const DistroFile = "/usr/share/baseline/distro.json"

// Distro is what the installer says about the system it installs. The image's
// definition file has every value filled in by the build.
type Distro struct {
	Name string
	Disk struct {
		SystemGiB int `json:"system_gib"`
	}
	Defaults struct{ Hostname, Language, User, Password string }
}

// ReadDistro reads the definition, or gives Baseline's own values without one.
func ReadDistro(path string) Distro {
	d := Distro{Name: "Baseline Linux"}
	d.Disk.SystemGiB, d.Defaults.Hostname, d.Defaults.Language = 12, "baseline", "en_US.UTF-8"
	if text, err := os.ReadFile(path); err == nil {
		// baseline-install reads the same file and refuses a damaged one.
		_ = json.Unmarshal(text, &d)
	}
	return d
}

// MinimumDisk is the smallest disk in GiB: the start partition, two system slots and
// room for files.
func (d Distro) MinimumDisk() int { return 1 + 2*d.Disk.SystemGiB + 9 }

// Choices are what the machine offers to choose from.
type Choices struct {
	Disks, Keyboards, Languages, Zones []settings.Option
}

// Machine is what a front end needs from the computer it installs on.
type Machine interface {
	Choices() (Choices, error)
	// Keyboard uses a layout at once, so that the password is typed with it.
	Keyboard(layout string) error
	// Install erases the chosen disk and installs; output gets what it says meanwhile.
	Install(ctx context.Context, answers settings.Values, output func(string)) error
	Restart() error
}

// Questions are the fields to ask, in order, with the values they start with.
func Questions(d Distro, c Choices) ([]settings.Field, settings.Values) {
	start := settings.Values{"keyboard": "us", "language": d.Defaults.Language, "timezone": "UTC", "hostname": d.Defaults.Hostname, "encrypt": settings.On,
		"user": d.Defaults.User, "password": d.Defaults.Password, "again": d.Defaults.Password}
	if len(c.Disks) == 1 {
		start["disk"] = c.Disks[0].Value
	}
	return []settings.Field{
		{ID: "keyboard", Title: "Keyboard", Kind: settings.Choice, Required: true, Options: c.Keyboards, Help: "Used at once, also for the password below"},
		{ID: "language", Title: "Language", Kind: settings.Choice, Required: true, Options: c.Languages},
		{ID: "timezone", Title: "Time zone", Kind: settings.Choice, Required: true, Options: c.Zones},
		{ID: "hostname", Title: "Name of this machine", Kind: settings.Text, Required: true},
		{ID: "user", Title: "Your user name", Kind: settings.Text, Required: true, Help: "Lowercase letters and digits. This user administers the machine"},
		{ID: "password", Title: "Password", Kind: settings.Secret, Required: true},
		{ID: "again", Title: "Password again", Kind: settings.Secret, Required: true},
		{ID: "disk", Title: "Disk", Kind: settings.Choice, Required: true, Options: c.Disks, Help: "Everything on it is erased"},
		{ID: "encrypt", Title: "Encrypt the disk", Kind: settings.Choice, Required: true, Options: settings.Titled(settings.On, "Yes", settings.Off, "No"), Help: "Protects your files if the machine is lost. Asks for your password at each start; nobody can recover the files without it"},
	}, start
}

// Page is a step of the questions: a title, and the IDs of its fields in order.
type Page struct {
	Title, Text string
	Fields      []string
}

// Pages groups the questions into steps short enough to need no scrolling.
var Pages = []Page{
	{"Language and keyboard", "How this machine speaks to you, and how you type.", []string{"language", "keyboard", "timezone"}},
	{"You and this machine", "The first user administers the machine.", []string{"user", "password", "again", "hostname"}},
	{"Disk", "Everything on the chosen disk is erased.", []string{"disk", "encrypt"}},
}

var validUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}$`)
var validHostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// Check returns what is wrong with the answers, one *settings.Error for each field.
func Check(v settings.Values) []error {
	var problems []error
	if !validHostname.MatchString(v["hostname"]) {
		problems = append(problems, settings.Errorf("hostname", "letters, digits and hyphens, and no hyphen at an end"))
	}
	if !validUser.MatchString(v["user"]) || v["user"] == "root" {
		problems = append(problems, settings.Errorf("user", "start with a lowercase letter; then lowercase letters, digits, _ and -"))
	}
	if v["password"] == "" {
		problems = append(problems, settings.Errorf("password", "a password is needed"))
	}
	if v["password"] != v["again"] {
		problems = append(problems, settings.Errorf("again", "the passwords differ"))
	}
	return problems
}

// Live is the machine the installer runs on.
type Live struct {
	// SetKeyboard uses a layout at once. A console loads a keymap; a graphical
	// installer tells the machine, whose display follows.
	SetKeyboard func(layout string) error
}

// Console loads a keymap on the console.
func Console(layout string) error { return run("loadkeys", layout) }

// Graphical makes the layout the machine's, which the display follows.
func Graphical(layout string) error { return run("localectl", "set-keymap", layout) }

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			return fmt.Errorf("%s", text)
		}
		return err
	}
	return nil
}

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

func (Live) Choices() (c Choices, err error) {
	found, err := lines("baseline-update", "disks")
	if err != nil {
		return c, err
	}
	c.Disks = Disks(found)
	maps, err := lines("localectl", "list-keymaps")
	if err != nil {
		return c, err
	}
	places, err := lines("timedatectl", "list-timezones")
	if err != nil {
		return c, err
	}
	supported, err := os.ReadFile("/usr/share/i18n/SUPPORTED")
	if err != nil {
		return c, err
	}
	c.Keyboards, c.Languages, c.Zones = settings.Options(maps...), Languages(string(supported)), settings.Options(places...)
	return c, nil
}

// Disks reads the list of baseline-update disks: path, bytes and model, by tabs.
func Disks(found []string) []settings.Option {
	var disks []settings.Option
	for _, line := range found {
		parts := strings.Split(line, "\t")
		if len(parts) != 3 {
			continue
		}
		bytes, _ := strconv.ParseFloat(parts[1], 64)
		disks = append(disks, settings.Option{Value: parts[0], Title: fmt.Sprintf("%s  %.0f GB  %s", parts[0], bytes/1e9, parts[2])})
	}
	return disks
}

// Built are the languages Baseline builds into every system, besides C.UTF-8 (the
// updater's Languages): only English for now.
var Built = []string{"en_US.UTF-8"}

// Languages reads glibc's list of locales: those in UTF-8 that are built, C.UTF-8 first.
func Languages(supported string) []settings.Option {
	languages := settings.Options("C.UTF-8")
	for _, line := range strings.Split(supported, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == "UTF-8" && slices.Contains(Built, f[0]) {
			languages = append(languages, settings.Option{Value: f[0]})
		}
	}
	return languages
}

func (l Live) Keyboard(layout string) error {
	if l.SetKeyboard == nil {
		return Console(layout)
	}
	return l.SetKeyboard(layout)
}

type writer func(string)

func (w writer) Write(b []byte) (int, error) { w(string(b)); return len(b), nil }

// Arguments are baseline-install's for the answers; the password goes on its input.
func Arguments(v settings.Values) []string {
	args := []string{"--disk", v["disk"], "--user", v["user"], "--hostname", v["hostname"],
		"--language", v["language"], "--keyboard", v["keyboard"], "--timezone", v["timezone"], "--yes", "--password-stdin"}
	if v["encrypt"] == settings.On {
		args = append(args, "--encrypt")
	}
	return args
}

func (Live) Install(ctx context.Context, v settings.Values, output func(string)) error {
	c := exec.CommandContext(ctx, "baseline-install", Arguments(v)...)
	c.Stdin = io.MultiReader(strings.NewReader(v["password"]), strings.NewReader("\n"))
	c.Stdout = writer(output)
	c.Stderr = c.Stdout
	return c.Run()
}

func (Live) Restart() error { return exec.Command("systemctl", "reboot").Run() }
