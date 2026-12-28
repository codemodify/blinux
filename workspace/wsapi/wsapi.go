// Package wsapi is the contract between terminal-workspace-environmentd,
// which owns the Terminal Workspace's workspaces, their windows and their
// layouts, and terminal-workspace-environment, the screen that draws them.
//
// Every window is a terminald session: terminald runs the program and keeps
// its screen, this daemon only says where the window goes. The screen
// attaches to the session at terminald itself, as the Terminal's renderers
// do, and asks this daemon to open, close, move and arrange windows. Every
// screen sees the same State (the WorkspacesState state), so a second
// screen (another console, an SSH login) shows the same desk.
//
// The stub is generated:
//
//	go generate ./wsapi
package wsapi

import (
	"context"
	"errors"
	"time"

	"goframework.io/app-spec/protocol"
)

//go:generate go run goframework.io/app-plugin/stub Workspaces

// Version is the API's version.
const Version = "1.11.0"

// Name is the application's name, which its folders are named after
// (vfs-source-disk's UserPlaces).
const Name = "terminal-workspace-environment"

// Daemon is the daemon's program.
const Daemon = "terminal-workspace-environmentd"

// SocketName is the daemon's Unix socket in the user's runtime folder.
const SocketName = "workspace.sock"

// WorkspacesState is the state holding the desk, a State.
const WorkspacesState = "workspace.state"

// WorkspacesStates declares the states for the stubs.
var WorkspacesStates = protocol.States{WorkspacesState: State{}}

// ProjectFile is a project's own layout, in its folder: the windows it
// opens with. Its commands run only once the user has said yes to them, and
// again after each change to the file.
const ProjectFile = ".terminal-workspace"

// LayoutExtension ends the name of each layout the user saved.
const LayoutExtension = ".layout"

// ErrNoWindow and ErrNoWorkspace are calls naming what the daemon does not
// have; ErrNoLayout a layout that is not saved.
var (
	ErrNoWindow    = errors.New("no such window")
	ErrNoWorkspace = errors.New("no such workspace")
	ErrNoLayout    = errors.New("no such layout")
)

// Layout is how a workspace tiles its windows that do not float.
type Layout string

// The layouts.
const (
	// Main gives the first window the left half, the others share the
	// right half, one under another.
	Main Layout = "main"
	// Columns puts the windows side by side.
	Columns Layout = "columns"
	// Rows puts them one under another.
	Rows Layout = "rows"
	// Grid puts them in as square a grid as fits.
	Grid Layout = "grid"
	// Stacked puts them one under another, the focused one taking the
	// room and each other one shrunk to its title line.
	Stacked Layout = "stacked"
)

// Layouts are the layouts in the order F5 goes through them.
var Layouts = []Layout{Main, Columns, Rows, Grid, Stacked}

// Next is the layout after this one.
func (thisRef Layout) Next() Layout {
	for i, layout := range Layouts {
		if layout == thisRef {
			return Layouts[(i+1)%len(Layouts)]
		}
	}
	return Main
}

// Rect is a place on the desk, in cells; X and Y from its top left corner.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Window is a window: a terminald session, where it goes.
type Window struct {
	ID string `json:"id"`
	// Session is the terminald session it shows.
	Session string `json:"session"`
	// Floating is a window over the tiles, at Rect; a window that does
	// not float is tiled by its workspace's layout, in Windows' order.
	Floating bool `json:"floating,omitempty"`
	// Rect is where a floating window is.
	Rect Rect `json:"rect"`
	// Minimised is a window put away: on the taskbar, not on the desk.
	Minimised bool `json:"minimised,omitempty"`
	// Scratch is the scratch window, which F10 shows and hides; one at most.
	Scratch bool `json:"scratch,omitempty"`
	// Command is the program it was opened with; none: the user's shell.
	Command []string `json:"command,omitempty"`
	// Run is the line a layout typed in its shell when it opened.
	Run string `json:"run,omitempty"`
	// State is what its program says it is doing (Programs.SetStatus),
	// and StateText a few words on it.
	State     WindowState `json:"state,omitempty"`
	StateText string      `json:"stateText,omitempty"`
	// Keep keeps the window when its program ends well (a layout's
	// command): it shows how it ended, and Enter runs it again. Any
	// window's program that fails is kept so.
	Keep bool `json:"keep,omitempty"`
	// Actions are what its program offers in the command palette
	// (Programs.SetActions).
	Actions []Action `json:"actions,omitempty"`
	// Watch is what the window is watched for (Workspaces.Watch).
	Watch Watch `json:"watch,omitempty"`
	// Mark is what happened in it while it was not looked at: what it is
	// watched for, or a bell. Looking at it (its workspace shown, it
	// focused) takes the mark away.
	Mark Mark `json:"mark,omitempty"`
	// Tag is its tag line, words on its top border that a click runs (as
	// acme's): a command of the workspace's for the window (Zoom, Close,
	// Find…), else the word typed in the window as a command line. "":
	// DefaultTag.
	Tag string `json:"tag,omitempty"`
}

