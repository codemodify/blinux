package sandbox

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// The desktop's launcher shows apps from sandboxes that may use the screen. What an
// app's own entry says is not trusted: known keys are copied, every command is started
// inside the sandbox, and files are read without leaving the sandbox's root.

const maxLauncherFile = 4 << 20

var entryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,120}\.desktop$`)
var iconName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,120}$`)

type desktopEntry struct {
	file   string
	groups []desktopGroup
}
type desktopGroup struct {
	name string
	keys [][2]string
}

func (g desktopGroup) get(key string) string {
	for _, k := range g.keys {
		if k[0] == key {
			return k[1]
		}
	}
	return ""
}

// command is the entry's program without the placeholders for files.
func (e desktopEntry) command() []string {
	var out []string
	for _, word := range splitExec(e.groups[0].get("Exec")) {
		if len(word) != 2 || word[0] != '%' {
			out = append(out, word)
		}
	}
	return out
}

func splitExec(s string) []string {
	var words []string
	var word strings.Builder
	quoted, open := false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			quoted, open = !quoted, true
		case quoted && c == '\\' && i+1 < len(s):
			i++
			word.WriteByte(s[i])
		case c == ' ' && !quoted:
			if open {
				words = append(words, word.String())
				word.Reset()
				open = false
			}
		default:
			word.WriteByte(c)
			open = true
		}
	}
	if open {
		words = append(words, word.String())
	}
	return words
}

func parseDesktop(file, text string) desktopEntry {
	e := desktopEntry{file: file}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			e.groups = append(e.groups, desktopGroup{name: line[1 : len(line)-1]})
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || len(e.groups) == 0 || strings.HasPrefix(line, "#") {
			continue
		}
		g := &e.groups[len(e.groups)-1]
		g.keys = append(g.keys, [2]string{strings.TrimSpace(key), strings.TrimSpace(value)})
	}
	return e
}

func readWithin(root *os.Root, path string) ([]byte, error) {
	// An absolute link means a place in the sandbox's root, not in ours.
	for range 5 {
		to, err := root.Readlink(path)
		if err != nil || !filepath.IsAbs(to) {
			break
		}
		path = strings.TrimPrefix(filepath.Clean(to), "/")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxLauncherFile {
		return nil, errors.New("not a small regular file: " + path)
	}
	return io.ReadAll(io.LimitReader(f, maxLauncherFile))
}

// desktopEntries returns the visible apps of the packages that were asked for by name,
// or of these packages only.
func desktopEntries(path string, only ...string) ([]desktopEntry, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	const db = "var/lib/pacman/local"
	packages, err := fs.ReadDir(root.FS(), db)
	if err != nil {
		return nil, err
	}
	var entries []desktopEntry
	for _, p := range packages {
		if !p.IsDir() {
			continue
		}
		desc, err := readWithin(root, db+"/"+p.Name()+"/desc")
		if err != nil || len(only) == 0 && strings.Contains(string(desc), "%REASON%\n1\n") {
			continue
		}
		if len(only) > 0 {
			_, after, _ := strings.Cut(string(desc), "%NAME%\n")
			name, _, _ := strings.Cut(after, "\n")
			if !slices.Contains(only, name) {
				continue
			}
		}
		files, err := readWithin(root, db+"/"+p.Name()+"/files")
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(files), "\n") {
			file, ok := strings.CutPrefix(line, "usr/share/applications/")
			if !ok || !entryName.MatchString(file) {
				continue
			}
			text, err := readWithin(root, line)
			if err != nil {
				continue
			}
			if e := parseDesktop(file, string(text)); e.visible() {
				entries = append(entries, e)
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].file < entries[j].file })
	return entries, nil
}

// homeApps is where apps installed by a person, not by pacman, keep their entries and
// icons in a sandbox's home: App Katalog's, for one.
const homeApps = ".local/share"

