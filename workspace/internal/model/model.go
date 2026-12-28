// Package model is terminal-workspace-environmentd's desk: the workspaces,
// their windows and layouts, kept in step with terminald's sessions. It
// implements wsapi.Workspaces.
//
// A window is a terminald session. Opening a window opens a session;
// closing it closes the session; a session that ends by itself (exit
// typed) takes its window away. A session that came back ended, after a
// reboot or a logout (terminald keeps only their screens), is opened again
// in its folder with its program, in the same window, so the desk comes
// back as it was with fresh shells.
package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/codemodify/blinux/workspace/internal/projects"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/termapi"
)

// Options are a model's settings.
type Options struct {
	// Sessions is terminald's API.
	Sessions termapi.Sessions
	// Initial is the desk as it was saved; empty for a first start.
	Initial wsapi.State
	// Changed is told the desk after every change, under the model's
	// lock, so it sees the changes in order: to publish and save it.
	Changed func(wsapi.State)
	// Errorf logs a problem.
	Errorf func(format string, args ...any)
	// Projects are the projects and the saved layouts; nil: none.
	Projects *projects.Store
	// Address is the daemon's, given to each window's program
	// (wsapi.EnvAddress); "": none given.
	Address string
	// Chosen is told each action chosen, to publish as wsapi.ChosenState.
	Chosen func(wsapi.Chosen)
	// SaveSettings keeps the settings changed through SetSettings (not
	// those UseSettings is given: they come from where they are kept).
	SaveSettings func(wsapi.Settings) error
	// Runner is the program that runs a window's command
	// (terminal-workspace-environment, whose --run keeps a failed
	// program's window, and asks before running one again after a
	// restart); "": commands run bare.
	Runner string
}

// Model is the desk.
type Model struct {
	lock     sync.Mutex
	options  Options
	state    wsapi.State
	listed   bool                       // a list of terminald's sessions has come
	pending  map[string]bool            // sessions opened here, not in a list yet
	renewing map[string]bool            // windows whose session is being opened again
	sessions map[string]termapi.Session // terminald's last list, by ID
	notices  int64                      // the last notice's ID
	chosen   int64                      // actions chosen
	silences map[string]*time.Timer     // windows watched for silence whose program went quiet
}

// silent is wsapi.Silent; tests shorten it.
var silent = wsapi.Silent

// timeout bounds each call to terminald.
const timeout = 20 * time.Second

// New makes the desk from options.Initial, made whole: one workspace at
// least, a current one, known layouts, a focus on each, one scratch window
// at most.
func New(options Options) *Model {
	if options.Changed == nil {
		options.Changed = func(wsapi.State) {}
	}
	if options.Errorf == nil {
		options.Errorf = func(string, ...any) {}
	}
	if options.Chosen == nil {
		options.Chosen = func(wsapi.Chosen) {}
	}
	options.Initial.Active = ""    // the screens of before are gone
	options.Initial.Locked = false // those still locked lock it again
	thisRef := &Model{options: options, state: clone(options.Initial), pending: map[string]bool{},
		renewing: map[string]bool{}, silences: map[string]*time.Timer{}}
	thisRef.normalise()
	for _, notice := range thisRef.state.Notices { // the IDs go on rising after a restart
		thisRef.notices = max(thisRef.notices, notice.ID)
	}
	return thisRef
}

func (thisRef *Model) normalise() {
	state := &thisRef.state
	if len(state.Workspaces) == 0 {
		state.Workspaces = []wsapi.Workspace{{ID: newID("s"), Name: "1", Layout: wsapi.Main}}
	}
	scratch := false
	for i := range state.Workspaces {
		workspace := &state.Workspaces[i]
		if workspace.ID == "" {
			workspace.ID = newID("s")
		}
		if !slices.Contains(wsapi.Layouts, workspace.Layout) {
			workspace.Layout = wsapi.Main
		}
		for j := range workspace.Windows {
			window := &workspace.Windows[j]
			if window.Scratch {
				if scratch {
					window.Scratch = false
				}
				scratch = true
			}
		}
		fixFocus(workspace)
	}
	if _, ok := state.Workspace(state.Current); !ok {
		state.Current = state.Workspaces[0].ID
	}
}

