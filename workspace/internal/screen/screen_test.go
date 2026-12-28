package screen

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codemodify/blinux/workspace/internal/apps"
	"github.com/codemodify/blinux/workspace/internal/atlogin"
	"github.com/codemodify/blinux/workspace/internal/cast"
	"github.com/codemodify/blinux/workspace/internal/colours"
	"github.com/codemodify/blinux/workspace/internal/faketerm"
	"github.com/codemodify/blinux/workspace/internal/model"
	"github.com/codemodify/blinux/workspace/internal/projects"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/termapi"
	look "goframework.io/desktop-look"
	ui "goframework.io/terminal-ui"
	"goframework.io/terminal/input"
	"goframework.io/terminal-ui/desktoplook"
	"goframework.io/terminal-ui/uitest"
)

// fixture is the screen on a terminal in memory, on the real desk (the
// daemon's model, in process) over a fake terminald.
type fixture struct {
	t         *testing.T
	driver    *uitest.Driver
	screen    *Screen
	desk      *model.Model
	terminald *faketerm.Terminald
	left      bool
	lock      sync.Mutex
	others    []func(wsapi.State) // more screens told the desk
}

// ownWorkspace starts the fixture's screen as one of several monitors'.
var ownWorkspace bool

func start(t *testing.T) *fixture {
	t.Helper()
	return startWith(t, nil)
}

// startWith starts the fixture on a desk with these projects.
func startWith(t *testing.T, store *projects.Store) *fixture {
	t.Helper()
	return startFull(t, store, "")
}

// startWithConfig starts the fixture with this configuration folder.
func startWithConfig(t *testing.T, config string) *fixture {
	t.Helper()
	return startFull(t, nil, config)
}

func startFull(t *testing.T, store *projects.Store, config string) *fixture {
	t.Helper()
	f := &fixture{t: t, terminald: faketerm.New()}
	f.driver = uitest.NewDriver(t, uitest.Size(120, 32), uitest.Unchecked())
	f.desk = model.New(model.Options{Sessions: f.terminald, Projects: store,
		Changed: func(state wsapi.State) {
			f.driver.App.Do(func() {
				if f.screen != nil {
					f.screen.SetState(state)
				}
			})
			f.lock.Lock()
			others := slices.Clone(f.others)
			f.lock.Unlock()
			for _, other := range others {
				other(state)
			}
		}})
	f.terminald.Changed = func(list []termapi.Session) {
		f.desk.SetSessions(list)
		f.driver.App.Do(func() {
			if f.screen != nil {
				f.screen.SetSessions(list)
			}
		})
	}
	f.screen = New(f.driver.App, Options{Workspaces: f.desk, Sessions: f.terminald, Leave: func() { f.left = true }, Config: config,
		OwnWorkspace: ownWorkspace,
		Who: "ws", CheckPassword: func(password []byte) (string, error) {
			if string(password) == "right" {
				return "", nil
			}
			return "", errWrongPassword
		},
		Apps: func() []apps.App {
			return []apps.App{{ID: "htop", Name: "Htop", Comment: "Processes", Command: []string{"htop"}},
				{ID: "system-config-tui", Name: "Settings", Command: []string{"system-config-tui"}}}
		}})
	f.driver.Start(f.screen.Root())
	f.screen.SetConnected(true)
	f.screen.SetTerminald(true)
	f.desk.SetSessions(nil)
	state, _ := f.desk.Get(context.Background())
	f.screen.SetState(state)
	return f
}

func (thisRef *fixture) wait(what string, condition func() bool) {
	thisRef.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			state, _ := thisRef.desk.Get(context.Background())
			thisRef.t.Fatalf("waited for %s; written to t1 %q; the desk %+v; the screen:\n%s", what, thisRef.terminald.Written("t1"), state, thisRef.driver.Screen())
		}
		time.Sleep(5 * time.Millisecond)
		thisRef.driver.Settle()
	}
}

// workspace is the workspace shown, as the daemon has it, once the screen
// shows the same (the zero workspace until then).
func (thisRef *fixture) workspace() wsapi.Workspace {
	state, _ := thisRef.desk.Get(context.Background())
	workspace, _ := state.Workspace(state.Current)
	shown := thisRef.screen.current()
	if shown.ID != workspace.ID || shown.Layout != workspace.Layout || shown.Zoomed != workspace.Zoomed ||
		shown.Focus != workspace.Focus || len(shown.Windows) != len(workspace.Windows) {
		return wsapi.Workspace{Layout: "not yet shown"}
	}
	for i := range shown.Windows {
		if !reflect.DeepEqual(shown.Windows[i], workspace.Windows[i]) {
			return wsapi.Workspace{Layout: "not yet shown"}
		}
	}
	return workspace
}

func (thisRef *fixture) has(text string) func() bool {
	return func() bool { return strings.Contains(thisRef.driver.Screen(), text) }
}

// TestTheDesk: a first shell, typing reaching it and the F-keys not, a
// second window beside it, the layouts, float, zoom, close.
func TestTheDesk(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.wait("the bar and the keys", func() bool {
		lines := f.driver.Lines()
		return strings.Contains(lines[0], "[1]") && strings.Contains(lines[len(lines)-1], "New")
	})
	f.wait("the window with the keyboard", func() bool { p := f.screen.panes["t1"]; return p != nil && p.view.HasFocus() })
	f.driver.Type("hello")
	f.wait("typing reaching the program", f.has("hello"))
	f.driver.Press("tab")
	f.wait("Tab reaching the program", func() bool { return strings.HasSuffix(f.terminald.Written("t1"), "hello\t") })
	f.driver.Press("f2")
	f.wait("a second window", func() bool { return len(f.workspace().Windows) == 2 && f.has("session t2")() })
	if written := f.terminald.Written("t1") + f.terminald.Written("t2"); strings.Contains(written, "\x1b") {
		t.Fatalf("an F-key reached a program: %q", written)
	}
	// main layout: two windows side by side, each with its border
	lines := f.driver.Lines()
	if row := lines[2]; !strings.Contains(row, "session t1") || !strings.Contains(row, "session t2") {
		t.Fatalf("not side by side:\n%s", f.driver.Screen())
	}
	f.driver.Press("f5")
	f.wait("columns", func() bool { return f.workspace().Layout == wsapi.Columns })
	f.driver.Press("f5")
	f.wait("rows", func() bool { return f.workspace().Layout == wsapi.Rows })
	f.wait("one under another", func() bool {
		lines := f.driver.Lines()
		return strings.Contains(lines[2], "session t1") && !strings.Contains(lines[2], "session t2")
	})
	f.driver.Press("f7")
	f.wait("zoomed", func() bool { return f.workspace().Zoomed && !f.has("session t1")() })
	f.driver.Press("f7")
	f.wait("unzoomed", func() bool { return !f.workspace().Zoomed && f.has("session t1")() })
	f.driver.Press("f6")
	f.wait("floating", func() bool { w := f.workspace(); return len(w.Windows) == 2 && w.Windows[1].Floating })
	f.driver.Press("f3")
	f.wait("the previous window focused", func() bool { w := f.workspace(); return len(w.Windows) == 2 && w.Focus == w.Windows[0].ID })
	f.driver.Press("f8")
	f.wait("closed", func() bool { return len(f.workspace().Windows) == 1 })
	if list, _ := f.terminald.List(context.Background()); len(list) != 1 || list[0].ID != "t2" {
		t.Fatalf("terminald's sessions after closing: %+v", list)
	}
}

