package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Profile is what blinux knows about an app: its packages and the access it needs.
// Profiles are root-owned files named APP.json; the first folder that has one wins.
type Profile struct {
	Title    string   `json:"title"`
	Packages []string `json:"packages"`
	// Access is what the app was made for. It is not what it gets: every sandbox
	// starts with the same access (defaultAccess).
	Access []string `json:"access"`
	// Own lists names the app may take on the session bus, so that starting it
	// again reaches the running copy.
	Own []string `json:"own,omitempty"`
	// Start is the launcher entry that opens the app, where it has several.
	Start  string  `json:"start,omitempty"`
	Limits *Limits `json:"limits,omitempty"`
	// System says that the packages are part of the system, installed and updated
	// with it. The app runs on the system's own read-only software.
	System bool `json:"system,omitempty"`
	// Default, for a system app, gives it to every user without asking: the
	// distribution chose it and its access.
	Default bool `json:"default,omitempty"`
}

// App says which profile an environment came from.
type App struct {
	Name  string   `json:"name"`
	Title string   `json:"title"`
	Own   []string `json:"own,omitempty"`
	Start string   `json:"start,omitempty"`
	// Packages are a system app's: only their launcher entries are its.
	Packages []string `json:"packages,omitempty"`
}

// Limits apply to each start. Zero CPU (percent of one processor) or Tasks is no limit.
type Limits struct {
	Memory string `json:"memory"`
	CPU    int    `json:"cpu,omitempty"`
	Tasks  int    `json:"tasks,omitempty"`
}

var defaultLimits = Limits{Memory: "2G", CPU: 200, Tasks: 512}

// appLimits leave room for a browser. The machine keeps a quarter of its memory.
var appLimits = Limits{Memory: "75%", Tasks: 8192}