// DefaultTag is a window's tag line until it is given its own.
const DefaultTag = "Zoom Float Close"

// Tagging gives a window its tag line; "": DefaultTag again.
type Tagging struct {
	Window string `json:"window"`
	Tag    string `json:"tag,omitempty"`
}

// Watch is what a window is watched for, besides the bell, which always
// marks a window not looked at.
type Watch string

const (
	// Activity marks the window when its program starts writing.
	Activity Watch = "activity"
	// Silence marks it when its program stopped writing Silent ago.
	Silence Watch = "silence"
)

// Silent is how long a window watched for silence waits after its
// program's last output.
const Silent = 30 * time.Second

// Mark is what happened in a window while it was not looked at.
type Mark string

const (
	MarkActivity Mark = "activity"
	MarkSilence  Mark = "silence"
	MarkBell     Mark = "bell"
)

// Watching watches a window for Watch; "" for nothing but the bell.
type Watching struct {
	Window string `json:"window"`
	Watch  Watch  `json:"watch,omitempty"`
}

// Workspace is a desk of its own.
type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Layout tiles the windows that do not float.
	Layout Layout `json:"layout"`
	// Windows are in tiling order; floating ones are drawn in this order
	// too, the last on top.
	Windows []Window `json:"windows"`
	// Focus is the window with the keyboard; "" for none.
	Focus string `json:"focus,omitempty"`
	// Zoomed shows the focused window alone, over the whole desk.
	Zoomed bool `json:"zoomed,omitempty"`
	// Folder is the project the workspace was opened for; "" for none.
	Folder string `json:"folder,omitempty"`
}

// State is the desk: every workspace, and the one shown.
type State struct {
	Workspaces []Workspace `json:"workspaces"`
	// Current is the workspace shown.
	Current string `json:"current"`
	// Notices are the last notices the programs sent, the newest last.
	Notices []Notice `json:"notices,omitempty"`
	// Tiles are the programs' tiles on the home screen, in the order they
	// came.
	Tiles []Tile `json:"tiles,omitempty"`
	// Settings are the workspace's own (Workspace ▸ Settings), kept in
	// SettingsFile in its configuration folder.
	Settings Settings `json:"settings"`
	// Active is the screen used last (Activate): it alone sizes the
	// windows' sessions, which the others show at its sizes, as tmux's
	// latest client does. "": none yet.
	Active string `json:"active,omitempty"`
	// Locked is the desk locked (Lock): every screen shows the lock page
	// in place of the windows until the person's password is typed on
	// one. It is not kept: a daemon started again, as at a new login, is
	// not locked, and a screen still locked locks it again.
	Locked bool `json:"locked,omitempty"`
}

// SettingsFile is the workspace's settings' file in its configuration
// folder (~/.config/terminal-workspace-environment): JSON, Settings; the
// daemon follows its changes, made by hand too. ThemeFile is its colours,
// a terminal-ui theme as text, which each screen follows.
const (
	SettingsFile = "settings.json"
	ThemeFile    = "theme"
)