// TestBusyAsks: closing a window with a program running asks first.
func TestBusyAsks(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.terminald.SetBusy("t1", true)
	f.driver.Press("f8")
	f.wait("the question", f.has("Close the window?"))
	f.driver.Press("escape")
	f.wait("kept", func() bool { return f.screen.dialog == nil })
	if len(f.workspace().Windows) != 1 {
		t.Fatal("a busy window closed without asking")
	}
	f.driver.Press("f8")
	f.wait("the question again", f.has("Close the window?"))
	f.driver.Press("shift+tab") // from Keep it to Close the window
	f.driver.Press("enter")
	f.wait("closed", func() bool { return len(f.workspace().Windows) == 0 })
}

// TestWorkspacesAndScratch: a second workspace, going back and forth, the
// scratch window shown and hidden, exit typed taking a window away.
func TestWorkspacesAndScratch(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("shift+f2")
	f.wait("a second workspace, empty", func() bool { return f.has("[2]")() && f.has("has no windows")() })
	f.driver.Press("f11")
	f.wait("back on the first", func() bool { return f.has("[1]")() && f.has("session t1")() })
	f.driver.Press("f10")
	f.wait("the scratch window", func() bool { return f.has("scratch")() && f.has("session t2")() })
	f.driver.Press("f10")
	f.wait("hidden", func() bool {
		for _, w := range f.workspace().Windows {
			if w.Scratch {
				return w.Minimised
			}
		}
		return false
	})
	f.driver.Press("f10")
	f.wait("shown again", func() bool {
		w := f.workspace()
		return len(w.Windows) == 2 && !w.Windows[1].Minimised && w.Focus == w.Windows[1].ID
	})
	f.terminald.End("t1") // exit typed
	f.wait("its window gone", func() bool { return len(f.workspace().Windows) == 1 })
	f.driver.Press("shift+f8")
	f.wait("left", func() bool { return f.left })
}

// TestMenuAndPalette: F9 opens the menus, F1 the commands.
func TestMenuAndPalette(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f9")
	f.wait("the Workspace menu", f.has("New workspace"))
	f.driver.Press("escape")
	f.wait("closed", func() bool { return !f.has("New workspace")() })
	f.driver.Press("f1")
	f.wait("the palette", f.has("Type a command"))
	f.driver.Type("zoom")
	f.driver.Press("enter")
	f.wait("zoomed from the palette", func() bool { return f.workspace().Zoomed })
}

// TestDragFloating: a floating window moved by its top border.
func TestDragFloating(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f6")
	f.wait("floating", func() bool { w := f.workspace(); return len(w.Windows) == 1 && w.Windows[0].Floating })
	f.driver.Settle()
	before := f.workspace().Windows[0].Rect
	// the desk starts on the second line: its top border is at Y+1
	f.driver.Drag(uitestPoint(before.X+3, before.Y+1), uitestPoint(before.X+8, before.Y+4))
	f.wait("moved", func() bool {
		r := f.workspace().Windows[0].Rect
		return r.X == before.X+5 && r.Y == before.Y+3
	})
}

// TestShiftKeys: Shift+F-keys run the workspace's commands and never reach
// the program (on the Linux console, terminal-ui gives F13 to F20 as them).
func TestShiftKeys(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("shift+f5") // move and size
	f.wait("placing", func() bool { return f.screen.placing != "" })
	f.driver.Press("left", "left", "enter")
	f.wait("placed", func() bool { return f.screen.placing == "" })
	f.driver.Press("shift+f2") // a new workspace
	f.wait("a second workspace", f.has("[2]"))
	if written := f.terminald.Written("t1"); written != "" {
		t.Fatalf("keys reached the program: %q", written)
	}
}