var memoryPattern = regexp.MustCompile(`^([1-9][0-9]{0,5}[MG]|[1-9][0-9]?%|100%)$`)
var busPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)+(\.\*)?$`)

func (l Limits) valid() error {
	if !memoryPattern.MatchString(l.Memory) || l.CPU < 0 || l.Tasks < 0 {
		return errors.New("limits need memory such as 4G or 50%, and cpu and tasks of 0 (none) or more")
	}
	return nil
}
func (l Limits) properties() []string {
	p := []string{"--property=MemoryMax=" + l.Memory}
	if l.CPU > 0 {
		p = append(p, fmt.Sprintf("--property=CPUQuota=%d%%", l.CPU))
	}
	if l.Tasks > 0 {
		p = append(p, fmt.Sprintf("--property=TasksMax=%d", l.Tasks))
	}
	return p
}

var profileDirs = []string{"/etc/system-sandbox/apps.d", "/usr/share/system-sandbox/apps.d"}

func readProfile(name string) (*Profile, error) {
	if err := validName(name); err != nil {
		return nil, err
	}
	for _, dir := range profileDirs {
		b, err := os.ReadFile(filepath.Join(dir, name+".json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var p Profile
		if err = json.Unmarshal(b, &p); err != nil {
			return nil, fmt.Errorf("app profile %s: %w", name, err)
		}
		for _, n := range p.Own {
			if !busPattern.MatchString(n) {
				return nil, fmt.Errorf("app profile %s: invalid bus name %q", name, n)
			}
		}
		if p.Limits != nil {
			if err = p.Limits.valid(); err != nil {
				return nil, fmt.Errorf("app profile %s: %w", name, err)
			}
		}
		if p.Title == "" || len(p.Packages) == 0 {
			return nil, fmt.Errorf("app profile %s needs a title and packages", name)
		}
		return &p, nil
	}
	return nil, nil
}

func profileNames() []string {
	seen := map[string]bool{}
	for _, dir := range profileDirs {
		files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		for _, f := range files {
			seen[strings.TrimSuffix(filepath.Base(f), ".json")] = true
		}
	}
	var names []string
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// The words for access, in the order they are shown.
var accessWords = []struct{ word, says string }{
	{"internet", "the internet"},
	{"local", "the local network"},
	{"screen", "the screen"},
	{"graphics", "graphics acceleration"},
	{"sound", "sound"},
	{"microphone", "the microphone"},
	{"camera", "the camera"},
	{"notifications", "notifications"},
	{"downloads", "your Downloads folder"},
	{"documents", "your Documents folder"},
	{"pictures", "your Pictures folder"},
	{"music", "your Music folder"},
	{"videos", "your Videos folder"},
}

// defaultAccess is what every sandbox starts with: the network, windows with graphics
// acceleration, sound and the microphone, and the Downloads folder (the owner,
// 2026-12-17, choosing each). Notifications and the other folders are turned on when
// wanted: --access here, or later grant, network or Settings.
func defaultAccess() []string {
	return []string{"internet", "local", "screen", "graphics", "sound", "microphone", "downloads"}
}

// chooseAccess reads [--access LIST | --with LIST | --without LIST] after the other
// arguments: exactly LIST, the default and LIST, or the default but LIST. The access
// is nil when none is given: the default.
func chooseAccess(args []string) (rest, access []string, err error) {
	n := len(args)
	if n < 2 || !slices.Contains([]string{"--access", "--with", "--without"}, args[n-2]) {
		return args, nil, nil
	}
	flag, list, rest := args[n-2], args[n-1], args[:n-2]
	words := []string{}
	if list != "none" {
		words = strings.Split(list, ",")
	}
	for _, w := range words {
		if !slices.ContainsFunc(accessWords, func(a struct{ word, says string }) bool { return a.word == w }) {
			return nil, nil, fmt.Errorf("unknown access %q", w)
		}
	}
	access = []string{}
	for _, a := range accessWords { // in the usual order
		on := slices.Contains(words, a.word)
		switch flag {
		case "--with":
			on = on || slices.Contains(defaultAccess(), a.word)
		case "--without":
			on = !on && slices.Contains(defaultAccess(), a.word)
		}
		if on {
			access = append(access, a.word)
		}
	}
	return rest, access, nil
}

func describeAccess(words []string) string {
	var says []string
	for _, a := range accessWords {
		for _, w := range words {
			if w == a.word {
				says = append(says, a.says)
			}
		}
	}
	if len(says) == 0 {
		return "nothing outside its sandbox"
	}
	return strings.Join(says, ", ")
}

// accessPermissions turns the words into permissions, creating missing folders.
func accessPermissions(words []string) (Permissions, error) {
	p := freshPermissions()
	var network []string
	for _, w := range words {
		switch w {
		case "internet", "local":
			network = append(network, w)
		case "screen":
			p.Wayland = true
		case "graphics":
			p.GPU = true
		case "sound":
			p.Audio = true
		case "microphone":
			p.Microphone = true
		case "camera":
			p.Camera = true
		case "notifications":
			p.Notifications = true
		case "downloads", "documents", "pictures", "music", "videos":
			source, err := userFolder(w)
			if err != nil {
				return p, err
			}
			p.Folders = append(p.Folders, Grant{Source: source, Target: "/home/sandbox/" + strings.ToUpper(w[:1]) + w[1:], Write: true})
		default:
			return p, fmt.Errorf("unknown access %q", w)
		}
	}
	if len(network) > 0 {
		p.Network = strings.Join(network, ",")
	}
	if _, err := networkPolicy(p.Network); err != nil {
		return p, err
	}
	return p, nil
}

// userFolder finds a well-known folder, which may have a name in the person's language.
func userFolder(word string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if home, err = filepath.EvalSymlinks(home); err != nil {
		return "", err
	}
	key := map[string]string{"downloads": "DOWNLOAD", "documents": "DOCUMENTS", "pictures": "PICTURES", "music": "MUSIC", "videos": "VIDEOS"}[word]
	path := filepath.Join(home, strings.ToUpper(word[:1])+word[1:])
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	b, _ := os.ReadFile(filepath.Join(config, "user-dirs.dirs"))
	for _, line := range strings.Split(string(b), "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_"+key+"_DIR=")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"`)
		if rest, ok := strings.CutPrefix(value, "$HOME/"); ok && rest != "" {
			path = filepath.Join(home, rest)
		} else if filepath.IsAbs(value) && filepath.Clean(value) != home {
			path = filepath.Clean(value)
		}
	}
	if err = os.MkdirAll(path, 0755); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

// hostFonts is where a sandbox with the screen sees the system's letters, lent
// read-only (the owner, 2026-12-17: no copy of them in every sandbox).
const hostFonts = "usr/share/fonts/host"