// fixFocus gives the focus to a window that can have it, when the one
// holding it went or is minimised: the last window on the desk.
func fixFocus(workspace *wsapi.Workspace) {
	for _, window := range workspace.Windows {
		if window.ID == workspace.Focus && !window.Minimised {
			return
		}
	}
	workspace.Focus = ""
	for i := len(workspace.Windows) - 1; i >= 0; i-- {
		if !workspace.Windows[i].Minimised {
			workspace.Focus = workspace.Windows[i].ID
			return
		}
	}
	workspace.Zoomed = false
}

func newID(prefix string) string {
	var b [6]byte
	rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func clone(state wsapi.State) wsapi.State {
	state.Workspaces = slices.Clone(state.Workspaces)
	for i := range state.Workspaces {
		state.Workspaces[i].Windows = slices.Clone(state.Workspaces[i].Windows)
	}
	state.Notices = slices.Clone(state.Notices)
	state.Tiles = slices.Clone(state.Tiles)
	state.Settings.ProjectFolders = slices.Clone(state.Settings.ProjectFolders)
	return state
}

// changed tells options.Changed the desk. Called with the lock held.
func (thisRef *Model) changed() {
	if workspace, err := thisRef.workspace(""); err == nil { // looked at: its mark goes
		for i := range workspace.Windows {
			if workspace.Windows[i].ID == workspace.Focus && !workspace.Windows[i].Minimised {
				workspace.Windows[i].Mark = ""
			}
		}
	}
	thisRef.state.Tiles = slices.DeleteFunc(thisRef.state.Tiles, func(tile wsapi.Tile) bool { // their windows gone
		_, _, ok := thisRef.state.Window(tile.Window)
		return !ok
	})
	thisRef.options.Changed(clone(thisRef.state))
}

// workspace returns the workspace with this ID ("" the current one), with
// the lock held.
func (thisRef *Model) workspace(id string) (*wsapi.Workspace, error) {
	if id == "" {
		id = thisRef.state.Current
	}
	for i := range thisRef.state.Workspaces {
		if thisRef.state.Workspaces[i].ID == id {
			return &thisRef.state.Workspaces[i], nil
		}
	}
	return nil, wsapi.ErrNoWorkspace
}

// window returns the window with this ID, its workspace and its index,
// with the lock held.
func (thisRef *Model) window(id string) (*wsapi.Window, *wsapi.Workspace, int, error) {
	for i := range thisRef.state.Workspaces {
		workspace := &thisRef.state.Workspaces[i]
		for j := range workspace.Windows {
			if workspace.Windows[j].ID == id {
				return &workspace.Windows[j], workspace, j, nil
			}
		}
	}
	return nil, nil, -1, wsapi.ErrNoWindow
}

// Get returns the desk.
func (thisRef *Model) Get(context.Context) (wsapi.State, error) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	return clone(thisRef.state), nil
}

// AddWorkspace adds a workspace, last, and shows it.
func (thisRef *Model) AddWorkspace(_ context.Context, request wsapi.NewWorkspace) (wsapi.Workspace, error) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	name := request.Name
	if name == "" {
		name = strconv.Itoa(len(thisRef.state.Workspaces) + 1)
	}
	workspace := wsapi.Workspace{ID: newID("s"), Name: name, Layout: thisRef.newLayout()}
	thisRef.state.Workspaces = append(thisRef.state.Workspaces, workspace)
	thisRef.state.Current = workspace.ID
	thisRef.changed()
	return workspace, nil
}