// TestProjects: the project picker from the palette, the project's layout
// asked about and run, saved as a layout of the user's and opened again.
func TestProjects(t *testing.T) {
	home := t.TempDir()
	folder := filepath.Join(home, "src", "proj")
	if err := os.MkdirAll(filepath.Join(folder, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(folder, wsapi.ProjectFile), []byte("name proj\nlayout columns\nwindow edit\n  run make\nwindow b\n"), 0o600)
	store := projects.New(projects.Options{Home: home, State: filepath.Join(home, "state.json"),
		Layouts: filepath.Join(home, "layouts")})
	f := startWith(t, store)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f1")
	f.wait("the palette", f.has("Type a command"))
	f.driver.Type("open a project")
	f.driver.Press("enter")
	f.wait("the projects", func() bool { return f.has("Type to find a project")() && f.has("layout, asks")() })
	f.driver.Type("prj")
	f.driver.Press("enter")
	f.wait("the question", func() bool { return f.has("Run the project's layout?")() && f.has("make")() })
	f.driver.Press("shift+tab")
	f.driver.Press("enter")
	f.wait("the project's windows", func() bool {
		w := f.workspace()
		return w.Name == "proj" && w.Layout == wsapi.Columns && len(w.Windows) == 2 && w.Folder == folder
	})
	if typed := f.terminald.Written("t2"); typed != "make\r" {
		t.Fatalf("typed in the first window: %q", typed)
	}
	// saved as a layout of mine, then opened again
	f.driver.Press("f1")
	f.wait("the palette", f.has("Type a command"))
	f.driver.Type("save the layout")
	f.driver.Press("enter")
	f.wait("where to", f.has("As a layout of mine"))
	f.driver.Press("tab")
	f.driver.Press("enter")
	f.wait("its name", func() bool { return f.screen.dialog != nil && !f.has("As a layout of mine")() })
	f.driver.Press("backspace", "backspace", "backspace", "backspace") // "proj"
	f.driver.Type("mine")
	f.driver.Press("enter")
	f.wait("saved", func() bool { _, err := os.Stat(filepath.Join(home, "layouts", "mine.layout")); return err == nil })
	f.driver.Press("f1")
	f.wait("the palette", f.has("Type a command"))
	f.driver.Type("open a saved layout")
	f.driver.Press("enter")
	f.wait("the layouts", f.has("Type to find a layout"))
	f.driver.Press("enter")
	f.wait("opened again", func() bool {
		w := f.workspace()
		return w.Name == "proj" && w.Folder == "" && len(w.Windows) == 2
	})
}

// TestOpenAnApp: the launcher lists the apps and opens the one chosen in a
// window of its own, its program in place of the shell.
func TestOpenAnApp(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f9")
	f.wait("the menus", f.has("New workspace"))
	f.driver.Press("right")
	f.wait("the Window menu", f.has("Open an app"))
	f.driver.Press("escape", "escape")
	f.driver.Press("f1")
	f.wait("the palette", f.has("Type a command"))
	f.driver.Type("open an app")
	f.driver.Press("enter")
	f.wait("the apps", func() bool { return f.has("Type to find an app")() && f.has("Processes")() })
	f.driver.Type("sett")
	f.driver.Press("enter")
	f.wait("its window", func() bool { return len(f.workspace().Windows) == 2 })
	list, _ := f.terminald.List(context.Background())
	if len(list) != 2 || !slices.Equal(list[1].Command, []string{"system-config-tui"}) || list[1].Name != "Settings" {
		t.Fatalf("opened %+v", list)
	}
}

// TestProgramsActionsAndNotices: a window's program offers an action, which
// the palette lists and runs; its notice is shown, and listed later.
func TestProgramsActionsAndNotices(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	window := f.workspace().Windows[0]
	var chosen []wsapi.Chosen
	var lock sync.Mutex
	f.desk.SetChosen(func(c wsapi.Chosen) { lock.Lock(); chosen = append(chosen, c); lock.Unlock() })
	programs := f.desk.Programs()
	if _, err := programs.SetActions(context.Background(), wsapi.Actions{Window: window.ID,
		Actions: []wsapi.Action{{ID: "fetch", Title: "Fetch the mail"}}}); err != nil {
		t.Fatal(err)
	}
	f.wait("the action", func() bool { w := f.workspace(); return len(w.Windows) == 1 && len(w.Windows[0].Actions) == 1 })
	f.driver.Press("f1")
	f.wait("the palette", f.has("Type a command"))
	f.driver.Type("fetch the mail")
	f.wait("the action listed", f.has("Fetch the mail"))
	f.driver.Press("enter")
	f.wait("chosen", func() bool {
		lock.Lock()
		defer lock.Unlock()
		return len(chosen) == 1 && chosen[0].Action == "fetch" && chosen[0].Window == window.ID
	})
	programs.Notify(context.Background(), wsapi.Notice{Window: window.ID, Text: "3 new mails", Level: wsapi.Success})
	f.wait("the notice shown", f.has("3 new mails"))
	// the actions go when the window loses the focus to one without
	f.driver.Press("f2")
	f.wait("a second window", func() bool { return len(f.workspace().Windows) == 2 })
	f.wait("its action gone from the commands", func() bool {
		_, ok := f.driver.App.Command("ws.do.0")
		return !ok
	})
}

// TestHome: a program's tile is on the home screen; arrows choose it and
// Enter brings its window back; Escape leaves the home screen.
func TestHome(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	window := f.workspace().Windows[0]
	if err := f.desk.Programs().SetTile(context.Background(), wsapi.Tile{Window: window.ID, Title: "Build",
		Lines: []string{"12 tests passed", "2 failed"}}); err != nil {
		t.Fatal(err)
	}
	f.driver.Press("f2")
	f.wait("a second window focused", func() bool { w := f.workspace(); return len(w.Windows) == 2 && w.Focus != window.ID })
	f.driver.App.RunCommand("ws.home")
	f.wait("the home screen", func() bool {
		return f.has("This machine")() && f.has("Notices")() && f.has("Workspaces")() && f.has("Build")() && f.has("2 failed")()
	})
	if f.has("session t1")() {
		t.Fatalf("the windows are still shown:\n%s", f.driver.Screen())
	}
	f.driver.Press("right", "right", "right", "enter") // machine, notices, workspaces, the build
	f.wait("the build's window focused, the windows back", func() bool {
		return f.workspace().Focus == window.ID && !f.screen.home && f.has("session t1")()
	})
	f.driver.App.RunCommand("ws.home")
	f.wait("home again", f.has("Escape shows the windows"))
	f.driver.Press("escape")
	f.wait("the windows again", func() bool { return !f.screen.home && f.has("session t1")() })
	f.driver.Press("f8")
	f.wait("the build's window closed", func() bool { return len(f.workspace().Windows) == 1 })
	state, _ := f.desk.Get(context.Background())
	if len(state.Tiles) != 0 {
		t.Fatalf("the closed window's tile is kept: %+v", state.Tiles)
	}
}

// TestSettings: the page sets the colours' file, the start at login and the
// daemon's settings, each at once; the bar and the keys' line follow.
func TestSettings(t *testing.T) {
	config := t.TempDir()
	f := startWithConfig(t, config)
	f.wait("a first window", f.has("session t1"))
	f.wait("the clock", func() bool { return strings.Contains(f.driver.Lines()[0], time.Now().Format("15:")) })
	f.driver.App.RunCommand("ws.settings")
	f.wait("the page", func() bool { return f.has("Settings")() && f.has("Start")() && f.has("Projects under")() })
	f.driver.Type("g") // the start at login: on the graphics card
	f.wait("the start at login on the console", func() bool { return atlogin.Mode(config) == atlogin.Console })
	f.driver.Press("tab")
	f.driver.Type("d") // Colours: Dark
	f.wait("the colours' file", func() bool {
		text, _ := os.ReadFile(filepath.Join(config, wsapi.ThemeFile))
		return strings.Contains(string(text), "base = dark")
	})
	f.wait("dark colours", func() bool { return f.driver.App.Theme().Text.Background != ui.ANSITheme().Text.Background })
	f.screen.setSettings(func(s *wsapi.Settings) { s.HideKeys, s.HideClock = true, true })
	f.wait("the daemon's settings", func() bool {
		state, _ := f.desk.Get(context.Background())
		return state.Settings.HideKeys && state.Settings.HideClock
	})
	f.driver.Press("escape")
	f.wait("the keys' line and the clock gone", func() bool {
		lines := f.driver.Lines()
		return !strings.Contains(lines[len(lines)-1], "Commands") && !strings.Contains(lines[0], time.Now().Format("15:"))
	})
}

// TestTwoScreens: the workspace on a second, larger screen; the screen used
// last sizes the windows, the other shows them at its sizes and says so.
func TestTwoScreens(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.wait("the first screen's size", func() bool { return f.terminald.Size("t1").Columns == 118 })
	other := uitest.NewDriver(t, uitest.Size(160, 50), uitest.Unchecked())
	var second *Screen
	second = New(other.App, Options{Workspaces: f.desk, Sessions: f.terminald})
	other.Start(second.Root())
	second.SetConnected(true)
	second.SetTerminald(true)
	f.lock.Lock()
	f.others = append(f.others, func(state wsapi.State) { other.App.Do(func() { second.SetState(state) }) })
	f.lock.Unlock()
	state, _ := f.desk.Get(context.Background())
	sessions, _ := f.terminald.List(context.Background())
	second.SetSessions(sessions)
	second.SetState(state)
	settle := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("waited for %s; t1 is %+v; the first screen:\n%s\nthe second:\n%s", what, f.terminald.Size("t1"), f.driver.Screen(), other.Screen())
			}
			time.Sleep(5 * time.Millisecond)
			f.driver.Settle()
			other.Settle()
		}
	}
	settle("the second screen started, sizing", func() bool { return f.terminald.Size("t1").Columns == 158 })
	settle("the first screen telling it", func() bool { return strings.Contains(f.driver.Lines()[0], "sized by another screen") })
	f.driver.Type("x") // the first screen used again
	settle("the first screen sizing again", func() bool {
		return f.terminald.Size("t1").Columns == 118 && strings.Contains(other.Lines()[0], "sized by another screen")
	})
}

