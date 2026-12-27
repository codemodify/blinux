package wsapi

import (
	"context"
	"time"

	"goframework.io/app-spec/protocol"
)

//go:generate go run goframework.io/app-plugin/stub Programs

// The environment of each window's program: where the workspace's daemon
// answers (its socket's address), and the program's window. A program run
// outside the workspace has neither, and works as it always does.
const (
	EnvAddress = "TERMINAL_WORKSPACE"
	EnvWindow  = "TERMINAL_WORKSPACE_WINDOW"
)

// ChosenState is the state telling the programs the last action chosen, a
// Chosen: each program watches for its own window's.
const ChosenState = "workspace.chosen"

// ProgramsStates declares the programs' states for the stubs.
var ProgramsStates = protocol.States{ChosenState: Chosen{}}

// Action is one thing a window's program offers in the workspace's
// command palette: "New mail", "Next song".
type Action struct {
	// ID is the program's own name for it, told back when it is chosen.
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Actions are a window's actions, in place of those it had.
type Actions struct {
	Window  string   `json:"window"`
	Actions []Action `json:"actions"`
}

// Chosen is the last action chosen: Count goes up by one at each, so a
// program tells a new choice from the one it saw.
type Chosen struct {
	Window string `json:"window,omitempty"`
	Action string `json:"action,omitempty"`
	Count  int64  `json:"count,omitempty"`
}

// Level is how a notice is shown.
type Level string

// The levels.
const (
	Info    Level = "info"
	Success Level = "success"
	Warning Level = "warning"
	Failure Level = "failure"
)

// Notice is a word from a window's program: shown at once, then kept in
// the list of notices.
type Notice struct {
	// ID is the daemon's, rising.
	ID     int64  `json:"id,omitempty"`
	Window string `json:"window"`
	Text   string `json:"text"`
	// Level is how it is shown; "": Info.
	Level Level     `json:"level,omitempty"`
	At    time.Time `json:"at,omitzero"`
}

// OpenBeside opens a window beside a program's own, on its workspace: a
// file in an editor, a log followed, a link's page in a text browser.
type OpenBeside struct {
	// Window is the asking program's.
	Window string `json:"window"`
	// Command is the program and its arguments; none: the user's shell.
	Command []string `json:"command,omitempty"`
	// Folder is where it starts; "": the home folder.
	Folder string `json:"folder,omitempty"`
	Name   string `json:"name,omitempty"`
}

// Programs is offered by the daemon to the programs in its windows, on
// the same socket as Workspaces; each call names the caller's window
// (EnvWindow). It is opt-in: a program that never calls it works as it
// does anywhere.
type Programs interface {
	// SetActions sets the actions a window's program offers, in place of
	// those it had; none takes them away. They go with the window. It
	// returns the count of the actions chosen so far (Chosen.Count): a
	// choice counted above it is one of these.
	SetActions(ctx context.Context, actions Actions) (int64, error)
	// Notify shows a notice.
	Notify(ctx context.Context, notice Notice) error
	// OpenBeside opens a window beside the program's own, focused.
	OpenBeside(ctx context.Context, request OpenBeside) (Window, error)
	// SetTile sets the window's tile on the home screen, in place of the
	// one it had; no title takes it away. It goes with the window.
	SetTile(ctx context.Context, tile Tile) error
	// SetStatus says what the window's program is doing, marked on the
	// taskbar; a program that starts waiting for the person (a question,
	// an approval) is also told as a notice. No state takes it away.
	SetStatus(ctx context.Context, status Status) error
}

// WindowState is what a window's program is doing.
type WindowState string

// The states.
const (
	Working WindowState = "working"
	Waiting WindowState = "waiting" // for the person: a question, an approval
	Done    WindowState = "done"
	Failed  WindowState = "failed"
)

// Status is a window's state, and a few words on it.
type Status struct {
	Window string      `json:"window"`
	State  WindowState `json:"state,omitempty"`
	Text   string      `json:"text,omitempty"`
}

// Tile is a program's tile on the workspace's home screen: what it has to
// say at a glance ("3 unread", "Playing: …"). Choosing it goes to its
// window.
type Tile struct {
	Window string `json:"window"`
	// Title is its heading, at most 40 characters.
	Title string `json:"title"`
	// Lines are what it says, at most 6 of 60 characters.
	Lines []string `json:"lines,omitempty"`
}