// RenameWorkspace names a workspace.
func (thisRef *Model) RenameWorkspace(_ context.Context, rename wsapi.Rename) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	workspace, err := thisRef.workspace(rename.Workspace)
	if err != nil {
		return err
	}
	workspace.Name = rename.Name
	thisRef.changed()
	return nil
}

// CloseWorkspace closes a workspace and its windows' sessions; the last
// workspace stays, emptied.
func (thisRef *Model) CloseWorkspace(ctx context.Context, id string) error {
	thisRef.lock.Lock()
	workspace, err := thisRef.workspace(id)
	if err != nil {
		thisRef.lock.Unlock()
		return err
	}
	var sessions []string
	for _, window := range workspace.Windows {
		sessions = append(sessions, window.Session)
	}
	index := slices.IndexFunc(thisRef.state.Workspaces, func(w wsapi.Workspace) bool { return w.ID == workspace.ID })
	if len(thisRef.state.Workspaces) == 1 {
		workspace.Windows, workspace.Focus, workspace.Zoomed = nil, "", false
	} else {
		thisRef.state.Workspaces = slices.Delete(thisRef.state.Workspaces, index, index+1)
		if _, ok := thisRef.state.Workspace(thisRef.state.Current); !ok {
			thisRef.state.Current = thisRef.state.Workspaces[max(index-1, 0)].ID
		}
	}
	thisRef.changed()
	thisRef.lock.Unlock()
	for _, session := range sessions {
		thisRef.closeSession(ctx, session)
	}
	return nil
}

// Show shows a workspace.
func (thisRef *Model) Show(_ context.Context, id string) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	workspace, err := thisRef.workspace(id)
	if err != nil {
		return err
	}
	thisRef.state.Current = workspace.ID
	thisRef.changed()
	return nil
}

// Open opens a window on a new session, focused.
func (thisRef *Model) Open(ctx context.Context, request wsapi.Open) (wsapi.Window, error) {
	thisRef.lock.Lock()
	if _, err := thisRef.workspace(request.Workspace); err != nil {
		thisRef.lock.Unlock()
		return wsapi.Window{}, err
	}
	thisRef.lock.Unlock()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := newID("w")
	session, err := thisRef.openSession(ctx, termapi.OpenRequest{Command: thisRef.wrap(request.Command, request.Keep, false),
		Folder: request.Folder, Name: request.Name, Columns: request.Columns, Rows: request.Rows, Env: thisRef.env(id)})
	if err != nil {
		return wsapi.Window{}, fmt.Errorf("terminald: %w", err)
	}
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.pending[session.ID] = true
	workspace, err := thisRef.workspace(request.Workspace)
	if err != nil { // closed meanwhile: the current one
		workspace, _ = thisRef.workspace("")
	}
	window := wsapi.Window{ID: id, Session: session.ID, Floating: request.Floating || request.Scratch,
		Rect: request.Rect, Scratch: request.Scratch, Command: request.Command, Keep: request.Keep}
	if window.Scratch {
		for i := range thisRef.state.Workspaces {
			for j := range thisRef.state.Workspaces[i].Windows {
				thisRef.state.Workspaces[i].Windows[j].Scratch = false
			}
		}
	}
	workspace.Windows = append(workspace.Windows, window)
	workspace.Focus = window.ID
	thisRef.state.Current = workspace.ID
	thisRef.changed()
	return window, nil
}

// wrap is the command a window's session runs: its program under the
// runner (Options.Runner), which waits for Enter first after a restart.
// A shell (no command) runs bare: its exit closes the window.
func (thisRef *Model) wrap(command []string, keep, wait bool) []string {
	if len(command) == 0 || thisRef.options.Runner == "" {
		return command
	}
	wrapped := []string{thisRef.options.Runner, "--run"}
	if keep {
		wrapped = append(wrapped, "--keep")
	}
	if wait {
		wrapped = append(wrapped, "--wait")
	}
	return append(append(wrapped, "--"), command...)
}