// TestMonitors: two monitors' screens (OwnWorkspace) each show their own
// workspace; the one used sets the desk's current workspace, the other
// keeps its own; used again, a screen makes its workspace the current one
// (E3).
func TestMonitors(t *testing.T) {
	ownWorkspace = true
	t.Cleanup(func() { ownWorkspace = false })
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("shift+f2")
	f.wait("a second workspace, shown", func() bool { return f.screen.current().Name == "2" })
	f.driver.Press("f2")
	f.wait("its window", func() bool { return len(f.screen.current().Windows) == 1 })
	other := uitest.NewDriver(t, uitest.Size(120, 32), uitest.Unchecked())
	second := New(other.App, Options{Workspaces: f.desk, Sessions: f.terminald, OwnWorkspace: true})
	other.Start(second.Root())
	second.SetConnected(true)
	second.SetTerminald(true)
	f.lock.Lock()
	f.others = append(f.others, func(state wsapi.State) { other.App.Do(func() { second.SetState(state) }) })
	f.lock.Unlock()
	sessions, _ := f.terminald.List(context.Background())
	second.SetSessions(sessions)
	state, _ := f.desk.Get(context.Background())
	second.SetState(state)
	shown := func(s *Screen, d *uitest.Driver) string {
		var name string
		d.App.Do(func() { name = s.current().Name })
		d.Settle()
		return name
	}
	current := func() string {
		state, _ := f.desk.Get(context.Background())
		workspace, _ := state.Workspace(state.Current)
		return workspace.Name
	}
	settle := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("waited for %s: the first shows %s, the second %s, the desk's current %s", what,
					shown(f.screen, f.driver), shown(second, other), current())
			}
			time.Sleep(5 * time.Millisecond)
			f.driver.Settle()
			other.Settle()
		}
	}
	settle("the second monitor started on the desk's workspace", func() bool { return shown(second, other) == "2" })
	other.Press("alt+1")
	settle("workspace 1 on the second monitor, 2 kept on the first", func() bool {
		return shown(second, other) == "1" && shown(f.screen, f.driver) == "2" && current() == "1"
	})
	if strings.Contains(f.driver.Lines()[0], "sized by another screen") {
		t.Fatal("the first monitor says its windows are sized by the other, which shows other windows")
	}
	f.driver.Type("x") // the first monitor used again
	settle("its workspace the desk's current one, the second keeping 1", func() bool {
		return current() == "2" && shown(f.screen, f.driver) == "2" && shown(second, other) == "1"
	})
	other.Press("alt+2") // the same workspace on both
	settle("2 on both", func() bool { return shown(second, other) == "2" && shown(f.screen, f.driver) == "2" })
}

// TestClipboard: a program's copy (OSC 52) reaches the workspace's
// clipboard, which goes on to the terminal the workspace is in.
func TestClipboard(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	osc := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("copied in a window")) + "\x07"
	f.terminald.Write(context.Background(), termapi.Input{Session: "t1", Data: []byte(osc)})
	f.wait("the copy on the workspace's clipboard", func() bool {
		return f.driver.App.Clipboard().Paste() == "copied in a window"
	})
}

// TestLock: locked, the screen shows the lock page alone: no key reaches a
// window, Shift+F8 does not leave; a wrong password is told, the right one
// opens the desk. A daemon started again while a screen is locked is
// locked again by it.
func TestLock(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.App.RunCommand("ws.lock")
	f.wait("the lock page", func() bool { return f.has("Locked")() && f.has("password of ws")() && !f.has("session t1")() })
	f.wait("the desk locked", func() bool { state, _ := f.desk.Get(context.Background()); return state.Locked })
	written := f.terminald.Written("t1")
	f.driver.Press("shift+f8")
	f.driver.Press("f2")
	f.driver.Type("wrong")
	f.driver.Press("enter")
	f.wait("the wrong password told", f.has("That is not the password"))
	if f.left || f.terminald.Written("t1") != written || len(f.workspace().Windows) > 1 {
		t.Fatalf("keys got past the lock: left %v, written %q, the desk %+v", f.left, f.terminald.Written("t1"), f.workspace())
	}
	if strings.Contains(f.driver.Screen(), "wrong") {
		t.Fatal("the password shows")
	}
	f.driver.Type("right")
	f.driver.Press("enter")
	f.wait("the desk again", func() bool { return f.has("session t1")() && !f.has("Locked")() })
	f.wait("the desk open", func() bool { state, _ := f.desk.Get(context.Background()); return !state.Locked })

	// Locked, the daemon gone and back without its lock: locked again.
	f.driver.App.RunCommand("ws.lock")
	f.wait("locked again", func() bool { state, _ := f.desk.Get(context.Background()); return state.Locked && f.has("Locked")() })
	f.driver.App.Do(func() { f.screen.SetConnected(false) })
	f.desk.Lock(context.Background(), false) // a daemon started again
	f.driver.App.Do(func() { f.screen.SetConnected(true) })
	f.wait("the screen locking the new daemon", func() bool { state, _ := f.desk.Get(context.Background()); return state.Locked })
	if !f.has("Locked")() {
		t.Fatalf("the screen opened with the daemon's restart:\n%s", f.driver.Screen())
	}
}