// Settings are the workspace's own, each one's zero the default.
type Settings struct {
	// Layout is a new workspace's; "": main.
	Layout Layout `json:"layout,omitempty"`
	// ProjectFolders are where projects are looked for; none: the home
	// folder (or the daemon's configuration's projectFolders).
	ProjectFolders []string `json:"projectFolders,omitempty"`
	// HideMachine leaves the battery, network, sound and update off the
	// top bar; HideClock the clock; HideKeys the keys' line at the bottom.
	HideMachine bool `json:"hideMachine,omitempty"`
	// HideLoad leaves the CPUs' and the memory's use off the top bar.
	HideLoad bool `json:"hideLoad,omitempty"`
	// ConsoleTextSize is the text's size on the graphics card's console
	// (terminal-workspace-console), in pixels; 0: by the screen's height.
	ConsoleTextSize int  `json:"consoleTextSize,omitempty"`
	HideClock       bool `json:"hideClock,omitempty"`
	HideKeys        bool `json:"hideKeys,omitempty"`
	// ShowRail shows the side rail: the workspaces, their windows, the
	// git branch, the projects.
	ShowRail bool `json:"showRail,omitempty"`
	// HideTags leaves the windows' tag lines off their borders.
	HideTags bool `json:"hideTags,omitempty"`
}

// Workspace returns the workspace with this ID.
func (thisRef State) Workspace(id string) (Workspace, bool) {
	for _, workspace := range thisRef.Workspaces {
		if workspace.ID == id {
			return workspace, true
		}
	}
	return Workspace{}, false
}

// Window returns the window with this ID and the workspace it is on.
func (thisRef State) Window(id string) (Window, Workspace, bool) {
	for _, workspace := range thisRef.Workspaces {
		for _, window := range workspace.Windows {
			if window.ID == id {
				return window, workspace, true
			}
		}
	}
	return Window{}, Workspace{}, false
}

// NewWorkspace adds a workspace.
type NewWorkspace struct {
	// Name is its name; "": its number.
	Name string `json:"name,omitempty"`
}

// Rename names a workspace.
type Rename struct {
	Workspace string `json:"workspace"`
	Name      string `json:"name"`
}

// Open opens a window: a new terminald session.
type Open struct {
	// Workspace is where; "": the current one.
	Workspace string `json:"workspace,omitempty"`
	// Command is the program and its arguments; none: the user's shell.
	Command []string `json:"command,omitempty"`
	// Folder is where it starts; "": the home folder.
	Folder string `json:"folder,omitempty"`
	// Name names the window.
	Name string `json:"name,omitempty"`
	// Floating opens it over the tiles, at Rect.
	Floating bool `json:"floating,omitempty"`
	Rect     Rect `json:"rect"`
	// Scratch makes it the scratch window (floating).
	Scratch bool `json:"scratch,omitempty"`
	// Keep keeps the window when its program ends well (Window.Keep).
	Keep bool `json:"keep,omitempty"`
	// Columns and Rows are the session's first size; 0: 80 by 24.
	Columns int `json:"columns,omitempty"`
	Rows    int `json:"rows,omitempty"`
}

// Float makes a window float at Rect, or go back to the tiles.
type Float struct {
	Window   string `json:"window"`
	Floating bool   `json:"floating"`
	Rect     Rect   `json:"rect"`
}

// Place moves or sizes a floating window.
type Place struct {
	Window string `json:"window"`
	Rect   Rect   `json:"rect"`
}

// Minimise puts a window away on the taskbar, or brings it back.
type Minimise struct {
	Window    string `json:"window"`
	Minimised bool   `json:"minimised"`
}

// Move puts a window at Index in a workspace's order: its own workspace,
// or another one when Workspace names it. An Index out of range puts it
// last.
type Move struct {
	Window    string `json:"window"`
	Workspace string `json:"workspace,omitempty"`
	Index     int    `json:"index"`
}

// Arrange sets a workspace's layout and zoom.
type Arrange struct {
	// Workspace is which; "": the current one.
	Workspace string `json:"workspace,omitempty"`
	// Layout is its layout; "": unchanged.
	Layout Layout `json:"layout,omitempty"`
	Zoomed bool   `json:"zoomed"`
}

// Project is a folder to work in: one with a git repository or a
// ProjectFile, or one opened before.
type Project struct {
	// Name is the folder's name.
	Name   string `json:"name"`
	Folder string `json:"folder"`
	// HasFile tells that the folder has a ProjectFile; Trusted that the
	// user said yes to it as it is now, so it opens without asking.
	HasFile bool `json:"hasFile,omitempty"`
	Trusted bool `json:"trusted,omitempty"`
	// Runs are the commands the file starts, to show before saying yes.
	Runs []string `json:"runs,omitempty"`
	// Problem is what is wrong with the file; it is not used then.
	Problem string `json:"problem,omitempty"`
	// Workspace is the workspace open for it; "" for none.
	Workspace string `json:"workspace,omitempty"`
	// Opened is when it was last opened; zero for never.
	Opened time.Time `json:"opened,omitzero"`
}

