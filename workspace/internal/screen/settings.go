package screen

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/codemodify/blinux/workspace/internal/atlogin"
	"github.com/codemodify/blinux/workspace/internal/colours"
	"github.com/codemodify/blinux/workspace/wsapi"
	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
	"goframework.io/terminal-ui/desktoplook"
	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
)

// The settings page's words for the choices it offers.
var (
	baseTitles   = []string{"The terminal's own", "Dark", "Light", "Like the desktop"}
	linesTitles  = []string{"Rounded", "Light", "Heavy", "Double", "ASCII"}
	accentTitles = []string{"The theme's own", "Cyan", "Blue", "Green", "Yellow", "Magenta", "Red"}
	layoutTitles = []string{"Main and stack", "Columns", "Rows", "Grid", "Stacked"}
)

// coloursFile is the colours' file; "" with no configuration folder.
func (thisRef *Screen) coloursFile() string {
	if thisRef.options.Config == "" {
		return ""
	}
	return filepath.Join(thisRef.options.Config, wsapi.ThemeFile)
}

// followColours sets the colours from their file, and again at each change
// of it, by the settings page or by hand.
func (thisRef *Screen) followColours() {
	path := thisRef.coloursFile()
	if path == "" {
		return
	}
	told := ""
	// the desktop's look underneath (R1041), the file's lines on top: a
	// base there sets the colours, none lets the desktop's through
	desktoplook.Watch(thisRef.app, path, func(err error) {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, vfs.ErrNotExist) || err.Error() == told {
			return
		}
		told = err.Error()
		thisRef.options.Logf("the colours: %v", err)
		widgets.Notify(thisRef.app, "The colours' file: "+err.Error(), widgets.Warning)
	})
}

// showKeysLine shows the keys' line at the bottom, or not, as the settings
// say.
func (thisRef *Screen) showKeysLine() {
	wanted := !thisRef.state.Settings.HideKeys
	if thisRef.locked() || wanted == slices.Contains(thisRef.root.Children(), ui.Widget(thisRef.hints)) {
		return
	}
	thisRef.root.Clear()
	if wanted {
		thisRef.root.Add(thisRef.top, thisRef.middle, thisRef.hints)
	} else {
		thisRef.root.Add(thisRef.top, thisRef.middle)
	}
}

// setSettings changes the daemon's settings: f changes them as they are.
func (thisRef *Screen) setSettings(change func(*wsapi.Settings)) {
	settings := thisRef.state.Settings
	settings.ProjectFolders = slices.Clone(settings.ProjectFolders)
	change(&settings)
	thisRef.state.Settings = settings // shown at once; the daemon's state follows
	thisRef.showKeysLine()
	thisRef.showRail()
	thisRef.bar.Invalidate()
	thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.SetSettings(ctx, settings) })
}

// The console's text sizes offered.
var (
	consoleSizes      = []int{0, 14, 16, 18, 20, 24, 28, 32, 40}
	consoleSizeTitles = []string{"By the screen", "14 pixels", "16 pixels", "18 pixels", "20 pixels", "24 pixels", "28 pixels", "32 pixels", "40 pixels"}
)

// What a login starts, as the settings page names it.
var (
	atLoginModes  = []string{atlogin.Off, atlogin.On, atlogin.Console}
	atLoginTitles = []string{"Off", "Text console", "Graphics card"}
)