// TestLockFromOutside: a lock from outside the screen (--lock) shows on
// it; opened on another screen, it goes from this one too.
func TestLockFromOutside(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.desk.Lock(context.Background(), true) // terminal-workspace-environment --lock
	f.wait("the lock page", f.has("Locked"))
	f.desk.Lock(context.Background(), false) // opened on another screen
	f.wait("the desk again", func() bool { return f.has("session t1")() && !f.has("Locked")() })
}

// TestGoto: one list finds a window on another workspace, an app (counted,
// and listed first after), a command.
func TestGoto(t *testing.T) {
	f := start(t)
	f.screen.options.State = t.TempDir()
	f.wait("a first window", f.has("session t1"))
	second, err := f.desk.AddWorkspace(context.Background(), wsapi.NewWorkspace{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.desk.Open(context.Background(), wsapi.Open{Workspace: second.ID, Name: "far away"}); err != nil {
		t.Fatal(err)
	}
	first, _ := f.desk.Get(context.Background())
	if _, err := f.desk.Show(context.Background(), first.Workspaces[0].ID), error(nil); err != nil {
		t.Fatal(err)
	}
	f.wait("the first workspace", func() bool { return f.screen.state.Current == first.Workspaces[0].ID })
	f.driver.App.RunCommand("ws.goto")
	f.wait("the list", f.has("Type to find a window"))
	if !f.has("Htop")() || !f.has("command · F1")() {
		t.Fatalf("the list lacks the apps or the commands:\n%s", f.driver.Screen())
	}
	f.driver.Type("far away")
	f.driver.Press("enter")
	f.wait("the window on the other workspace shown", func() bool { return f.screen.state.Current == second.ID })

	f.driver.App.RunCommand("ws.goto")
	f.wait("the list", f.has("Type to find a window"))
	f.driver.Type("settings")
	f.driver.Press("enter")
	f.wait("the app opened", func() bool {
		sessions, _ := f.terminald.List(context.Background())
		return slices.ContainsFunc(sessions, func(s termapi.Session) bool { return slices.Contains(s.Command, "system-config-tui") })
	})
	if apps := f.screen.appsByUse(); apps[0].ID != "system-config-tui" {
		t.Fatalf("the app used is not first: %+v", apps)
	}
}

// TestFind: text found in a window's scrollback, the next and the one
// before, Escape ends and the keys are the program's again.
func TestFind(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.terminald.Write(context.Background(), termapi.Input{Session: "t1", Data: []byte("alpha needle\r\nbeta\r\ngamma needle\r\n")})
	f.wait("the output", f.has("gamma needle"))
	f.driver.App.RunCommand("ws.find")
	f.wait("asked", f.has("Find in the window"))
	f.driver.Type("needle")
	f.driver.Press("enter")
	f.wait("the first found", f.has("1/2 · "))
	f.driver.Press("down")
	f.wait("the next", f.has("2/2 · "))
	f.driver.Press("up")
	f.wait("the one before", f.has("1/2 · "))
	written := f.terminald.Written("t1")
	f.driver.Press("escape")
	f.wait("the find ended", func() bool { return !f.has("/2 · ")() })
	f.driver.Type("x")
	f.wait("typing reaches the program again", func() bool { return f.terminald.Written("t1") != written })
}

// TestTogether: typing into every window of the workspace, then not.
func TestTogether(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f2")
	f.wait("a second window", func() bool { return len(f.workspace().Windows) == 2 })
	f.driver.App.RunCommand("ws.together")
	f.wait("told", f.has("Typing into every window"))
	f.driver.Type("both")
	f.wait("typed into both", func() bool {
		return strings.Contains(f.terminald.Written("t1"), "both") && strings.Contains(f.terminald.Written("t2"), "both")
	})
	f.driver.App.RunCommand("ws.together")
	f.wait("ended", func() bool { return !f.has("Typing into every window")() })
	f.driver.Type("one")
	f.wait("typed into the focused one", func() bool { return strings.Contains(f.terminald.Written("t2"), "one") })
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(f.terminald.Written("t1"), "one") {
		t.Fatal("still typed into the other window")
	}
}

// TestStatusMark: a window's state is marked on the taskbar.
func TestStatusMark(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	window := f.workspace().Windows[0]
	f.desk.Programs().SetStatus(context.Background(), wsapi.Status{Window: window.ID, State: wsapi.Failed, Text: "exit 2"})
	f.wait("the mark", func() bool { return strings.Contains(f.driver.Lines()[0], "!sh") })
	f.desk.Programs().SetStatus(context.Background(), wsapi.Status{Window: window.ID, State: wsapi.Waiting})
	f.wait("waiting", func() bool { return strings.Contains(f.driver.Lines()[0], "?sh") })
}

// TestActivityMark: a window watched, not looked at, is marked on the
// taskbar and on its workspace's name when its program writes; a bell
// marks it unwatched; looking at it takes the mark away (A5).
func TestActivityMark(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	first := f.workspace().Windows[0]
	f.driver.App.RunCommand("ws.watch")
	f.wait("the chooser", f.has("Watch sh for"))
	f.driver.Type("activ")
	f.driver.Press("enter")
	f.wait("watched", func() bool {
		state, _ := f.desk.Get(context.Background())
		window, _, _ := state.Window(first.ID)
		return window.Watch == wsapi.Activity
	})
	f.driver.Press("f2")
	f.wait("a second window", func() bool { return len(f.workspace().Windows) == 2 })
	f.terminald.Report("t1", func(s *termapi.Session) { s.Writing = true })
	f.wait("marked on the taskbar", func() bool { return strings.Contains(f.driver.Lines()[0], "#sh") })
	f.driver.Press("shift+f2") // a second workspace: the first's name is marked
	f.wait("marked on the workspace", func() bool { return strings.Contains(f.driver.Lines()[0], " 1#") })
	f.driver.Press("f11")
	f.driver.App.Do(func() { f.screen.focus(first.ID) })
	f.wait("looked at", func() bool { return !strings.Contains(f.driver.Lines()[0], "#") })
	f.terminald.Report("t2", func(s *termapi.Session) { s.Bell = time.Now() })
	f.wait("a bell", func() bool { return strings.Contains(f.driver.Lines()[0], "!sh") })
}

// TestOverview: Alt+0 shows every workspace's windows as tiles with their
// text; Enter goes to the one chosen; Alt+N shows workspace N (B10).
func TestOverview(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	first := f.workspace().Windows[0]
	f.driver.Press("shift+f2")
	f.wait("a second workspace", func() bool { return len(f.screen.state.Workspaces) == 2 && f.screen.current().Name == "2" })
	f.driver.Press("f2")
	f.wait("its window", func() bool { return len(f.workspace().Windows) == 1 })
	f.driver.Press("alt+0")
	f.wait("the overview", f.has("1 · sh"))
	f.wait("both tiles", f.has("2 · sh"))
	f.wait("the hint", f.has("Enter goes to the window"))
	f.driver.Press("left")
	f.driver.Press("enter")
	f.wait("the first window, on workspace 1", func() bool {
		return f.screen.current().Name == "1" && f.workspace().Focus == first.ID && !f.screen.overview
	})
	f.driver.Press("alt+2")
	f.wait("workspace 2", func() bool { return f.screen.current().Name == "2" })
	f.driver.Press("alt+1")
	f.wait("workspace 1", func() bool { return f.screen.current().Name == "1" })
	f.driver.Press("alt+7")
	f.wait("told", f.has("No workspace 7"))
	f.driver.Press("alt+0")
	f.wait("the overview again", f.has("Enter goes to the window"))
	f.driver.Press("escape")
	f.wait("gone", func() bool { return !f.screen.overview && !f.has("Enter goes to the window")() })
}

// TestFKeys: a window given the F-keys gets F2 (no new window), until
// Shift+F8 takes them back.
func TestFKeys(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.App.RunCommand("ws.fkeys")
	f.wait("told", f.has("The F-keys go to the window"))
	written := f.terminald.Written("t1")
	f.driver.Press("f2")
	f.wait("F2 sent to the program", func() bool { return f.terminald.Written("t1") != written })
	if len(f.workspace().Windows) != 1 {
		t.Fatal("F2 opened a window")
	}
	f.driver.Press("shift+f8")
	f.wait("taken back", func() bool { return !f.has("The F-keys go to the window")() })
	if f.left {
		t.Fatal("Shift+F8 left the workspace")
	}
	f.driver.Press("f2")
	f.wait("F2 the workspace's again", func() bool { return len(f.workspace().Windows) == 2 })
}

// TestSnap: a window snapped to the right half floats there; maximised it
// fills the desk.
func TestSnap(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	content := f.screen.desk.Content()
	f.driver.App.RunCommand("ws.snap.right")
	f.wait("snapped right", func() bool {
		w := f.workspace().Windows
		return len(w) == 1 && w[0].Floating && w[0].Rect.X == content.Width/2 && w[0].Rect.Width == content.Width-content.Width/2 && w[0].Rect.Height == content.Height
	})
	f.driver.App.RunCommand("ws.maximise")
	f.wait("maximised", func() bool {
		w := f.workspace().Windows
		return len(w) == 1 && w[0].Rect.X == 0 && w[0].Rect.Width == content.Width
	})
}

// TestBarRoom: where the windows do not fit, the load leaves the top bar
// first.
func TestBarRoom(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.App.Do(func() { f.screen.load = "cpu 10% · mem 20%"; f.screen.bar.Invalidate() })
	f.wait("the load shown", func() bool { return strings.Contains(f.driver.Lines()[0], "cpu 10%") })
	for i := range 6 {
		f.desk.Open(context.Background(), wsapi.Open{Name: fmt.Sprintf("a long window name %d", i)})
	}
	f.wait("the windows first", func() bool {
		line := f.driver.Lines()[0]
		return !strings.Contains(line, "cpu 10%") && strings.Contains(line, "a long window name 0")
	})
}

// TestCompose: lines composed are sent to the focused window as typed,
// then to every window.
func TestCompose(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f2")
	f.wait("a second window", func() bool { return len(f.workspace().Windows) == 2 })
	f.driver.App.RunCommand("ws.compose")
	f.wait("the composer", f.has("Compose"))
	f.driver.Type("echo a")
	f.driver.Press("enter")
	f.driver.Type("echo b")
	f.driver.Press("ctrl+enter")
	f.wait("sent to the focused one", func() bool { return strings.Contains(f.terminald.Written("t2"), "echo a\recho b\r") })
	if strings.Contains(f.terminald.Written("t1"), "echo a") {
		t.Fatal("sent to the other window too")
	}
	f.driver.App.RunCommand("ws.compose")
	f.wait("the composer again", f.has("Compose"))
	f.driver.Type("both")
	f.driver.Press("tab")
	f.driver.Press("tab")
	f.driver.Press("enter")
	f.wait("sent to both", func() bool {
		return strings.Contains(f.terminald.Written("t1"), "both\r") && strings.Contains(f.terminald.Written("t2"), "both\r")
	})
}

// TestTyped: the composer's text as typed.
func TestTyped(t *testing.T) {
	for text, want := range map[string]string{"": "", " \n\n": "", "ls": "ls\r", "a\r\nb\n\n": "a\rb\r", "a\n\nb": "a\r\rb\r"} {
		if got := typed(text); got != want {
			t.Errorf("typed(%q) = %q, want %q", text, got, want)
		}
	}
}

// TestSaveText: a window's text is saved to the file named, in the home
// folder by default.
func TestSaveText(t *testing.T) {
	home := t.TempDir()
	homeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { homeDir = os.UserHomeDir })
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.App.RunCommand("ws.savetext")
	f.wait("asked where", f.has("Save the window's text"))
	f.driver.Press("enter")
	f.wait("told", f.has("Saved to"))
	files, _ := filepath.Glob(filepath.Join(home, "*.txt"))
	if len(files) != 1 {
		t.Fatalf("files saved: %v", files)
	}
	saved, _ := os.ReadFile(files[0])
	if !strings.Contains(string(saved), "session t1") {
		t.Fatalf("saved %q", saved)
	}
}

// TestClips: copies are kept, the latest first, the same one once; the one
// picked is pasted into the focused window and is the clipboard's again.
func TestClips(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.App.Do(func() {
		f.screen.copied("first copy")
		f.screen.copied("second copy")
		f.screen.copied("first copy")
	})
	f.driver.Settle()
	f.driver.App.RunCommand("ws.clips")
	f.wait("the list", f.has("Paste a copy"))
	f.driver.Type("second")
	f.driver.Press("enter")
	f.wait("pasted", func() bool { return strings.Contains(f.terminald.Written("t1"), "second copy") })
	var clips []string
	f.driver.App.Do(func() { clips = slices.Clone(f.screen.clips) })
	f.driver.Settle()
	if !slices.Equal(clips, []string{"second copy", "first copy"}) {
		t.Fatalf("copies %q", clips)
	}
	if got := clipTitle("\n  a long line " + strings.Repeat("x", 80)); len([]rune(got)) != 60 {
		t.Fatalf("title %q", got)
	}
}

// TestDesktopLook: with the colours like the desktop, the screen takes the
// desktop's look (look.json: the pack's dark or light and its accent), and
// follows it as it changes (R1041).
func TestDesktopLook(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	setLook := func(pack string) {
		os.MkdirAll(filepath.Dir(look.Path()), 0o700)
		os.WriteFile(look.Path(), []byte(`{"theme":"`+pack+`"}`), 0o600)
	}
	var dark, light string
	for _, pack := range look.Packs() {
		accent := pack.Accent != 0
		if accent && pack.Dark && dark == "" {
			dark = pack.Name
		} else if accent && !pack.Dark && light == "" {
			light = pack.Name
		}
	}
	setLook(dark)
	config := t.TempDir()
	if err := colours.Write(filepath.Join(config, wsapi.ThemeFile), colours.Choices{Base: "desktop", Lines: "rounded"}); err != nil {
		t.Fatal(err)
	}
	if chosen, _ := colours.Read(filepath.Join(config, wsapi.ThemeFile)); chosen.Base != "desktop" {
		t.Fatalf("read back %+v", chosen)
	}
	f := startWithConfig(t, config)
	f.wait("a first window", f.has("session t1"))
	want := func() *ui.Theme { l, _ := look.Read(); return desktoplook.Theme(l) }
	f.wait("the desktop's dark look", func() bool {
		theme := f.driver.App.Theme()
		return theme.BorderFocused == want().BorderFocused && theme.Text.Background == ui.DarkTheme().Text.Background
	})
	setLook(light)
	f.wait("the desktop's light look", func() bool {
		theme := f.driver.App.Theme()
		return theme.BorderFocused == want().BorderFocused && theme.Text.Background == ui.LightTheme().Text.Background
	})
}

// TestStacked: in the stacked layout the focused window takes the room and
// the others show their title line only; their programs keep their size.
func TestStacked(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f2")
	f.wait("a second window", func() bool { return len(f.workspace().Windows) == 2 })
	f.driver.Press("f2")
	f.wait("a third window", func() bool { return len(f.workspace().Windows) == 3 })
	before := f.terminald.Size("t1")
	f.driver.App.Do(func() { f.screen.setLayout(wsapi.Stacked) })
	f.wait("stacked", func() bool { return f.workspace().Layout == wsapi.Stacked })
	f.wait("the focused one tall, the others a line", func() bool {
		return f.terminald.Size("t3").Rows > 20 && f.has("session t3")() && !f.has("session t1")()
	})
	if f.terminald.Size("t1") != before {
		t.Fatalf("the shrunk window's program resized: %+v, was %+v", f.terminald.Size("t1"), before)
	}
}

// TestPickIn: links, paths, file:line and hashes found on a screen, the
// latest first, each once.
func TestPickIn(t *testing.T) {
	text := "see https://example.org/a?b=1. and /etc/hosts\n" +
		"main.go:12:3: undefined: x\ninternal/screen/pick.go:40 too\n" +
		"commit 4f67af7 and 2026 and ~/notes/todo.md\n/etc/hosts again\n"
	got := pickIn(text)
	want := []string{"/etc/hosts", "~/notes/todo.md", "4f67af7", "internal/screen/pick.go:40", "main.go:12:3", "https://example.org/a?b=1"}
	if !slices.Equal(got, want) {
		t.Fatalf("picked %q\nwant %q", got, want)
	}
	for text, kind := range map[string]string{"https://x.org": "link", "4f67af7": "hash", "a.go:3": "file and line", "/etc": "path"} {
		if pickKind(text) != kind {
			t.Errorf("pickKind(%q) = %q", text, pickKind(text))
		}
	}
}

// TestRecord: what a window shows while recorded goes to a recording, which
// plays back; the top bar says it records.
func TestRecord(t *testing.T) {
	home := t.TempDir()
	homeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { homeDir = os.UserHomeDir })
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.App.RunCommand("ws.record")
	f.wait("asked where", f.has("Record the window"))
	f.driver.Press("enter")
	f.wait("told", f.has("● Recording 1 window"))
	f.driver.Type("recorded-text")
	f.wait("shown", f.has("recorded-text"))
	f.driver.App.RunCommand("ws.record")
	f.wait("ended", f.has("Recorded to"))
	files, _ := filepath.Glob(filepath.Join(home, "*.cast"))
	if len(files) != 1 {
		t.Fatalf("recordings %v", files)
	}
	file, _ := os.Open(files[0])
	defer file.Close()
	var played strings.Builder
	if err := cast.Play(context.Background(), file, &played, cast.Options{Speed: 1000}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(played.String(), "recorded-text") {
		t.Fatalf("played %q", played.String())
	}
}

// TestPlumb: a file:line on the screen opens in the editor at its line, in
// a new window; a rule of the user's comes first.
func TestPlumb(t *testing.T) {
	home := t.TempDir()
	homeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { homeDir = os.UserHomeDir })
	os.WriteFile(filepath.Join(home, "main.go"), nil, 0o600)
	os.WriteFile(filepath.Join(home, "shot.png"), nil, 0o600)
	config := t.TempDir()
	os.WriteFile(filepath.Join(config, "plumbing"), []byte("\\.png$ viewer $file\n"), 0o600)
	f := startWithConfig(t, config)
	f.wait("a first window", f.has("session t1"))
	f.driver.Type("main.go:3")
	f.wait("on the screen", f.has("main.go:3"))
	f.driver.App.RunCommand("ws.plumb")
	f.wait("the list", f.has("Open from the screen"))
	f.driver.Press("enter")
	f.wait("opened in the editor", func() bool {
		windows := f.workspace().Windows
		if len(windows) != 2 {
			return false
		}
		command := windows[1].Command
		return len(command) == 3 && command[1] == "+3" && command[2] == filepath.Join(home, "main.go")
	})
	f.driver.App.Do(func() { f.screen.plumb("shot.png", home) })
	f.wait("the user's rule", func() bool {
		windows := f.workspace().Windows
		return len(windows) == 3 && slices.Equal(windows[2].Command, []string{"viewer", filepath.Join(home, "shot.png")})
	})
}

