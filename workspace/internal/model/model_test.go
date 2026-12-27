package model

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/codemodify/blinux/workspace/internal/projects"
	"github.com/codemodify/blinux/workspace/layoutfile"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/termapi"
)

// fake is terminald: sessions opened and closed, nothing run.
type fake struct {
	lock     sync.Mutex
	next     int
	sessions []termapi.Session
	closed   []string
	typed    map[string]string   // by session
	env      map[string][]string // by session
}

func (thisRef *fake) Write(_ context.Context, input termapi.Input) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if thisRef.typed == nil {
		thisRef.typed = map[string]string{}
	}
	thisRef.typed[input.Session] += string(input.Data)
	return nil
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
	if thisRef.env == nil {
		thisRef.env = map[string][]string{}
	}
	thisRef.env[session.ID] = request.Env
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

func newProjectModel(t *testing.T) (*Model, *fake, string) {
	t.Helper()
	model, terminald, _ := newModel(t, wsapi.State{})
	home := t.TempDir()
	model.options.Projects = projects.New(projects.Options{Home: home, State: filepath.Join(home, "state.json"),
		Layouts: filepath.Join(home, "layouts")})
	return model, terminald, home
}

func TestApply(t *testing.T) {
	model, terminald, home := newProjectModel(t)
	file, err := layoutfile.Parse([]byte("name p\nlayout grid\nzoom\nwindow edit\n folder src\n run vim\n" +
		"window logs\n command tail -f x\n float 1 2 30 10\nwindow\n minimised\nfocus logs\n"))
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := model.Apply(ctx, file, filepath.Join(home, "p"), filepath.Join(home, "p"))
	if err != nil {
		t.Fatal(err)
	}
	if workspace.Name != "p" || workspace.Layout != wsapi.Grid || !workspace.Zoomed || len(workspace.Windows) != 3 ||
		workspace.Folder != filepath.Join(home, "p") {
		t.Fatalf("%+v", workspace)
	}
	edit, logs, third := workspace.Windows[0], workspace.Windows[1], workspace.Windows[2]
	if workspace.Focus != logs.ID || !logs.Floating || logs.Rect != (wsapi.Rect{X: 1, Y: 2, Width: 30, Height: 10}) ||
		!third.Minimised || edit.Run != "vim" {
		t.Fatalf("%+v", workspace)
	}
	sessions, _ := terminald.List(ctx)
	if sessions[0].Folder != filepath.Join(home, "p", "src") || sessions[0].Name != "edit" ||
		!slices.Equal(sessions[1].Command, []string{"tail", "-f", "x"}) {
		t.Fatalf("%+v", sessions)
	}
	if terminald.typed[edit.Session] != "vim\r" || terminald.typed[logs.Session] != "" {
		t.Fatalf("typed %q", terminald.typed)
	}
	state, _ := model.Get(ctx)
	if state.Current != workspace.ID {
		t.Fatal("not shown")
	}

	// saved back: the same layout, folders against the project's
	model.SetSessions(sessions)
	path, err := model.SaveLayout(ctx, wsapi.SaveLayout{ToProject: true})
	if err != nil || path != filepath.Join(home, "p", wsapi.ProjectFile) {
		t.Fatalf("%s %v", path, err)
	}
	saved := projects.Read(filepath.Join(home, "p"))
	file.Windows[2].Name = "" // the fake names a session as asked
	if saved.Problem != nil || !reflect.DeepEqual(saved.Layout, file) {
		t.Fatalf("saved\n%+v\nwas\n%+v", saved.Layout, file)
	}
	if !model.options.Projects.Trusted(filepath.Join(home, "p"), saved) {
		t.Fatal("a file saved here asks again")
	}
	// as a layout of the user's: folders against the home folder, loaded again
	if _, err := model.SaveLayout(ctx, wsapi.SaveLayout{Name: "mine"}); err != nil {
		t.Fatal(err)
	}
	mine, _ := model.options.Projects.ReadLayout("mine")
	if mine.Windows[0].Folder != "p/src" || mine.Windows[1].Folder != "p" {
		t.Fatalf("%+v", mine.Windows)
	}
	loaded, err := model.LoadLayout(ctx, "mine")
	if err != nil || len(loaded.Windows) != 3 || loaded.Folder != "" || loaded.ID == workspace.ID {
		t.Fatalf("%+v %v", loaded, err)
	}
	if names, _ := model.Layouts(ctx); !slices.Equal(names, []string{"mine"}) {
		t.Fatalf("%q", names)
	}
}

