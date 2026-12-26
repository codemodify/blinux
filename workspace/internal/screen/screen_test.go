package screen

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/codemodify/blinux/workspace/internal/faketerm"
	"github.com/codemodify/blinux/workspace/internal/model"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/termapi"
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
}

func start(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, terminald: faketerm.New()}
	f.driver = uitest.NewDriver(t, uitest.Size(120, 32), uitest.Unchecked())
	f.desk = model.New(model.Options{Sessions: f.terminald,
		Changed: func(state wsapi.State) {
			f.driver.App.Do(func() {
				if f.screen != nil {
					f.screen.SetState(state)
				}
			})
		}})
	f.terminald.Changed = func(list []termapi.Session) {
		f.desk.SetSessions(list)
		f.driver.App.Do(func() {
			if f.screen != nil {
				f.screen.SetSessions(list)
			}
		})
	}
	f.screen = New(f.driver.App, Options{Workspaces: f.desk, Sessions: f.terminald, Leave: func() { f.left = true }})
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
		if shown.Windows[i] != workspace.Windows[i] {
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

// TestConsoleShiftKeys: the Linux console sends Shift+F1 to Shift+F8 as F13
// to F20; they run the same commands, and never reach the program.
func TestConsoleShiftKeys(t *testing.T) {
	f := start(t)
	f.wait("a first window", f.has("session t1"))
	f.driver.Press("f17") // Shift+F5: move and size
	f.wait("placing", func() bool { return f.screen.placing != "" })
	f.driver.Press("left", "left", "enter")
	f.wait("placed", func() bool { return f.screen.placing == "" })
	f.driver.Press("f14") // Shift+F2: a new workspace
	f.wait("a second workspace", f.has("[2]"))
	if written := f.terminald.Written("t1"); written != "" {
		t.Fatalf("keys reached the program: %q", written)
	}
}
