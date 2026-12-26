package model

import (
	"context"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/termapi"
)

// fake is terminald: sessions opened and closed, nothing run.
type fake struct {
	lock     sync.Mutex
	next     int
	sessions []termapi.Session
	closed   []string
}

func (thisRef *fake) List(context.Context) ([]termapi.Session, error) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	return append([]termapi.Session(nil), thisRef.sessions...), nil
}

func (thisRef *fake) Open(_ context.Context, request termapi.OpenRequest) (termapi.Session, error) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.next++
	session := termapi.Session{ID: fmt.Sprint("t", thisRef.next), Name: request.Name, Command: request.Command,
		Folder: request.Folder, Running: true}
	thisRef.sessions = append(thisRef.sessions, session)
	return session, nil
}

func (thisRef *fake) Close(_ context.Context, id string) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.closed = append(thisRef.closed, id)
	for i, session := range thisRef.sessions {
		if session.ID == id {
			thisRef.sessions = append(thisRef.sessions[:i], thisRef.sessions[i+1:]...)
			return nil
		}
	}
	return termapi.ErrNoSession
}

func (*fake) Attach(context.Context, string) (io.ReadCloser, error) { return nil, nil }
func (*fake) Write(context.Context, termapi.Input) error            { return nil }
func (*fake) Resize(context.Context, termapi.Size) error            { return nil }
func (*fake) Rename(context.Context, termapi.Rename) error          { return nil }
func (*fake) Move(context.Context, termapi.Move) error              { return nil }
func (*fake) Busy(context.Context, string) (termapi.Busy, error)    { return termapi.Busy{}, nil }

func newModel(t *testing.T, initial wsapi.State) (*Model, *fake, func() wsapi.State) {
	t.Helper()
	terminald := &fake{}
	var lock sync.Mutex
	var last wsapi.State
	model := New(Options{Sessions: terminald, Initial: initial, Changed: func(state wsapi.State) {
		lock.Lock()
		last = state
		lock.Unlock()
	}, Errorf: func(format string, args ...any) { t.Logf(format, args...) }})
	return model, terminald, func() wsapi.State { lock.Lock(); defer lock.Unlock(); return last }
}

var ctx = context.Background()

func TestFirstStart(t *testing.T) {
	model, _, _ := newModel(t, wsapi.State{})
	state, _ := model.Get(ctx)
	if len(state.Workspaces) != 1 || state.Current != state.Workspaces[0].ID || state.Workspaces[0].Layout != wsapi.Main {
		t.Fatalf("first desk: %+v", state)
	}
}