// TestRightClick: a right click on a word in a window opens it, as Open
// from the screen does (G2).
func TestRightClick(t *testing.T) {
	home := t.TempDir()
	homeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { homeDir = os.UserHomeDir })
	os.WriteFile(filepath.Join(home, "main.go"), nil, 0o600)
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Type("see (main.go:7), then")
	f.wait("on the screen", f.has("main.go:7"))
	x, y := -1, -1
	for row, line := range f.driver.Lines() {
		if i := strings.Index(line, "main.go:7"); i >= 0 && row > 0 {
			x, y = len([]rune(line[:i]))+3, row
		}
	}
	f.driver.Feed(input.Mouse{Column: x, Row: y, Button: input.MouseRight, Action: input.MousePress},
		input.Mouse{Column: x, Row: y, Button: input.MouseRight, Action: input.MouseRelease})
	f.wait("opened in the editor", func() bool {
		windows := f.workspace().Windows
		return len(windows) == 2 && slices.Contains(windows[1].Command, "+7") &&
			slices.Contains(windows[1].Command, filepath.Join(home, "main.go"))
	})
	for _, c := range []struct {
		line   string
		column int
		want   string
	}{{"see (main.go:7), then", 6, "main.go:7"}, {"a  b", 2, ""}, {"'https://x.org/a.'", 5, "https://x.org/a"}, {"中文 x", 2, "中文"}, {"ab", 9, ""}} {
		if got := wordAt(c.line, c.column); got != c.want {
			t.Errorf("wordAt(%q, %d) = %q, want %q", c.line, c.column, got, c.want)
		}
	}
}