// needs is what an app without a profile does not bring: graphics drivers. Its letters
// are the system's (hostFonts).
func needs(access []string) []string {
	var out []string
	if slices.Contains(access, "graphics") {
		out = append(out, "mesa")
	}
	return out
}

// create makes an empty environment with the given access, nil for the default.
func (m *Manager) create(name string, access []string) error {
	if access == nil {
		access = defaultAccess()
	}
	return m.change(name, "new", needs(access), func(plan Plan, meta *Metadata) (string, error) {
		p, err := accessPermissions(access)
		if err != nil {
			return "", err
		}
		meta.Permissions = p
		m.showPlan(name, plan)
		fmt.Fprintf(m.Out, "It may use: %s.\n", describeAccess(access))
		return "Apply this complete package plan?", nil
	})
}

// add installs an app in an environment of its own, asking once.
func (m *Manager) add(name string, access []string) error {
	profile, err := readProfile(name)
	if err != nil {
		return err
	}
	if profile != nil && profile.System {
		return m.addSystem(name, profile, access, true)
	}
	if access == nil {
		access = defaultAccess()
	}
	if profile == nil {
		profile = &Profile{Title: name, Packages: append([]string{name}, needs(access)...)}
	}
	if _, err = accessPermissions(access); err != nil {
		return err
	}
	limits := appLimits
	if profile.Limits != nil {
		limits = *profile.Limits
	}
	return m.withAUR(name, "new", profile.Packages, func(plan Plan, meta *Metadata) (string, error) {
		p, err := accessPermissions(access)
		if err != nil {
			return "", err
		}
		meta.Permissions, meta.Limits = p, &limits
		meta.App = &App{Name: name, Title: profile.Title, Own: profile.Own, Start: profile.Start}
		fmt.Fprintf(m.Out, "%s: download %.0f MB, %.0f MB installed.\nIt may use: %s.\n", profile.Title, float64(plan.Download)/1e6, float64(plan.Installed)/1e6, describeAccess(access))
		return "Install " + profile.Title + " with this access?", nil
	})
}

// open starts an app in the background, as the desktop's launcher does.
func (m *Manager) open(name string, args []string) error {
	title := name
	err := func() error {
		meta, err := m.read(name)
		if err != nil {
			return err
		}
		if meta.App != nil {
			title = meta.App.Title
		}
		var command []string
		if len(args) > 0 && args[0] == "--" {
			command, args = args[1:], nil
			if len(command) > 1 {
				command, args = command[:1], command[1:]
			}
		} else {
			entries, err := desktopEntries(m.root(meta))
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				return fmt.Errorf("%s has no app with a window; use run", name)
			}
			command = entries[0].command()
			for _, e := range entries {
				if meta.App != nil && e.file == meta.App.Start+".desktop" {
					command = e.command()
				}
			}
		}
		if len(command) == 0 {
			return errors.New("open requires a command after --")
		}
		for _, a := range args {
			if a, err = sharedPath(a, meta.Permissions.Folders); err != nil {
				return err
			}
			command = append(command, a)
		}
		return m.run(name, command, true)
	}()
	if err != nil && !hasTerminal() {
		// Nobody sees the output of a program started from the launcher. A notification
		// goes on the session bus, where every desktop has someone to show it.
		_ = exec.Command("busctl", "--user", "call", "--", "org.freedesktop.Notifications", "/org/freedesktop/Notifications",
			"org.freedesktop.Notifications", "Notify", "susssasa{sv}i", title, "0", "", title+" did not start", err.Error(), "0", "0", "-1").Run()
	}
	return err
}

// sharedPath translates a file of the user to where the app sees it.
func sharedPath(arg string, grants []Grant) (string, error) {
	path, isURL := arg, false
	if u, err := url.Parse(arg); err == nil && u.Scheme == "file" {
		path, isURL = u.Path, true
	}
	if !filepath.IsAbs(path) {
		return arg, nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		if isURL {
			return "", err
		}
		return arg, nil
	}
	for _, g := range grants {
		if within(resolved, g.Source) {
			inside := g.Target + strings.TrimPrefix(resolved, g.Source)
			if isURL {
				inside = (&url.URL{Scheme: "file", Path: inside}).String()
			}
			return inside, nil
		}
	}
	return "", fmt.Errorf("%s is in a folder that this app cannot reach; move it to a shared folder or share its folder", path)
}