// env is what a window's program is told of the workspace: the daemon's
// address and its window.
func (thisRef *Model) env(window string) []string {
	if thisRef.options.Address == "" {
		return nil
	}
	return []string{wsapi.EnvAddress + "=" + thisRef.options.Address, wsapi.EnvWindow + "=" + window}
}

// openSession opens a session at terminald, trying again until ctx ends
// while terminald does not answer: as the daemon starts, a screen asks for
// a first window before terminald is connected.
func (thisRef *Model) openSession(ctx context.Context, request termapi.OpenRequest) (termapi.Session, error) {
	for {
		session, err := thisRef.options.Sessions.Open(ctx, request)
		if err == nil {
			return session, nil
		}
		thisRef.options.Errorf("opening a session: %v (trying again)", err)
		select {
		case <-ctx.Done():
			return termapi.Session{}, err
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Close closes a window and its session.
func (thisRef *Model) Close(ctx context.Context, id string) error {
	thisRef.lock.Lock()
	window, _, _, err := thisRef.window(id)
	if err != nil {
		thisRef.lock.Unlock()
		return err
	}
	session := window.Session
	thisRef.remove(id)
	thisRef.changed()
	thisRef.lock.Unlock()
	thisRef.closeSession(ctx, session)
	return nil
}

func (thisRef *Model) closeSession(ctx context.Context, session string) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := thisRef.options.Sessions.Close(ctx, session); err != nil {
		thisRef.options.Errorf("closing session %s: %v", session, err)
	}
}

// remove takes a window off its workspace, with the lock held.
func (thisRef *Model) remove(id string) {
	_, workspace, index, err := thisRef.window(id)
	if err != nil {
		return
	}
	workspace.Windows = slices.Delete(workspace.Windows, index, index+1)
	if workspace.Focus == id {
		workspace.Focus = ""
		if len(workspace.Windows) > 0 { // the one before it, as closing a tab does
			candidate := workspace.Windows[max(index-1, 0)]
			if !candidate.Minimised {
				workspace.Focus = candidate.ID
			}
		}
	}
	fixFocus(workspace)
}

// Focus gives a window the keyboard.
func (thisRef *Model) Focus(_ context.Context, id string) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	window, workspace, index, err := thisRef.window(id)
	if err != nil {
		return err
	}
	window.Minimised = false
	if window.Floating && index != len(workspace.Windows)-1 { // on top
		moved := *window
		workspace.Windows = append(slices.Delete(workspace.Windows, index, index+1), moved)
	}
	if workspace.Zoomed && workspace.Focus != id {
		workspace.Zoomed = workspace.Focus != "" // zoom follows the focus
	}
	workspace.Focus = id
	thisRef.state.Current = workspace.ID
	thisRef.changed()
	return nil
}

// Float makes a window float at a place, or tiles it again.
func (thisRef *Model) Float(_ context.Context, request wsapi.Float) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	window, _, _, err := thisRef.window(request.Window)
	if err != nil {
		return err
	}
	window.Floating = request.Floating
	if request.Floating && request.Rect.Width > 0 {
		window.Rect = request.Rect
	}
	if !request.Floating {
		window.Scratch = false // a tiled window is not the scratch window any more
	}
	thisRef.changed()
	return nil
}

// Place moves or sizes a floating window.
func (thisRef *Model) Place(_ context.Context, request wsapi.Place) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	window, _, _, err := thisRef.window(request.Window)
	if err != nil {
		return err
	}
	window.Rect = request.Rect
	thisRef.changed()
	return nil
}

// Watch watches a window for activity or for silence, or for neither.
func (thisRef *Model) Watch(_ context.Context, request wsapi.Watching) error {
	switch request.Watch {
	case "", wsapi.Activity, wsapi.Silence:
	default:
		return fmt.Errorf("no such watch %q: activity, silence or none", request.Watch)
	}
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	window, _, _, err := thisRef.window(request.Window)
	if err != nil {
		return err
	}
	window.Watch = request.Watch
	thisRef.hushed(window.ID, false)
	if session, ok := thisRef.sessions[window.Session]; ok && request.Watch == wsapi.Silence && !session.Writing {
		thisRef.hushed(window.ID, true)
	}
	thisRef.changed()
	return nil
}