func TestOpenProject(t *testing.T) {
	model, terminald, home := newProjectModel(t)
	folder := filepath.Join(home, "proj")
	os.MkdirAll(folder, 0o700)
	os.WriteFile(filepath.Join(folder, wsapi.ProjectFile), []byte("window a\n run make\nwindow b\n"), 0o600)

	// no yes: a shell in the folder, nothing run
	workspace, err := model.OpenProject(ctx, wsapi.OpenProject{Folder: folder})
	if err != nil || len(workspace.Windows) != 1 || workspace.Name != "proj" || workspace.Folder != folder {
		t.Fatalf("%+v %v", workspace, err)
	}
	if len(terminald.typed) != 0 {
		t.Fatalf("typed %q", terminald.typed)
	}
	// the project open already: shown again
	model.AddWorkspace(ctx, wsapi.NewWorkspace{})
	again, err := model.OpenProject(ctx, wsapi.OpenProject{Folder: folder, UseFile: true})
	state, _ := model.Get(ctx)
	if err != nil || again.ID != workspace.ID || state.Current != workspace.ID || len(state.Workspaces) != 3 {
		t.Fatalf("%+v %v", state, err)
	}
	model.CloseWorkspace(ctx, workspace.ID)

	// yes: its windows, and the yes kept
	workspace, err = model.OpenProject(ctx, wsapi.OpenProject{Folder: folder, UseFile: true})
	if err != nil || len(workspace.Windows) != 2 || terminald.typed[workspace.Windows[0].Session] != "make\r" {
		t.Fatalf("%+v %v %q", workspace, err, terminald.typed)
	}
	list, _ := model.Projects(ctx)
	if len(list) != 1 || !list[0].Trusted || list[0].Workspace != workspace.ID {
		t.Fatalf("%+v", list)
	}
	if _, err := model.OpenProject(ctx, wsapi.OpenProject{Folder: "rel"}); err == nil {
		t.Fatal("a relative folder opened")
	}
	if _, err := model.OpenProject(ctx, wsapi.OpenProject{Folder: filepath.Join(home, "none")}); err == nil {
		t.Fatal("a missing folder opened")
	}
}

// TestRunner: with a runner, a window's command runs under it (a shell
// does not); after a reboot it waits for Enter, and a layout's line is
// typed again without its Enter.
func TestRunner(t *testing.T) {
	saved := wsapi.State{Current: "s1", Workspaces: []wsapi.Workspace{{ID: "s1", Name: "1", Layout: wsapi.Main,
		Focus: "w1", Windows: []wsapi.Window{{ID: "w1", Session: "old1", Command: []string{"make", "test"}, Keep: true},
			{ID: "w2", Session: "old2", Run: "go test ./..."}}}}}
	terminald := &fake{}
	var lock sync.Mutex
	var last wsapi.State
	model := New(Options{Sessions: terminald, Initial: saved, Runner: "/usr/bin/twe", Changed: func(state wsapi.State) {
		lock.Lock()
		last = state
		lock.Unlock()
	}, Errorf: t.Logf})
	model.SetSessions(nil) // a reboot: nothing came back
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, _ := terminald.List(ctx)
		terminald.lock.Lock()
		typed := terminald.typed["t2"] + terminald.typed["t1"]
		terminald.lock.Unlock()
		if len(list) == 2 && typed != "" {
			break
		}
		if time.Now().After(deadline) {
			lock.Lock()
			t.Fatalf("not renewed: %+v %+v", list, last)
		}
		time.Sleep(10 * time.Millisecond)
	}
	list, _ := terminald.List(ctx)
	var commands []string
	for _, session := range list {
		commands = append(commands, fmt.Sprint(session.Command))
	}
	if !slices.Contains(commands, "[/usr/bin/twe --run --keep --wait -- make test]") || !slices.Contains(commands, "[]") {
		t.Fatalf("commands after the reboot: %q", commands)
	}
	terminald.lock.Lock()
	typed := terminald.typed
	terminald.lock.Unlock()
	if typed["t1"]+typed["t2"] != "go test ./..." {
		t.Fatalf("typed again: %q", typed)
	}

	window, err := model.Open(ctx, wsapi.Open{Command: []string{"htop"}})
	if err != nil {
		t.Fatal(err)
	}
	list, _ = terminald.List(ctx)
	for _, session := range list {
		if session.ID == window.Session && fmt.Sprint(session.Command) != "[/usr/bin/twe --run -- htop]" {
			t.Fatalf("an app opened: %q", session.Command)
		}
	}
	if fmt.Sprint(window.Command) != "[htop]" {
		t.Fatalf("the window's command: %q", window.Command)
	}
	shell, _ := model.Open(ctx, wsapi.Open{})
	list, _ = terminald.List(ctx)
	for _, session := range list {
		if session.ID == shell.Session && len(session.Command) != 0 {
			t.Fatalf("a shell under the runner: %q", session.Command)
		}
	}
}