// TestTagLine: a window's tag line is on its border; a click on a command
// word runs it on that window, another word is typed in it as a command
// line; the tag line is edited, and turned off in the settings (G3).
func TestTagLine(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.wait("the tag line", f.has("[Zoom] [Float] [Close]"))
	click := func(word string) {
		for row, line := range f.driver.Lines() {
			if i := strings.Index(line, "["+word+"]"); i >= 0 && row > 0 {
				f.driver.Click(len([]rune(line[:i]))+1, row)
				return
			}
		}
		t.Fatalf("no [%s] on the screen", word)
	}
	click("Zoom")
	f.wait("zoomed", func() bool { return f.workspace().Zoomed })
	window := f.workspace().Windows[0]
	f.desk.SetTag(context.Background(), wsapi.Tagging{Window: window.ID, Tag: "make Close"})
	f.wait("its own tag line", f.has("[make] [Close]"))
	click("make")
	f.wait("typed as a command line", func() bool { return strings.Contains(f.terminald.Written("t1"), "make\r") })
	f.terminald.SetBusy("t1", true)
	click("make")
	f.wait("not typed while a program runs", f.has("make is not typed"))
	f.driver.App.Do(func() { f.screen.setSettings(func(s *wsapi.Settings) { s.HideTags = true }) })
	f.wait("tag lines off", func() bool { return !f.has("[Close]")() })
}