func TestOpenFocusClose(t *testing.T) {
	model, terminald, last := newModel(t, wsapi.State{})
	a, err := model.Open(ctx, wsapi.Open{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := model.Open(ctx, wsapi.Open{Floating: true, Rect: wsapi.Rect{X: 1, Y: 1, Width: 20, Height: 8}})
	c, _ := model.Open(ctx, wsapi.Open{})
	state := last()
	workspace := state.Workspaces[0]
	if len(workspace.Windows) != 3 || workspace.Focus != c.ID {
		t.Fatalf("after opening: %+v", workspace)
	}
	// focusing the floating window puts it on top
	model.Focus(ctx, b.ID)
	workspace = last().Workspaces[0]
	if workspace.Windows[2].ID != b.ID || workspace.Focus != b.ID {
		t.Fatalf("floating on top: %+v", workspace)
	}
	// closing the focused window gives the focus to the one before it
	model.Close(ctx, b.ID)
	workspace = last().Workspaces[0]
	if len(workspace.Windows) != 2 || workspace.Focus != c.ID {
		t.Fatalf("after closing: %+v", workspace)
	}
	if len(terminald.closed) != 1 || terminald.closed[0] != b.Session {
		t.Fatalf("terminald closed %v, want %s", terminald.closed, b.Session)
	}
	_ = a
}

func TestSessionEndedTakesWindow(t *testing.T) {
	model, terminald, last := newModel(t, wsapi.State{})
	a, _ := model.Open(ctx, wsapi.Open{})
	b, _ := model.Open(ctx, wsapi.Open{})
	list, _ := terminald.List(ctx)
	model.SetSessions(list) // the first list: both there
	terminald.Close(ctx, a.Session)
	list, _ = terminald.List(ctx)
	model.SetSessions(list)
	workspace := last().Workspaces[0]
	if len(workspace.Windows) != 1 || workspace.Windows[0].ID != b.ID {
		t.Fatalf("exit typed in a: %+v", workspace)
	}
}

func TestPendingNotRemoved(t *testing.T) {
	model, _, last := newModel(t, wsapi.State{})
	model.SetSessions(nil) // the first list, empty
	a, _ := model.Open(ctx, wsapi.Open{})
	model.SetSessions(nil) // a list from before the Open, late
	if workspace := last().Workspaces[0]; len(workspace.Windows) != 1 || workspace.Windows[0].ID != a.ID {
		t.Fatalf("a window opened was taken by a late list: %+v", workspace)
	}
}

// After a reboot terminald's sessions come back ended, or not at all: the
// windows stay, each with a new session running its program in its folder.
func TestRenewAfterReboot(t *testing.T) {
	saved := wsapi.State{Current: "s1", Workspaces: []wsapi.Workspace{{ID: "s1", Name: "1", Layout: wsapi.Columns,
		Focus: "w2", Windows: []wsapi.Window{{ID: "w1", Session: "old1"}, {ID: "w2", Session: "gone"}}}}}
	model, terminald, last := newModel(t, saved)
	model.SetSessions([]termapi.Session{{ID: "old1", Command: []string{"htop"}, Folder: "/tmp", Running: false}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		state := last()
		if len(state.Workspaces) == 1 && len(state.Workspaces[0].Windows) == 2 &&
			state.Workspaces[0].Windows[0].Session != "old1" && state.Workspaces[0].Windows[1].Session != "gone" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not renewed: %+v", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	list, _ := terminald.List(ctx)
	htop := 0
	for _, session := range list {
		if len(session.Command) > 0 && session.Command[0] == "htop" && session.Folder == "/tmp" {
			htop++
		}
	}
	if len(list) != 2 || htop != 1 {
		t.Fatalf("terminald's sessions: %+v", list)
	}
	workspace := last().Workspaces[0]
	if workspace.Focus != "w2" || workspace.Layout != wsapi.Columns {
		t.Fatalf("layout or focus lost: %+v", workspace)
	}
}

func TestWorkspaces(t *testing.T) {
	model, terminald, last := newModel(t, wsapi.State{})
	first := last
	a, _ := model.Open(ctx, wsapi.Open{})
	two, _ := model.AddWorkspace(ctx, wsapi.NewWorkspace{})
	if two.Name != "2" || first().Current != two.ID {
		t.Fatalf("second workspace: %+v %+v", two, first())
	}
	b, _ := model.Open(ctx, wsapi.Open{})
	// move a to the second workspace, first
	model.Move(ctx, wsapi.Move{Window: a.ID, Workspace: two.ID, Index: 0})
	state := last()
	if len(state.Workspaces[0].Windows) != 0 || state.Workspaces[1].Windows[0].ID != a.ID ||
		state.Workspaces[1].Windows[1].ID != b.ID {
		t.Fatalf("after the move: %+v", state)
	}
	model.CloseWorkspace(ctx, two.ID)
	state = last()
	if len(state.Workspaces) != 1 || state.Current != state.Workspaces[0].ID || len(terminald.closed) != 2 {
		t.Fatalf("after closing the workspace: %+v closed %v", state, terminald.closed)
	}
}

func TestMinimiseZoomArrange(t *testing.T) {
	model, _, last := newModel(t, wsapi.State{})
	a, _ := model.Open(ctx, wsapi.Open{})
	b, _ := model.Open(ctx, wsapi.Open{})
	model.Arrange(ctx, wsapi.Arrange{Layout: wsapi.Grid, Zoomed: true})
	if workspace := last().Workspaces[0]; workspace.Layout != wsapi.Grid || !workspace.Zoomed {
		t.Fatalf("arrange: %+v", workspace)
	}
	model.Minimise(ctx, wsapi.Minimise{Window: b.ID, Minimised: true})
	if workspace := last().Workspaces[0]; workspace.Focus != a.ID {
		t.Fatalf("minimising the focused window: %+v", workspace)
	}
	model.Minimise(ctx, wsapi.Minimise{Window: a.ID, Minimised: true})
	if workspace := last().Workspaces[0]; workspace.Focus != "" || workspace.Zoomed {
		t.Fatalf("everything minimised: %+v", workspace)
	}
	model.Focus(ctx, b.ID)
	if workspace := last().Workspaces[0]; workspace.Focus != b.ID || workspace.Windows[1].Minimised {
		t.Fatalf("focus brings it back: %+v", workspace)
	}
	if err := model.Arrange(ctx, wsapi.Arrange{Layout: "spiral"}); err == nil {
		t.Fatal("an unknown layout was taken")
	}
}

func TestOneScratch(t *testing.T) {
	model, _, last := newModel(t, wsapi.State{})
	model.Open(ctx, wsapi.Open{Scratch: true})
	model.Open(ctx, wsapi.Open{Scratch: true})
	count := 0
	for _, window := range last().Workspaces[0].Windows {
		if window.Scratch {
			count++
			if !window.Floating {
				t.Fatal("the scratch window does not float")
			}
		}
	}
	if count != 1 {
		t.Fatalf("%d scratch windows", count)
	}
}

// flaky is terminald not connected yet: its first opens fail.
type flaky struct {
	*fake
	failures int
}

func (thisRef *flaky) Open(ctx context.Context, request termapi.OpenRequest) (termapi.Session, error) {
	if thisRef.failures > 0 {
		thisRef.failures--
		return termapi.Session{}, fmt.Errorf("not connected")
	}
	return thisRef.fake.Open(ctx, request)
}

func TestOpenWaitsForTerminald(t *testing.T) {
	terminald := &flaky{fake: &fake{}, failures: 3}
	model := New(Options{Sessions: terminald})
	window, err := model.Open(ctx, wsapi.Open{})
	if err != nil || window.Session == "" {
		t.Fatalf("open while terminald was coming: %v %+v", err, window)
	}
}