// homeEntries returns the visible apps whose entries are in the sandbox's home.
func homeEntries(home string) ([]desktopEntry, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer root.Close()
	files, err := fs.ReadDir(root.FS(), homeApps+"/applications")
	if err != nil {
		return nil, nil // nothing installed there
	}
	var entries []desktopEntry
	for _, f := range files {
		if !entryName.MatchString(f.Name()) {
			continue
		}
		text, err := readWithin(root, homeApps+"/applications/"+f.Name())
		if err != nil {
			continue
		}
		if e := parseDesktop(f.Name(), string(text)); e.visible() {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func (e desktopEntry) visible() bool {
	return len(e.groups) > 0 && e.groups[0].name == "Desktop Entry" && e.groups[0].get("Type") == "Application" &&
		e.groups[0].get("NoDisplay") != "true" && e.groups[0].get("Hidden") != "true" && len(e.command()) > 0
}

// sandboxEntries returns a sandbox's apps: its packages', and those in its home, which
// win over a package's of the same name, as they do inside.
func (m *Manager) sandboxEntries(meta Metadata) ([]desktopEntry, error) {
	var only []string
	if meta.System && meta.App != nil {
		only = meta.App.Packages
	}
	entries, err := desktopEntries(m.root(meta), only...)
	if err != nil || meta.System {
		return entries, err
	}
	own, err := homeEntries(m.home(meta.Name))
	if err != nil {
		return nil, err
	}
	for _, e := range own {
		entries = slices.DeleteFunc(entries, func(x desktopEntry) bool { return x.file == e.file })
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].file < entries[j].file })
	return entries, nil
}

func (m *Manager) home(name string) string { return filepath.Join(m.dir(name), "data", "home") }

var copiedKeys = map[string]bool{"Name": true, "GenericName": true, "Comment": true, "Keywords": true, "Categories": true,
	"MimeType": true, "StartupWMClass": true, "StartupNotify": true, "Terminal": true, "Actions": true}

// launcherText writes the entry for the host. A name that differs from the app's is added.
func (e desktopEntry) launcherText(tool, sandbox, suffix, icon string) string {
	var b strings.Builder
	b.WriteString("# Written by system-sandbox, which replaces changes made here.\n")
	actions := ";" + e.groups[0].get("Actions") + ";"
	for i, g := range e.groups {
		action, isAction := strings.CutPrefix(g.name, "Desktop Action ")
		if i > 0 && (!isAction || !strings.Contains(actions, ";"+action+";")) {
			continue
		}
		b.WriteString("\n[" + g.name + "]\n")
		if i == 0 {
			b.WriteString("Type=Application\n")
			if icon != "" {
				b.WriteString("Icon=" + icon + "\n")
			}
			if g.get("StartupWMClass") == "" {
				b.WriteString("StartupWMClass=" + strings.TrimSuffix(e.file, ".desktop") + "\n")
			}
		}
		for _, k := range g.keys {
			base, _, _ := strings.Cut(k[0], "[")
			switch {
			case k[0] == "Exec" && e.groups[0].get("Terminal") == "true":
				b.WriteString("Exec=" + tool + " run " + sandbox + " " + k[1] + "\n")
			case k[0] == "Exec":
				b.WriteString("Exec=" + tool + " open " + sandbox + " -- " + k[1] + "\n")
			case copiedKeys[base]:
				value := k[1]
				if base == "Name" && i == 0 {
					value += suffix
				}
				b.WriteString(k[0] + "=" + value + "\n")
			}
		}
	}
	return b.String()
}

func dataHome() (string, error) {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local/share"), err
}

// publishLaunchers makes the launcher show exactly the apps this environment has now.
func (m *Manager) publishLaunchers(meta *Metadata) error {
	data, err := dataHome()
	if err != nil {
		return err
	}
	old := meta.Launchers
	written := map[string]bool{}
	shown := map[string]string{} // an entry's name in the sandbox, and on the desktop
	meta.Launchers = nil
	put := func(path string, content []byte) error {
		full := filepath.Join(data, path)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			return err
		}
		tmp := full + ".tmp-" + token()
		if err := os.WriteFile(tmp, content, 0644); err != nil {
			return err
		}
		if !written[path] {
			meta.Launchers = append(meta.Launchers, path)
			written[path] = true
		}
		return os.Rename(tmp, full)
	}
	if meta.Permissions.Wayland && meta.Generation != "" {
		entries, err := m.sandboxEntries(*meta)
		if err != nil {
			return err
		}
		// Icons: the sandbox's system's, and its home's (looked at first).
		type place struct {
			root   *os.Root
			prefix string
		}
		var places []place
		look := func(dir, prefix string) {
			if r, err := os.OpenRoot(dir); err == nil {
				places = append(places, place{r, prefix})
			}
		}
		if !meta.System {
			look(m.home(meta.Name), homeApps+"/icons/hicolor/")
		}
		look(m.root(*meta), "usr/share/icons/hicolor/")
		defer func() {
			for _, p := range places {
				p.root.Close()
			}
		}()
		suffix := " (" + meta.Name + ")"
		if meta.App != nil && meta.App.Name == meta.Name {
			suffix = ""
		}
		for _, e := range entries {
			icon := ""
			if name := e.groups[0].get("Icon"); meta.System && iconName.MatchString(name) {
				icon = name // the system's own icon, which the desktop has
			} else if iconName.MatchString(name) {
				for _, p := range places {
					files, _ := fs.Glob(p.root.FS(), p.prefix+"*/apps/"+name+".*")
					for _, f := range files {
						ext := filepath.Ext(f)
						content, err := readWithin(p.root, f)
						if err != nil || (ext != ".png" && ext != ".svg") || filepath.Base(f) != name+ext {
							continue
						}
						size := filepath.Base(filepath.Dir(filepath.Dir(f)))
						icon = "system-sandbox." + meta.Name + "." + name
						if err = put("icons/hicolor/"+size+"/apps/"+icon+ext, content); err != nil {
							return err
						}
					}
					if icon != "" {
						break
					}
				}
			}
			tool := "system-sandbox"
			if home, e := os.UserHomeDir(); e != nil || m.Store != filepath.Join(home, ".local/share/system-sandbox") {
				tool += " --store " + m.Store
			}
			// A system app's entry takes the place of the system's, of the same name, so
			// that the app starts nowhere else, and stays the default for its files.
			file := "applications/system-sandbox." + meta.Name + "." + e.file
			if meta.System {
				file = "applications/" + e.file
			}
			if err = put(file, []byte(e.launcherText(tool, meta.Name, suffix, icon))); err != nil {
				return err
			}
			shown[e.file] = filepath.Base(file)
		}
	}
	if !meta.System {
		want := map[string]string{}
		for kind, entry := range sandboxDefaults(m.home(meta.Name)) {
			if shown[entry] != "" {
				want[kind] = shown[entry]
			}
		}
		config, err := configHome()
		if err != nil {
			return err
		}
		if err = editDefaults(filepath.Join(config, "mimeapps.list"), "system-sandbox."+meta.Name+".", want); err != nil {
			return err
		}
	}
	for _, path := range old {
		if !written[path] && filepath.IsLocal(path) && (strings.HasPrefix(filepath.Base(path), "system-sandbox.") || meta.System && strings.HasPrefix(path, "applications/")) {
			os.Remove(filepath.Join(data, path))
		}
	}
	// Optional on a system without a desktop.
	if len(old)+len(meta.Launchers) > 0 {
		_ = exec.Command("update-desktop-database", "-q", filepath.Join(data, "applications")).Run()
	}
	return nil
}

// export shows a sandbox's apps in the launcher as they are now. Apps that a program in
// the sandbox installs into its home, as App Katalog does, appear this way: at this
// command, and when the sandbox starts a program or a program run in front ends.
func (m *Manager) export(name string) error {
	lock, err := m.lockWait(name, 30*time.Second)
	if err != nil {
		return err
	}
	defer unlock(lock)
	meta, err := m.read(name)
	if err != nil {
		return err
	}
	return m.saveWithLaunchers(&meta)
}

func (m *Manager) saveWithLaunchers(meta *Metadata) error {
	if err := m.publishLaunchers(meta); err != nil {
		return err
	}
	return m.save(*meta)
}