// A window not looked at is marked for a bell, and for what it is watched
// for; looking at it takes the mark away.
func TestWatchAndMarks(t *testing.T) {
	silent = 50 * time.Millisecond
	defer func() { silent = wsapi.Silent }()
	model, terminald, last := newModel(t, wsapi.State{})
	a, _ := model.Open(ctx, wsapi.Open{})
	b, _ := model.Open(ctx, wsapi.Open{}) // focused: looked at
	list, _ := terminald.List(ctx)
	model.SetSessions(list)
	markOf := func(id string) wsapi.Mark {
		window, _, _ := last().Window(id)
		return window.Mark
	}
	set := func(id string, change func(*termapi.Session)) {
		for i := range list {
			if list[i].ID == id {
				change(&list[i])
			}
		}
		model.SetSessions(slices.Clone(list))
	}
	// not watched: output marks nothing
	set(a.Session, func(s *termapi.Session) { s.Writing = true })
	set(a.Session, func(s *termapi.Session) { s.Writing = false })
	if mark := markOf(a.ID); mark != "" {
		t.Fatalf("unwatched output marked %q", mark)
	}
	// watched for activity: a burst marks it
	if err := model.Watch(ctx, wsapi.Watching{Window: a.ID, Watch: wsapi.Activity}); err != nil {
		t.Fatal(err)
	}
	set(a.Session, func(s *termapi.Session) { s.Writing = true })
	if mark := markOf(a.ID); mark != wsapi.MarkActivity {
		t.Fatalf("activity: mark %q", mark)
	}
	model.Focus(ctx, a.ID) // looked at
	if mark := markOf(a.ID); mark != "" {
		t.Fatalf("looked at, still marked %q", mark)
	}
	// the window looked at is not marked, the other is, for a bell
	set(a.Session, func(s *termapi.Session) { s.Bell = time.Now() })
	set(b.Session, func(s *termapi.Session) { s.Bell = time.Now() })
	if markOf(a.ID) != "" || markOf(b.ID) != wsapi.MarkBell {
		t.Fatalf("bells: a %q, b %q", markOf(a.ID), markOf(b.ID))
	}
	// watched for silence: marked Silent after its program went quiet
	model.Focus(ctx, b.ID)
	model.Watch(ctx, wsapi.Watching{Window: a.ID, Watch: wsapi.Silence})
	set(a.Session, func(s *termapi.Session) { s.Writing = false })
	deadline := time.Now().Add(5 * time.Second)
	for markOf(a.ID) != wsapi.MarkSilence {
		if time.Now().After(deadline) {
			t.Fatalf("silence never marked: %q", markOf(a.ID))
		}
		time.Sleep(5 * time.Millisecond)
	}
	// writing again before the wait ends marks nothing
	model.Focus(ctx, a.ID)
	model.Focus(ctx, b.ID)
	set(a.Session, func(s *termapi.Session) { s.Writing = true })
	set(a.Session, func(s *termapi.Session) { s.Writing = false })
	set(a.Session, func(s *termapi.Session) { s.Writing = true })
	time.Sleep(4 * silent)
	if mark := markOf(a.ID); mark != "" {
		t.Fatalf("writing again, marked %q", mark)
	}
	if err := model.Watch(ctx, wsapi.Watching{Window: a.ID, Watch: "loud"}); err == nil {
		t.Fatal("an unknown watch taken")
	}
}