// SetTag gives a window its tag line; one that is DefaultTag is kept as
// "", to follow the default.
func (thisRef *Model) SetTag(_ context.Context, request wsapi.Tagging) error {
	tag := strings.Join(strings.Fields(request.Tag), " ")
	if tag == wsapi.DefaultTag {
		tag = ""
	}
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	window, _, _, err := thisRef.window(request.Window)
	if err != nil {
		return err
	}
	window.Tag = tag
	thisRef.changed()
	return nil
}

// watch marks a window for what its session did since the list before,
// with the lock held: a bell, or what it is watched for. It tells whether the desk
// changed.
func (thisRef *Model) watch(id string, before, now termapi.Session) bool {
	window, workspace, _, err := thisRef.window(id)
	if err != nil {
		return false
	}
	if window.Watch == wsapi.Silence && before.Writing != now.Writing {
		thisRef.hushed(id, !now.Writing)
	}
	switch {
	case now.Bell.After(before.Bell):
		return thisRef.mark(window, workspace, wsapi.MarkBell)
	case window.Watch == wsapi.Activity && now.Writing && !before.Writing:
		return thisRef.mark(window, workspace, wsapi.MarkActivity)
	}
	return false
}

// hushed starts the wait for a window watched for silence whose program
// went quiet, or stops it; the lock is held.
func (thisRef *Model) hushed(id string, quiet bool) {
	if timer, ok := thisRef.silences[id]; ok {
		timer.Stop()
		delete(thisRef.silences, id)
	}
	if !quiet {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(silent, func() {
		thisRef.lock.Lock()
		defer thisRef.lock.Unlock()
		if thisRef.silences[id] != timer {
			return
		}
		delete(thisRef.silences, id)
		if window, workspace, _, err := thisRef.window(id); err == nil && window.Watch == wsapi.Silence &&
			thisRef.mark(window, workspace, wsapi.MarkSilence) {
			thisRef.changed()
		}
	})
	thisRef.silences[id] = timer
}

// mark marks a window not looked at; the lock is held. It tells whether
// the mark changed.
func (thisRef *Model) mark(window *wsapi.Window, workspace *wsapi.Workspace, mark wsapi.Mark) bool {
	if workspace.ID == thisRef.state.Current && workspace.Focus == window.ID && !window.Minimised {
		return false
	}
	if window.Mark == mark {
		return false
	}
	window.Mark = mark
	return true
}

// Minimise puts a window away, or brings it back.
func (thisRef *Model) Minimise(_ context.Context, request wsapi.Minimise) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	window, workspace, _, err := thisRef.window(request.Window)
	if err != nil {
		return err
	}
	window.Minimised = request.Minimised
	if !request.Minimised && workspace.Focus == "" {
		workspace.Focus = window.ID
	}
	fixFocus(workspace)
	thisRef.changed()
	return nil
}

// Move reorders a window, or sends it to another workspace.
func (thisRef *Model) Move(_ context.Context, request wsapi.Move) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	window, from, index, err := thisRef.window(request.Window)
	if err != nil {
		return err
	}
	to := from
	if request.Workspace != "" {
		if to, err = thisRef.workspace(request.Workspace); err != nil {
			return err
		}
	}
	moved := *window
	if to == from {
		windows := slices.Delete(from.Windows, index, index+1)
		at := request.Index
		if at < 0 || at > len(windows) {
			at = len(windows)
		}
		from.Windows = slices.Insert(windows, at, moved)
	} else {
		thisRef.remove(moved.ID)
		at := request.Index
		if at < 0 || at > len(to.Windows) {
			at = len(to.Windows)
		}
		to.Windows = slices.Insert(to.Windows, at, moved)
		if to.Focus == "" && !moved.Minimised {
			to.Focus = moved.ID
		}
	}
	thisRef.changed()
	return nil
}

