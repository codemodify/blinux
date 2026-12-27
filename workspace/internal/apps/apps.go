// Package apps lists the apps the Terminal Workspace can open in a window:
// those whose desktop entries say they run in a terminal (Terminal=true:
// App Katalog writes it for each text app it installs), and the system's
// own text tools, Settings and App Katalog, where they are installed.
//
// It reads only what the launcher needs, the freedesktop way: the folders
// applications/ under $XDG_DATA_HOME and $XDG_DATA_DIRS, the first entry of
// an ID winning; Hidden, NoDisplay, OnlyShowIn and a TryExec not found
// leave an entry out. It stands in for the framework's reader of installed
// apps (R810, system-apps), which clinux's shell needs too.
package apps

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/codemodify/blinux/workspace/layoutfile"
	disk "goframework.io/vfs-source-disk"
)

// App is an app to open in a window.
type App struct {
	// ID is its desktop entry's ID: "org.example.Tool"; a built-in one's
	// program.
	ID      string
	Name    string
	Comment string
	// Command is its program and arguments.
	Command []string
	// Folder is where it starts; "" for the home folder.
	Folder string
}

// builtin are the system's own text tools: shown where their program is
// installed and no entry names it already.
var builtin = []App{
	{ID: "system-config-tui", Name: "Settings", Comment: "The system's settings", Command: []string{"system-config-tui"}},
	{ID: "appkatalog-tui", Name: "App Katalog", Comment: "Find, install and update apps", Command: []string{"appkatalog-tui"}},
}

// Folders are the folders desktop entries are read from, the most
// important first: $XDG_DATA_HOME's (~/.local/share), then
// $XDG_DATA_DIRS' (/usr/local/share, /usr/share).
func Folders(getenv func(string) string, home string) []string {
	data := getenv("XDG_DATA_HOME")
	if data == "" && home != "" {
		data = filepath.Join(home, ".local", "share")
	}
	dirs := getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	var folders []string
	for _, folder := range append([]string{data}, filepath.SplitList(dirs)...) {
		if folder == "" || !filepath.IsAbs(folder) {
			continue
		}
		if applications := filepath.Join(folder, "applications"); !slices.Contains(folders, applications) {
			folders = append(folders, applications)
		}
	}
	return folders
}

// List lists the apps, by name. lookPath finds a program (exec.LookPath).
func List(folders []string, lookPath func(string) (string, error)) []App {
	seen := map[string]bool{}
	var apps []App
	for _, root := range folders {
		walk(root, "", func(id, path string) {
			if seen[id] {
				return
			}
			seen[id] = true // a hidden one hides those after it too
			data, err := disk.ReadFile(path)
			if err != nil {
				return
			}
			if app, ok := parse(id, string(data), lookPath); ok {
				apps = append(apps, app)
			}
		})
	}
	for _, app := range builtin {
		named := slices.ContainsFunc(apps, func(each App) bool {
			return len(each.Command) > 0 && filepath.Base(each.Command[0]) == app.Command[0]
		})
		if _, err := lookPath(app.Command[0]); err == nil && !named {
			apps = append(apps, app)
		}
	}
	slices.SortStableFunc(apps, func(a, b App) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return apps
}

// Installed lists the apps of this system and user.
func Installed() []App {
	home, _ := os.UserHomeDir()
	return List(Folders(os.Getenv, home), exec.LookPath)
}

// walk gives each .desktop file under root, with its ID (its path under
// root, / made -).
func walk(root, prefix string, each func(id, path string)) {
	entries, err := disk.ReadDir(filepath.Join(root, prefix))
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := filepath.Join(prefix, entry.Name)
		switch {
		case entry.IsDir():
			walk(root, name, each)
		case strings.HasSuffix(entry.Name, ".desktop"):
			id := strings.ReplaceAll(strings.TrimSuffix(name, ".desktop"), string(filepath.Separator), "-")
			each(id, filepath.Join(root, name))
		}
	}
}

// parse reads an entry's [Desktop Entry] group: an app that runs in a
// terminal, to be shown.
func parse(id, text string, lookPath func(string) (string, error)) (App, bool) {
	values := map[string]string{}
	inGroup := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inGroup = line == "[Desktop Entry]"
			continue
		}
		if !inGroup || line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[strings.TrimSpace(key)] = unescape(strings.TrimSpace(value))
		}
	}
	if values["Type"] != "Application" || values["Terminal"] != "true" || values["Hidden"] == "true" ||
		values["NoDisplay"] == "true" || values["OnlyShowIn"] != "" || values["Name"] == "" || values["Exec"] == "" {
		return App{}, false
	}
	if try := values["TryExec"]; try != "" {
		if _, err := lookPath(try); err != nil {
			return App{}, false
		}
	}
	words, err := layoutfile.Split(values["Exec"])
	if err != nil {
		return App{}, false
	}
	var command []string
	for _, word := range words {
		switch word {
		case "%f", "%F", "%u", "%U", "%i", "%c", "%k", "%d", "%D", "%n", "%N", "%v", "%m":
			continue // no file is opened, no icon given
		}
		command = append(command, strings.ReplaceAll(word, "%%", "%"))
	}
	if len(command) == 0 {
		return App{}, false
	}
	return App{ID: id, Name: values["Name"], Comment: values["Comment"], Command: command, Folder: values["Path"]}, true
}

// unescape reads a desktop entry's string escapes: \s \n \t \r \\.
func unescape(value string) string {
	if !strings.Contains(value, `\`) {
		return value
	}
	return strings.NewReplacer(`\s`, " ", `\n`, "\n", `\t`, "\t", `\r`, "\r", `\\`, `\`).Replace(value)
}