// TestSpark: percents as bars, unknown ones blank; the Load tile from the
// readings.
func TestSpark(t *testing.T) {
	if got := spark([]int{0, 50, 100, -1, 12}); got != "▁▄█ ▁" {
		t.Fatalf("spark %q", got)
	}
	s := &Screen{samples: []sample{{-1, 40}, {10, 41}, {90, 42}}}
	lines := s.loadLines()
	if len(lines) != 2 || lines[0] != "cpu  90%  ▁█" || !strings.HasPrefix(lines[1], "mem  42% ") {
		t.Fatalf("lines %q", lines)
	}
	if (&Screen{samples: []sample{{-1, -1}}}).loadLines() != nil {
		t.Fatal("a tile with nothing known")
	}
}

// TestRail: the side rail lists the workspaces and their windows, a click
// on one focuses it; turned off, the desk takes the room again.
func TestRail(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f2")
	f.wait("a second window", func() bool { return len(f.workspace().Windows) == 2 })
	first := f.workspace().Windows[0].ID
	f.driver.App.RunCommand("ws.rail")
	f.wait("the rail", f.has("Workspaces"))
	f.wait("kept in the settings", func() bool { state, _ := f.desk.Get(context.Background()); return state.Settings.ShowRail })
	lines := f.driver.Lines()
	row := -1
	for y, line := range lines {
		if strings.HasPrefix(line, "    sh") {
			row = y
			break
		}
	}
	if row < 0 || !strings.HasPrefix(lines[row-1], "▸ 1") {
		t.Fatalf("the rail:\n%s", strings.Join(lines, "\n"))
	}
	f.driver.Click(2, row)
	f.wait("the first window focused", func() bool { return f.workspace().Focus == first })
	f.driver.App.RunCommand("ws.rail")
	f.wait("the rail gone", func() bool { return !f.has("Workspaces")() })
}

// TestGitBranch: the branch of the repository a folder is in, or its
// commit.
func TestGitBranch(t *testing.T) {
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".git"), 0o700)
	os.MkdirAll(filepath.Join(repo, "a", "b"), 0o700)
	os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/dev\n"), 0o600)
	if got := gitBranch(filepath.Join(repo, "a", "b")); got != "dev" {
		t.Fatalf("branch %q", got)
	}
	os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("4f67af7c0ffee\n"), 0o600)
	if got := gitBranch(repo); got != "at 4f67af7" {
		t.Fatalf("detached %q", got)
	}
	if got := gitBranch(t.TempDir()); got != "" {
		t.Fatalf("outside %q", got)
	}
}

// TestSweep: a rectangle drawn with the mouse where no window is opens a
// floating window there; one too small opens nothing.
func TestSweep(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f6") // float it: room around it
	f.wait("floating", func() bool { w := f.workspace().Windows; return len(w) == 1 && w[0].Floating })
	f.driver.Drag(ui.Point{X: 1, Y: 2}, ui.Point{X: 3, Y: 3}) // too small
	f.driver.Drag(ui.Point{X: 0, Y: 1}, ui.Point{X: 19, Y: 6})
	f.wait("a window where it was drawn", func() bool {
		windows := f.workspace().Windows
		return len(windows) == 2 && windows[1].Floating && windows[1].Rect == wsapi.Rect{X: 0, Y: 0, Width: 20, Height: 6}
	})
}

// TestSayGoes: a word said on the bar goes after a while, the windows
// shown there again.
func TestSayGoes(t *testing.T) {
	sayFor = 200 * time.Millisecond
	t.Cleanup(func() { sayFor = 6 * time.Second })
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.App.Do(func() { f.screen.say("Said for a moment") })
	f.wait("said", f.has("Said for a moment"))
	f.wait("gone", func() bool { return !f.has("Said for a moment")() })
}