// Arrange sets a workspace's layout and zoom.
func (thisRef *Model) Arrange(_ context.Context, request wsapi.Arrange) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	workspace, err := thisRef.workspace(request.Workspace)
	if err != nil {
		return err
	}
	if request.Layout != "" {
		if !slices.Contains(wsapi.Layouts, request.Layout) {
			return fmt.Errorf("no layout %q", request.Layout)
		}
		workspace.Layout = request.Layout
	}
	workspace.Zoomed = request.Zoomed && workspace.Focus != ""
	thisRef.changed()
	return nil
}

// SetSessions is terminald's list of sessions: a window whose session
// ended goes; one whose session came back ended (a reboot, a logout), or
// is missing from the first list after this daemon started, gets its
// program again, in a new session.
func (thisRef *Model) SetSessions(list []termapi.Session) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	sessions := map[string]termapi.Session{}
	for _, session := range list {
		sessions[session.ID] = session
		delete(thisRef.pending, session.ID)
	}
	first := !thisRef.listed
	thisRef.listed = true
	before := thisRef.sessions
	thisRef.sessions = sessions
	changed := false
	for _, workspace := range clone(thisRef.state).Workspaces {
		for _, window := range workspace.Windows {
			if thisRef.renewing[window.ID] || thisRef.pending[window.Session] {
				continue
			}
			session, ok := sessions[window.Session]
			switch {
			case ok && session.Running:
				if old, known := before[window.Session]; known {
					changed = thisRef.watch(window.ID, old, session) || changed
				}
			case ok || first:
				thisRef.renewing[window.ID] = true
				go thisRef.renew(window.ID, session, ok)
			default: // ended: exit typed
				thisRef.remove(window.ID)
				changed = true
			}
		}
	}
	if changed {
		thisRef.changed()
	}
}

// renew opens a window's session again, with the old one's program and
// folder (a shell in the home folder when it is not known), then forgets
// the old one.
func (thisRef *Model) renew(id string, old termapi.Session, known bool) {
	defer func() {
		thisRef.lock.Lock()
		delete(thisRef.renewing, id)
		thisRef.lock.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	request := termapi.OpenRequest{Name: old.Name, Folder: old.Folder, Columns: old.Columns, Rows: old.Rows, Env: thisRef.env(id)}
	thisRef.lock.Lock()
	window, _, _, err := thisRef.window(id)
	run := ""
	if err == nil && len(window.Command) == 0 {
		run = window.Run
	}
	thisRef.lock.Unlock()
	switch {
	case err == nil && len(window.Command) > 0: // not run again unasked
		request.Command = thisRef.wrap(window.Command, window.Keep, true)
	case len(old.Command) > 0:
		request.Command = old.Command
	}
	session, err := thisRef.openSession(ctx, request)
	if err != nil {
		thisRef.options.Errorf("opening window %s again: %v", id, err)
		return
	}
	thisRef.lock.Lock()
	thisRef.pending[session.ID] = true
	window, _, _, err = thisRef.window(id)
	if err != nil { // closed meanwhile
		thisRef.lock.Unlock()
		thisRef.closeSession(ctx, session.ID)
		return
	}
	window.Session = session.ID
	thisRef.changed()
	thisRef.lock.Unlock()
	if run != "" { // the layout's line typed again, not run: Enter runs it
		if err := thisRef.options.Sessions.Write(ctx, termapi.Input{Session: session.ID, Data: []byte(run)}); err != nil {
			thisRef.options.Errorf("typing in window %s: %v", id, err)
		}
	}
	if known {
		thisRef.closeSession(ctx, old.ID)
	}
}