// showSettings shows the workspace's own settings, on one page: each
// change applies at once and is kept.
func (thisRef *Screen) showSettings() {
	settings := thisRef.state.Settings
	form := widgets.NewForm()
	form.SetLabelWidth(16)
	form.SetButtons("", "Close")

	if folder := thisRef.options.Config; folder != "" {
		atLogin := widgets.NewSelectField(atLoginTitles...)
		atLogin.SetValue(atLoginTitles[max(slices.Index(atLoginModes, atlogin.Mode(folder)), 0)])
		form.AddField("atLogin", "Start", atLogin).Help("At a login on a text console. Off: the plain shell, the workspace when asked for. Graphics card: drawn by terminal-workspace-console, with its own font and a mouse.").
			OnChange(func(value any) {
				mode := atLoginModes[max(slices.Index(atLoginTitles, fmt.Sprint(value)), 0)]
				if err := atlogin.Set(folder, mode); err != nil {
					widgets.Notify(thisRef.app, err.Error(), widgets.Failure)
				}
			})
	}

	if path := thisRef.coloursFile(); path != "" {
		chosen, err := colours.Read(path)
		if err != nil {
			widgets.Notify(thisRef.app, "The colours' file: "+err.Error(), widgets.Warning)
		}
		base := widgets.NewSelectField(baseTitles...)
		base.SetValue(baseTitles[max(slices.Index(colours.Bases, chosen.Base), 0)])
		lines := widgets.NewSelectField(linesTitles...)
		lines.SetValue(linesTitles[max(slices.Index(colours.Lines, chosen.Lines), 0)])
		accent := widgets.NewSelectField(accentTitles...)
		accent.SetValue(accentTitles[slices.Index(colours.Accents, chosen.Accent)+1])
		write := func(any) {
			choices := colours.Choices{Base: colours.Bases[max(base.Index(), 0)], Lines: colours.Lines[max(lines.Index(), 0)]}
			if index := accent.Index(); index > 0 {
				choices.Accent = colours.Accents[index-1]
			}
			if err := colours.Write(path, choices); err != nil {
				widgets.Notify(thisRef.app, err.Error(), widgets.Failure)
			}
		}
		form.AddField("base", "Colours", base).OnChange(write)
		form.AddField("accent", "Accent", accent).Help("With the terminal's own colours.").OnChange(write)
		item := form.AddField("lines", "Borders", lines).OnChange(write)
		item.AddButton("Edit the file…", func() {
			if _, err := disk.ReadFile(path); errors.Is(err, vfs.ErrNotExist) {
				write(nil) // the file to edit, with the choices as they are
			}
			form.Cancel()
			thisRef.open(wsapi.Open{Name: "colours", Folder: thisRef.options.Config,
				Command: []string{"sh", "-c", `exec ${VISUAL:-${EDITOR:-vi}} "$1"`, "sh", path}})
		})
	}

	layout := widgets.NewSelectField(layoutTitles...)
	layout.SetValue(layoutTitles[max(slices.Index(wsapi.Layouts, settings.Layout), 0)])
	form.AddField("layout", "New workspaces", layout).OnChange(func(any) {
		thisRef.setSettings(func(s *wsapi.Settings) { s.Layout = wsapi.Layouts[max(layout.Index(), 0)] })
	})

	for _, each := range []struct{ name, label, title string }{
		{"load", "Top bar", "CPU and memory"},
		{"machine", "", "Battery, network, sound, update"},
		{"clock", "", "The clock"},
		{"keys", "Bottom line", "The F-keys"},
	} {
		field := widgets.NewSwitchField(each.title)
		var hidden bool
		switch each.name {
		case "load":
			hidden = settings.HideLoad
		case "machine":
			hidden = settings.HideMachine
		case "clock":
			hidden = settings.HideClock
		case "keys":
			hidden = settings.HideKeys
		}
		field.SetValue(!hidden)
		name := each.name
		form.AddField(name, each.label, field).OnChange(func(value any) {
			hide := value != true
			thisRef.setSettings(func(s *wsapi.Settings) {
				switch name {
				case "load":
					s.HideLoad = hide
				case "machine":
					s.HideMachine = hide
				case "clock":
					s.HideClock = hide
				case "keys":
					s.HideKeys = hide
				}
			})
		})
	}

	sizes := widgets.NewSelectField(consoleSizeTitles...)
	sizes.SetValue(consoleSizeTitles[max(slices.Index(consoleSizes, settings.ConsoleTextSize), 0)])
	form.AddField("consoleSize", "Console text", sizes).Help("On the graphics card's console: changes at once.").OnChange(func(any) {
		thisRef.setSettings(func(s *wsapi.Settings) { s.ConsoleTextSize = consoleSizes[max(sizes.Index(), 0)] })
	})

	folders := widgets.NewTextField("the home folder")
	folders.SetValue(strings.Join(settings.ProjectFolders, ", "))
	var pending *ui.Timer
	form.AddField("folders", "Projects under", folders).Help("Folders, a comma between two; ~ is the home folder.").
		OnChange(func(value any) {
			if pending != nil {
				pending.Stop()
			}
			text, _ := value.(string)
			pending = thisRef.app.After(700*time.Millisecond, func() {
				var list []string
				for _, each := range strings.Split(text, ",") {
					if each = strings.TrimSpace(each); each != "" {
						list = append(list, each)
					}
				}
				thisRef.setSettings(func(s *wsapi.Settings) { s.ProjectFolders = list })
			})
		})
	tags := widgets.NewSwitchField("Tag lines on their borders")
	tags.SetValue(!settings.HideTags)
	form.AddField("tags", "Windows", tags).OnChange(func(value any) {
		hide := value != true
		thisRef.setSettings(func(s *wsapi.Settings) { s.HideTags = hide })
	})
	form.AddText("Changes apply at once. The file " + filepath.Join("~/.config", wsapi.Name, wsapi.SettingsFile) +
		" holds them, and the colours' file " + wsapi.ThemeFile + " beside it: edited by hand, they apply at once too.")

	layer := widgets.ShowForm(thisRef.app, "Settings", form)
	thisRef.overlay = layer
	layer.OnClose(func() {
		thisRef.app.Do(func() {
			if thisRef.overlay == layer {
				thisRef.overlay = nil
			}
			thisRef.sync()
		})
	})
}