// OpenProject opens a project in a workspace of its own, or shows the
// one open for it.
type OpenProject struct {
	Folder string `json:"folder"`
	// UseFile opens the windows of the project's ProjectFile, and is the
	// user's yes to it; false opens a shell in the folder.
	UseFile bool `json:"useFile,omitempty"`
}

// SaveLayout saves a workspace's windows as a layout.
type SaveLayout struct {
	// Workspace is which; "": the current one.
	Workspace string `json:"workspace,omitempty"`
	// Name is the layout's name; "": the workspace's.
	Name string `json:"name,omitempty"`
	// ToProject writes the project's ProjectFile in place of a layout of
	// the user's, for a workspace opened for a project.
	ToProject bool `json:"toProject,omitempty"`
}

// Workspaces is offered by the daemon to the screens.
type Workspaces interface {
	// Get returns the desk (as WorkspacesState holds it).
	Get(ctx context.Context) (State, error)
	// AddWorkspace adds a workspace, last, and shows it.
	AddWorkspace(ctx context.Context, request NewWorkspace) (Workspace, error)
	// RenameWorkspace names a workspace.
	RenameWorkspace(ctx context.Context, rename Rename) error
	// CloseWorkspace closes a workspace and every window on it (their
	// sessions end); the last workspace stays, emptied.
	CloseWorkspace(ctx context.Context, workspace string) error
	// Show shows a workspace.
	Show(ctx context.Context, workspace string) error
	// Open opens a window, focused.
	Open(ctx context.Context, request Open) (Window, error)
	// Close closes a window: its session ends, as typing exit does.
	Close(ctx context.Context, window string) error
	// Focus gives a window the keyboard: its workspace is shown, a
	// minimised window comes back, a floating one goes on top.
	Focus(ctx context.Context, window string) error
	// Float makes a window float, or tiles it again.
	Float(ctx context.Context, request Float) error
	// Place moves or sizes a floating window.
	Place(ctx context.Context, request Place) error
	// Minimise puts a window away, or brings it back.
	Minimise(ctx context.Context, request Minimise) error
	// Watch watches a window for activity or for silence, or for neither.
	Watch(ctx context.Context, request Watching) error
	// SetTag gives a window its tag line.
	SetTag(ctx context.Context, request Tagging) error
	// Move reorders a window, or sends it to another workspace.
	Move(ctx context.Context, request Move) error
	// Arrange sets a workspace's layout and zoom.
	Arrange(ctx context.Context, request Arrange) error
	// Projects lists the folders to work in: those opened before, the
	// last first, then those found under the project folders.
	Projects(ctx context.Context) ([]Project, error)
	// OpenProject opens a project in a workspace of its own, shown; the
	// one open for it already is shown again.
	OpenProject(ctx context.Context, request OpenProject) (Workspace, error)
	// Layouts lists the names of the user's saved layouts.
	Layouts(ctx context.Context) ([]string, error)
	// SaveLayout saves a workspace's windows as a layout file, and
	// returns its path.
	SaveLayout(ctx context.Context, request SaveLayout) (string, error)
	// LoadLayout opens a saved layout in a new workspace, shown.
	LoadLayout(ctx context.Context, name string) (Workspace, error)
	// Choose runs a window's action: its program is told through
	// ChosenState.
	Choose(ctx context.Context, choice Choice) error
	// SetSettings changes the workspace's settings; they apply at once,
	// on every screen, and are kept.
	SetSettings(ctx context.Context, settings Settings) error
	// Activate makes a screen the one used last (State.Active): a screen
	// calls it when it is typed on or clicked, and it is not already.
	Activate(ctx context.Context, screen string) error
	// Lock locks the desk (State.Locked) or, once a screen took the
	// person's password, opens it again.
	Lock(ctx context.Context, locked bool) error
}

// Choice is an action of a window, chosen.
type Choice struct {
	Window string `json:"window"`
	Action string `json:"action"`
}
