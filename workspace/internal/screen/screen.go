// Package screen is terminal-workspace-environment's screen: the Terminal
// Workspace drawn in any terminal (the kernel console first). The menus and
// the workspaces with their windows on the top line, the desk under them
// with its windows tiled by the workspace's layout and floating over the
// tiles, and the F-keys on the bottom line.
//
// The screen holds no state of its own: terminal-workspace-environmentd
// owns the desk, terminald the sessions. Each window shows a terminald
// session, attached at terminald as the Terminal's renderers attach.
// Leaving the screen (Shift+F10) leaves every window and program running;
// the next screen shows the same desk.
//
// The keys are the F-keys alone, no prefix (the owner, 2026-12-26): every
// other key is the program's in the focused window.
package screen

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/codemodify/blinux/workspace/internal/apps"
	"github.com/codemodify/blinux/workspace/internal/status"
	"github.com/codemodify/blinux/workspace/layout"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/attach"
	"github.com/codemodify/terminal/termapi"
	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
	"goframework.io/terminal-ui-widgets/terminalview"
	"goframework.io/terminal/input"
)

// Options are the screen's settings.
type Options struct {
	// Workspaces is the daemon's API.
	Workspaces wsapi.Workspaces
	// Sessions is terminald's.
	Sessions termapi.Sessions
	// Leave leaves the screen: the app ends, the windows run on.
	Leave func()
	// Logf logs a problem.
	Logf func(format string, args ...any)
	// Apps lists the apps to open; nil: those installed (apps.Installed).
	Apps func() []apps.App
	// Status is system-config's program, followed for the top bar's
	// battery, network, sound and update; "": none shown (tests).
	Status string
	// Config is the workspace's configuration folder: its colours' file
	// (followed), the start at login; "": none (tests).
	Config string
	// OwnWorkspace makes the screen show a workspace of its own while
	// another screen is the one used: one of several monitors of the
	// graphics card's console (E3). Off, every screen shows the desk's
	// current workspace, as tmux's clients of a session do.
	OwnWorkspace bool
	// CheckPassword checks the password typed at the lock: said is what
	// the check had to say. nil: the workspace does not lock.
	CheckPassword func(password []byte) (said string, err error)
	// CanLock tells whether passwords can be checked now, before a lock;
	// nil: they can.
	CanLock func() error
	// Who is the person's name, on the lock page.
	Who string
	// State is the screen's state folder: the apps' uses; "": none kept.
	State string
}

// Screen is the workspace's screen.
type Screen struct {
	app     *ui.App
	options Options
	online  *attach.Online // terminald's connection, for the windows' sessions

	state     wsapi.State
	haveState bool
	sessions  map[string]termapi.Session // terminald's, by ID
	panes     map[string]*pane           // by session ID
	opened    bool                       // the first window of an empty desk was asked for

	root   *ui.Flex
	middle *ui.Flex // the rail, when shown, and the desk
	rail   *rail
	top    *ui.Flex // the menus and the bar
	menus  *widgets.MenuBar
	bar    *bar
	notice string // a word the top bar shows in place of the windows: a connection gone, keys placing a window
	desk   *desk
	hints  *widgets.KeyHints

	swallow              map[input.Key]bool // keys pressed for the screen, whose release is not the program's either
	placing              string             // the window moved and sized by keys (Shift+F5); "" for none
	dialog               *widgets.Dialog
	composed             composed  // the composer's text, kept while it is closed
	clips                []string  // the copies, the latest first
	overlay              *ui.Layer // a chooser or a file picker over the desk
	noticed              int64     // the last notice shown
	status               status.Status
	stopStatus           func()
	actions              []string // the commands of the focused window's actions
	home                 bool     // the home screen is shown in place of the windows
	homeSelected         int      // the home screen's tile chosen
	overview             bool     // every window as a tile, in place of the desk (Alt+0)
	afterFocus           *pendingCommand // a tag line's command waiting for its window's focus
	overviewSelected     int      // the overview's tile chosen
	connected, terminald bool
	id                   string                   // this screen's, to the daemon
	active               atomic.Bool              // this screen sizes the windows (isActive), for sizing
	own                  string                   // the workspace it shows (OwnWorkspace)
	pushing              string                   // its workspace told to the daemon, not there yet (OwnWorkspace)
	calls                chan func()              // the calls to the daemon, in order (OwnWorkspace)
	activating           bool                     // Activate asked, its state not come yet
	lockPage             *lockPage                // the lock shown; nil when not locked
	relock               bool                     // the daemon's connection went while locked
	load                 string                   // the machine's load, on the top bar
	samples              []sample                 // its last readings, for the home screen's graphs
	find                 *finding                 // the find in a window; its window "" when ended
	togetherOn           bool                     // typing goes to every window of the workspace shown
	together             atomic.Pointer[[]string] // their sessions, for sizing.Write; nil when off
	fkeys                map[string]bool          // windows given the F-keys (ws.fkeys), by window ID
}

// pane is a window's view of its session.
type pane struct {
	session string
	link    *attach.Session
	tap     *tapped // link, its output recorded while asked
	view    *terminalview.TerminalView
}

// command is one of the screen's commands: its name, title, F-key and what
// it does.
type command struct {
	name, title, key string
	run              func(*Screen)
}

// commands are the screen's commands, the F-keys alone (the owner,
// 2026-12-26). Shift+F1 to Shift+F8 are the second set: the Linux console
// sends them as F13 to F20 (its keymaps, the kernel's own and kbd's, give
// Shift+Fn as F(n+12)), which are bound too (keys); it sends nothing for
// Shift+F9 to Shift+F12 (F21 to F24 have no strings), so those are bound
// to nothing. A command with no key is in the menus and the palette.
var commands = []command{
	{"ws.commands", "Commands", "f1", (*Screen).palette},
	{"ws.new", "New", "f2", func(s *Screen) { s.open(wsapi.Open{}) }},
	{"ws.prev", "Prev", "f3", func(s *Screen) { s.step(-1) }},
	{"ws.next", "Next", "f4", func(s *Screen) { s.step(1) }},
	{"ws.layout", "Layout", "f5", (*Screen).nextLayout},
	{"ws.float", "Float", "f6", (*Screen).toggleFloat},
	{"ws.zoom", "Zoom", "f7", (*Screen).toggleZoom},
	{"ws.close", "Close", "f8", (*Screen).closeWindow},
	{"ws.menu", "Menu", "f9", func(s *Screen) { s.menus.Open(0) }},
	{"ws.scratch", "Scratch", "f10", (*Screen).scratch},
	{"ws.desk.prev", "◂Desk", "f11", func(s *Screen) { s.stepWorkspace(-1) }},
	{"ws.desk.next", "Desk▸", "f12", func(s *Screen) { s.stepWorkspace(1) }},
	{"ws.keys", "Keys", "shift+f1", func(s *Screen) { s.showKeys() }},
	{"ws.desk.new", "New workspace", "shift+f2", func(s *Screen) {
		s.call(func(ctx context.Context) error {
			_, err := s.options.Workspaces.AddWorkspace(ctx, wsapi.NewWorkspace{})
			return err
		})
	}},
	{"ws.back", "Move window back", "shift+f3", func(s *Screen) { s.shift(-1) }},
	{"ws.forward", "Move window forward", "shift+f4", func(s *Screen) { s.shift(1) }},
	{"ws.place", "Move and size the window", "shift+f5", (*Screen).startPlacing},
	{"ws.minimise", "Minimise the window", "shift+f6", (*Screen).minimise},
	{"ws.rename", "Rename the window", "shift+f7", (*Screen).renameWindow},
	{"ws.leave", "Leave (the windows run on)", "shift+f8", (*Screen).leave},
	{"ws.desk.rename", "Rename the workspace", "", (*Screen).renameWorkspace},
	{"ws.desk.close", "Close the workspace", "", (*Screen).closeWorkspace},
	{"ws.send", "Send the window to the next workspace", "", (*Screen).sendNext},
	{"ws.project", "Open a project…", "", (*Screen).pickProject},
	{"ws.launch", "Open an app…", "", (*Screen).pickApp},
	{"ws.notices", "Notices…", "", (*Screen).pickNotice},
	{"ws.layout.save", "Save the layout…", "", (*Screen).saveLayout},
	{"ws.layout.open", "Open a saved layout…", "", (*Screen).pickLayout},
	{"ws.home", "Home", "", (*Screen).toggleHome},
	{"ws.overview", "Overview of every window", "alt+0", (*Screen).toggleOverview},
	{"ws.desk.1", "Workspace 1", "alt+1", func(s *Screen) { s.showWorkspace(1) }},
	{"ws.desk.2", "Workspace 2", "alt+2", func(s *Screen) { s.showWorkspace(2) }},
	{"ws.desk.3", "Workspace 3", "alt+3", func(s *Screen) { s.showWorkspace(3) }},
	{"ws.desk.4", "Workspace 4", "alt+4", func(s *Screen) { s.showWorkspace(4) }},
	{"ws.desk.5", "Workspace 5", "alt+5", func(s *Screen) { s.showWorkspace(5) }},
	{"ws.desk.6", "Workspace 6", "alt+6", func(s *Screen) { s.showWorkspace(6) }},
	{"ws.desk.7", "Workspace 7", "alt+7", func(s *Screen) { s.showWorkspace(7) }},
	{"ws.desk.8", "Workspace 8", "alt+8", func(s *Screen) { s.showWorkspace(8) }},
	{"ws.desk.9", "Workspace 9", "alt+9", func(s *Screen) { s.showWorkspace(9) }},
	{"ws.settings", "Settings…", "", (*Screen).showSettings},
	{"ws.lock", "Lock", "", (*Screen).lockDesk},
	{"ws.goto", "Go to…", "", (*Screen).gotoAnything},
	{"ws.find", "Find in the window…", "", (*Screen).startFind},
	{"ws.together", "Type into every window", "", (*Screen).toggleTogether},
	{"ws.clips", "Paste a copy…", "", (*Screen).pickClip},
	{"ws.pick", "Pick from the screen…", "", (*Screen).pickFromScreen},
	{"ws.rail", "Side rail", "", (*Screen).toggleRail},
	{"ws.watch", "Watch the window for activity or silence…", "", (*Screen).watchWindow},
	{"ws.tag", "Edit the window's tag line…", "", (*Screen).editTag},
	{"ws.plumb", "Open from the screen…", "", (*Screen).openFromScreen},
	{"ws.record", "Record the window (again: stop)…", "", (*Screen).toggleRecording},
	{"ws.play", "Play a recording…", "", (*Screen).playRecording},
	{"ws.compose", "Compose lines to send…", "", (*Screen).compose},
	{"ws.savetext", "Save the window's text…", "", (*Screen).saveText},
	{"ws.fkeys", "Give the F-keys to the window", "", (*Screen).giveFKeys},
	{"ws.maximise", "Maximise the window", "", func(s *Screen) { s.snap("all") }},
	{"ws.snap.left", "Snap the window to the left half", "", func(s *Screen) { s.snap("left") }},
	{"ws.snap.right", "Snap the window to the right half", "", func(s *Screen) { s.snap("right") }},
	{"ws.snap.top", "Snap the window to the top half", "", func(s *Screen) { s.snap("top") }},
	{"ws.snap.bottom", "Snap the window to the bottom half", "", func(s *Screen) { s.snap("bottom") }},
}

// keyLog is where every key a window's view is given is written, with
// the command it runs, when TERMINAL_WORKSPACE_KEYLOG names a file: for
// finding what a console sends.
var keyLog = func() *os.File {
	path := os.Getenv("TERMINAL_WORKSPACE_KEYLOG")
	if path == "" {
		return nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil
	}
	return file
}()

// keys are the bindings of a command's key. On the Linux console, Shift+F1 to
// Shift+F8 arrive as F13 to F20; terminal-ui gives them as Shift+F1 to
// Shift+F8 there (R1019). Shift+F9 to F12 send nothing there: none is bound.
func keys(key string) []string {
	if key == "" {
		return nil
	}
	return []string{key}
}

// barKeys are the commands on the bottom line, in its order.
var barKeys = []string{"ws.commands", "ws.new", "ws.prev", "ws.next", "ws.layout", "ws.float", "ws.zoom",
	"ws.close", "ws.menu", "ws.scratch", "ws.desk.prev", "ws.desk.next"}

// New makes the screen for app; Root is its widget.
func New(app *ui.App, options Options) *Screen {
	if options.Logf == nil {
		options.Logf = func(string, ...any) {}
	}
	if options.Leave == nil {
		options.Leave = app.Quit
	}
	if options.Apps == nil {
		options.Apps = apps.Installed
	}
	thisRef := &Screen{app: app, options: options, online: attach.NewOnline(), sessions: map[string]termapi.Session{}, fkeys: map[string]bool{},
		panes: map[string]*pane{}, swallow: map[input.Key]bool{}, id: newScreenID()}
	thisRef.active.Store(true)
	if options.OwnWorkspace {
		thisRef.startCalls()
	}
	// The program's keys stay the program's: Ctrl+C, Tab, Ctrl+L, Ctrl+Z
	// are no commands of the workspace. Tab and Shift+Tab still move
	// between a dialog's fields and buttons: only a window's program does
	// not get them from the framework.
	for _, name := range []string{"focus.next", "focus.previous"} {
		if command, ok := app.Command(name); ok && command.Run != nil {
			step := command.Run
			command.Run = nil
			command.Handle = func() bool {
				if thisRef.programHasKeys() {
					return false
				}
				step()
				return true
			}
			app.AddCommand(command)
		}
	}
	for _, name := range []string{"app.quit", "app.redraw", "app.suspend"} {
		app.RemoveCommand(name)
	}
	app.Bind("terminal.copy")
	app.Bind("terminal.paste")
	for _, each := range commands {
		run := each.run
		app.AddCommand(ui.Command{Name: each.name, Title: each.title, Keys: keys(each.key),
			Run: func() {
				if !thisRef.locked() { // none while locked: the lock page alone has the keys
					run(thisRef)
				}
			}})
	}
	thisRef.menus = widgets.NewMenuBar()
	thisRef.bar = &bar{screen: thisRef}
	thisRef.bar.SetWidth(ui.Fill(1))
	thisRef.notice = "Connecting…"
	thisRef.desk = &desk{screen: thisRef}
	thisRef.desk.SetWidth(ui.Fill(1))
	thisRef.desk.SetHeight(ui.Fill(1))
	thisRef.desk.SetFocusable(true) // the keys go somewhere on an empty desk
	thisRef.hints = widgets.NewKeyHints()
	thisRef.hints.SetCommands(barKeys...)
	thisRef.hints.SetFixed(true)
	thisRef.top = ui.Row(thisRef.menus, thisRef.bar)
	thisRef.rail = &rail{screen: thisRef}
	thisRef.rail.SetHeight(ui.Fill(1))
	thisRef.middle = ui.Row(thisRef.desk)
	thisRef.middle.SetHeight(ui.Fill(1))
	thisRef.root = ui.Column(thisRef.top, thisRef.middle, thisRef.hints)
	thisRef.buildMenus()
	app.OnInput(func() { app.Do(func() { thisRef.activate(); thisRef.followFocus() }) })
	app.Every(15*time.Second, thisRef.bar.Invalidate) // the clock
	thisRef.followLoad()
	thisRef.followColours()
	thisRef.stopStatus = func() {}
	if options.Status != "" {
		ctx, cancel := context.WithCancel(context.Background())
		thisRef.stopStatus = cancel
		status.Watch(ctx, options.Status, func(now status.Status) {
			app.Do(func() { thisRef.status = now; thisRef.bar.Invalidate(); thisRef.desk.Invalidate() })
		})
	}
	return thisRef
}

// programHasKeys tells whether a window's view has the keyboard: its keys
// are its program's.
func (thisRef *Screen) programHasKeys() bool {
	for _, p := range thisRef.panes {
		if p.view.HasFocus() {
			return true
		}
	}
	return false
}

// Root is the screen's widget.
func (thisRef *Screen) Root() ui.Widget { return thisRef.root }

func (thisRef *Screen) buildMenus() {
	item := func(title, name string) widgets.MenuItem {
		key := ""
		for _, each := range commands {
			if each.name == name && each.key != "" {
				key = widgets.KeyLabel(each.key)
			}
		}
		return widgets.MenuItem{Title: title, Keys: key, Run: func() { thisRef.app.RunCommand(name) }}
	}
	separator := widgets.MenuItem{Separator: true}
	thisRef.menus.AddMenu("&Workspace", []widgets.MenuItem{
		item("&Home", "ws.home"), item("O&verview of every window", "ws.overview"), separator,
		item("&Open a project…", "ws.project"), item("&Save the layout…", "ws.layout.save"),
		item("Open a saved l&ayout…", "ws.layout.open"), separator,
		item("&New workspace", "ws.desk.new"), item("&Rename the workspace…", "ws.desk.rename"),
		item("&Close the workspace", "ws.desk.close"), separator,
		item("&Previous workspace", "ws.desk.prev"), item("Ne&xt workspace", "ws.desk.next"), separator,
		item("Side ra&il", "ws.rail"), item("Se&ttings…", "ws.settings"), item("Loc&k", "ws.lock"), item("&Leave (the windows run on)", "ws.leave"),
	})
	thisRef.menus.AddMenu("&Window", []widgets.MenuItem{
		item("&Go to…", "ws.goto"), separator,
		item("&New window", "ws.new"), item("Open an &app…", "ws.launch"), item("&Scratch window", "ws.scratch"), item("&Rename…", "ws.rename"), separator,
		item("Fin&d…", "ws.find"), item("&Type into every window", "ws.together"),
		item("Paste a cop&y…", "ws.clips"), item("Pick from t&he screen…", "ws.pick"), item("Open from the screen…", "ws.plumb"), item("Comp&ose…", "ws.compose"), item("Sa&ve the text…", "ws.savetext"),
		item("Record th&e window…", "ws.record"), item("P&lay a recording…", "ws.play"),
		item("Give the F-&keys to the window", "ws.fkeys"), item("Watch for activity or silence…", "ws.watch"), item("Edit the tag line…", "ws.tag"), separator,
		item("&Float or tile", "ws.float"), item("&Move and size", "ws.place"), item("&Zoom", "ws.zoom"),
		item("M&inimise", "ws.minimise"), separator,
		item("&Previous window", "ws.prev"), item("Ne&xt window", "ws.next"),
		item("Move &back", "ws.back"), item("Move &forward", "ws.forward"),
		item("Send to the next &workspace", "ws.send"), separator,
		item("&Close", "ws.close"),
	})
	layouts := []widgets.MenuItem{}
	for _, each := range []struct {
		title  string
		layout wsapi.Layout
	}{{"&Main and stack", wsapi.Main}, {"&Columns", wsapi.Columns}, {"&Rows", wsapi.Rows}, {"&Grid", wsapi.Grid}, {"&Stacked", wsapi.Stacked}} {
		chosen := each.layout
		layouts = append(layouts, widgets.MenuItem{Title: each.title, Run: func() { thisRef.setLayout(chosen) }})
	}
	layouts = append(layouts, separator, item("&Next layout", "ws.layout"), separator,
		item("Ma&ximise the window", "ws.maximise"), item("Snap it &left", "ws.snap.left"),
		item("Snap it righ&t", "ws.snap.right"), item("Snap it to&p", "ws.snap.top"),
		item("Snap it &bottom", "ws.snap.bottom"))
	thisRef.menus.AddMenu("&Layout", layouts)
	thisRef.menus.AddMenu("&Help", []widgets.MenuItem{item("&Commands", "ws.commands"),
		item("&Keys", "ws.keys"), item("&Notices…", "ws.notices")})
}

// SetConnected is the daemon's connection coming (true) or going. Run on
// the app's goroutine.
func (thisRef *Screen) SetConnected(up bool) {
	thisRef.connected = up
	if !up && thisRef.locked() {
		thisRef.relock = true
	}
	thisRef.showBanner()
	thisRef.openFirst()
}

// SetTerminald is terminald's connection coming (true) or going. Run on
// the app's goroutine.
func (thisRef *Screen) SetTerminald(up bool) {
	thisRef.terminald = up
	thisRef.online.Set(up)
	thisRef.showBanner()
	thisRef.openFirst()
}

// showBanner puts the word on a connection gone in the top bar, in place
// of the windows' names: the desk keeps its size, and the windows theirs.
func (thisRef *Screen) showBanner() {
	switch {
	case thisRef.placing != "":
		thisRef.notice = "Moving the window: arrows move it, Shift+arrows size it, Enter or Esc ends"
	case thisRef.findingNow():
		thisRef.notice = thisRef.find.said
	case thisRef.fkeysNow():
		thisRef.notice = "The F-keys go to the window: Shift+F8 takes them back"
	case thisRef.recordings() > 0:
		thisRef.notice = fmt.Sprintf("● Recording %d window(s) (Window ▸ Record the window ends it)", thisRef.recordings())
	case thisRef.togetherOn:
		thisRef.notice = "Typing into every window of the workspace (Window ▸ Type into every window ends it)"
	case !thisRef.connected:
		thisRef.notice = "The workspace's daemon is not answering: reconnecting… (the windows run on)"
	case !thisRef.terminald:
		thisRef.notice = "terminald is not answering: reconnecting… (the programs run on in it)"
	default:
		thisRef.notice = ""
	}
	thisRef.bar.Invalidate()
}

// SetSessions is terminald's list. Run on the app's goroutine.
func (thisRef *Screen) SetSessions(list []termapi.Session) {
	thisRef.sessions = map[string]termapi.Session{}
	for _, session := range list {
		thisRef.sessions[session.ID] = session
	}
	thisRef.sync()
}

// SetState is the daemon's desk. Run on the app's goroutine.
func (thisRef *Screen) SetState(state wsapi.State) {
	first := !thisRef.haveState
	thisRef.state = state
	thisRef.haveState = true
	thisRef.followOwn()
	thisRef.followActive()
	if first {
		thisRef.activate() // a screen started is the one being looked at
	}
	thisRef.followLock()
	if thisRef.locked() {
		return
	}
	thisRef.showNotices(first)
	thisRef.showKeysLine()
	thisRef.showRail()
	thisRef.openFirst()
	thisRef.sync()
	thisRef.syncActions()
	thisRef.runAfterFocus()
}

// openFirst opens a shell on a first start, once the desk and terminald
// are both there and the desk has no window at all.
func (thisRef *Screen) openFirst() {
	if thisRef.opened || !thisRef.haveState || !thisRef.terminald || !thisRef.connected {
		return
	}
	thisRef.opened = true
	for _, workspace := range thisRef.state.Workspaces {
		if len(workspace.Windows) > 0 {
			return
		}
	}
	thisRef.open(wsapi.Open{})
}

// current returns the workspace shown.
func (thisRef *Screen) current() wsapi.Workspace {
	workspace, _ := thisRef.state.Workspace(thisRef.shownID())
	return workspace
}

// focused returns the focused window of the workspace shown.
func (thisRef *Screen) focused() (wsapi.Window, bool) {
	workspace := thisRef.current()
	for _, window := range workspace.Windows {
		if window.ID == workspace.Focus {
			return window, true
		}
	}
	return wsapi.Window{}, false
}

// paneFor returns the window's pane, made on first use.
func (thisRef *Screen) paneFor(window wsapi.Window) *pane {
	if p := thisRef.panes[window.Session]; p != nil {
		return p
	}
	link := attach.New(sizing{thisRef.options.Sessions, thisRef}, window.Session, thisRef.online)
	view := terminalview.New(nil)
	view.SetKeyFilter(thisRef.filter)
	view.OnCopy(thisRef.copied)
	tap := &tapped{Session: link}
	view.Attach(tap)
	p := &pane{session: window.Session, link: link, tap: tap, view: view}
	thisRef.panes[window.Session] = p
	return p
}

// sync makes the desk show the workspace shown: its windows' views, in
// drawing order, the focused one with the keyboard; the views of windows
// gone are let go.
func (thisRef *Screen) sync() {
	if !thisRef.haveState || thisRef.locked() {
		return
	}
	wanted := map[string]bool{}
	for _, workspace := range thisRef.state.Workspaces {
		for _, window := range workspace.Windows {
			wanted[window.Session] = true
		}
	}
	for id, p := range thisRef.panes {
		if !wanted[id] {
			p.link.End()
			thisRef.endRecording(p)
			delete(thisRef.panes, id)
		}
	}
	workspace := thisRef.current()
	placed := layout.Desk(workspace, 1000, 1000) // the order; Arrange places them
	if thisRef.home || thisRef.overview {
		placed = nil
	}
	views := make([]ui.Widget, 0, len(placed))
	for _, each := range placed {
		p := thisRef.paneFor(each.Window)
		p.view.SetBorder(true, thisRef.title(each.Window)+thisRef.tagText(each.Window))
		views = append(views, p.view)
	}
	if !slices.Equal(views, thisRef.desk.Children()) {
		thisRef.desk.Clear()
		thisRef.desk.Add(views...)
	}
	thisRef.desk.Relayout()
	thisRef.bar.Invalidate()
	thisRef.followTogether(workspace)
	if thisRef.dialog == nil && thisRef.overlay == nil {
		if window, ok := thisRef.focused(); ok && !window.Minimised && !thisRef.home && !thisRef.overview {
			p := thisRef.panes[window.Session]
			if !p.view.HasFocus() {
				p.view.Focus()
			}
			go p.link.SendSize()
			thisRef.app.SetTitle(thisRef.label(window))
		} else {
			thisRef.desk.Focus()
		}
	}
}

// label is a window's name: the session's, else its program's title.
func (thisRef *Screen) label(window wsapi.Window) string {
	session, ok := thisRef.sessions[window.Session]
	text := session.Label()
	if !ok || text == "" {
		text = "terminal"
	}
	return text
}

// title is what a window's border shows.
func (thisRef *Screen) title(window wsapi.Window) string {
	text := thisRef.label(window)
	switch {
	case window.Scratch:
		text = "scratch · " + text
	case thisRef.current().Zoomed:
		text += " · zoomed"
	}
	return text
}

// followFocus tells the daemon when a click gave a window the keyboard.
func (thisRef *Screen) followFocus() {
	window, ok := thisRef.focused()
	for session, p := range thisRef.panes {
		if p.view.HasFocus() && (!ok || session != window.Session) {
			for _, each := range thisRef.current().Windows {
				if each.Session == session {
					thisRef.focus(each.ID)
				}
			}
			return
		}
	}
}

// filter tells the keys that are the screen's, not the program's: the
// F-keys of its commands, and while a window is placed by keys, the keys
// that place it.
func (thisRef *Screen) filter(key ui.Key) bool {
	if keyLog != nil {
		name, _ := thisRef.app.CommandFor(key)
		fmt.Fprintf(keyLog, "%s %q action %d: %q\n", key.Key, key.Text, key.Action, name)
	}
	code := key.Key
	code.Action, code.Text = 0, ""
	if key.Action == input.Release {
		if thisRef.swallow[code] {
			delete(thisRef.swallow, code)
			return true
		}
		return false
	}
	if thisRef.placing != "" {
		thisRef.swallow[code] = true
		thisRef.app.Do(func() { thisRef.placeKey(key) })
		return true
	}
	if thisRef.findingNow() {
		thisRef.swallow[code] = true
		thisRef.app.Do(func() { thisRef.findKey(key) })
		return true
	}
	if thisRef.fkeysNow() { // every key the program's, but the one that takes them back
		if key.Matches("shift+f8") { // on to ws.leave, which takes them back instead
			thisRef.swallow[code] = true
			return true
		}
		return false
	}
	if name, ok := thisRef.app.CommandFor(key); ok && strings.HasPrefix(name, "ws.") {
		thisRef.swallow[code] = true
		return true // on to the app's command
	}
	return false
}

// call runs a call to the daemon off the UI goroutine; a failure is told
// as a toast.
func (thisRef *Screen) call(work func(ctx context.Context) error) {
	run := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := thisRef.beforeCall(ctx); err != nil {
			thisRef.options.Logf("%v", err)
		}
		if err := work(ctx); err != nil {
			thisRef.options.Logf("%v", err)
			thisRef.app.Do(func() { widgets.Notify(thisRef.app, err.Error(), widgets.Failure) })
		}
	}
	if thisRef.calls != nil {
		thisRef.calls <- run
		return
	}
	go run()
}

func (thisRef *Screen) focus(id string) {
	thisRef.leaveHome()
	thisRef.ownFor(id)
	thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.Focus(ctx, id) })
}

// open opens a window, its session as large as the window will be: the
// place the layout gives it, or its floating place, inside its border.
func (thisRef *Screen) open(request wsapi.Open) {
	thisRef.leaveHome()
	content := thisRef.desk.Content()
	width, height := content.Width, content.Height
	if width <= 0 || height <= 0 { // not laid out yet: the screen, but for the bars
		size := thisRef.app.Size()
		width, height = size.Width, size.Height-2
	}
	rect := request.Rect
	if !request.Floating && !request.Scratch {
		workspace := thisRef.current()
		workspace.Zoomed = false
		workspace.Windows = append(workspace.Windows, wsapi.Window{ID: "new"})
		for _, placed := range layout.Desk(workspace, width, height) {
			if placed.Window.ID == "new" {
				rect = placed.Rect
			}
		}
	}
	if rect.Width <= 0 {
		rect = wsapi.Rect{Width: width, Height: height}
	}
	request.Columns, request.Rows = max(rect.Width-2, 10), max(rect.Height-2, 3)
	thisRef.call(func(ctx context.Context) error { _, err := thisRef.options.Workspaces.Open(ctx, request); return err })
}

// visible are the workspace's windows on the desk, in its order.
func (thisRef *Screen) visible() []wsapi.Window {
	var windows []wsapi.Window
	for _, window := range thisRef.current().Windows {
		if !window.Minimised {
			windows = append(windows, window)
		}
	}
	return windows
}

// step focuses the window after (1) or before (-1) the focused one,
// minimised ones too (they come back).
func (thisRef *Screen) step(by int) {
	windows := thisRef.current().Windows
	if len(windows) == 0 {
		return
	}
	at := slices.IndexFunc(windows, func(w wsapi.Window) bool { return w.ID == thisRef.current().Focus })
	next := windows[(at+by+len(windows))%len(windows)]
	if at < 0 {
		next = windows[0]
	}
	thisRef.focus(next.ID)
}

func (thisRef *Screen) stepWorkspace(by int) {
	workspaces := thisRef.state.Workspaces
	at := slices.IndexFunc(workspaces, func(w wsapi.Workspace) bool { return w.ID == thisRef.shownID() })
	if len(workspaces) < 2 || at < 0 {
		return
	}
	id := workspaces[(at+by+len(workspaces))%len(workspaces)].ID
	thisRef.showOn(id)
}

// shift moves the focused window back or forward in its workspace's order.
func (thisRef *Screen) shift(by int) {
	window, ok := thisRef.focused()
	if !ok {
		return
	}
	windows := thisRef.current().Windows
	at := slices.IndexFunc(windows, func(w wsapi.Window) bool { return w.ID == window.ID })
	to := at + by
	if to < 0 || to >= len(windows) {
		return
	}
	thisRef.call(func(ctx context.Context) error {
		return thisRef.options.Workspaces.Move(ctx, wsapi.Move{Window: window.ID, Index: to})
	})
}

func (thisRef *Screen) sendNext() {
	window, ok := thisRef.focused()
	workspaces := thisRef.state.Workspaces
	at := slices.IndexFunc(workspaces, func(w wsapi.Workspace) bool { return w.ID == thisRef.shownID() })
	if !ok || len(workspaces) < 2 {
		widgets.Notify(thisRef.app, "There is no other workspace: Shift+F2 adds one.", widgets.Info)
		return
	}
	to := workspaces[(at+1)%len(workspaces)].ID
	thisRef.call(func(ctx context.Context) error {
		return thisRef.options.Workspaces.Move(ctx, wsapi.Move{Window: window.ID, Workspace: to, Index: -1})
	})
}

func (thisRef *Screen) nextLayout() { thisRef.setLayout(thisRef.current().Layout.Next()) }

func (thisRef *Screen) setLayout(chosen wsapi.Layout) {
	workspace := thisRef.arrangeLocally(func(w *wsapi.Workspace) { w.Layout = chosen })
	thisRef.call(func(ctx context.Context) error {
		return thisRef.options.Workspaces.Arrange(ctx, wsapi.Arrange{Workspace: workspace.ID, Layout: chosen, Zoomed: workspace.Zoomed})
	})
}

func (thisRef *Screen) toggleZoom() {
	if _, ok := thisRef.focused(); !ok {
		return
	}
	workspace := thisRef.arrangeLocally(func(w *wsapi.Workspace) { w.Zoomed = !w.Zoomed })
	thisRef.call(func(ctx context.Context) error {
		return thisRef.options.Workspaces.Arrange(ctx, wsapi.Arrange{Workspace: workspace.ID, Zoomed: workspace.Zoomed})
	})
}

// arrangeLocally changes the workspace shown on this screen at once, so a
// key pressed again before the daemon's answer goes on from it; the daemon
// is told after, and its desk is the one kept.
func (thisRef *Screen) arrangeLocally(change func(*wsapi.Workspace)) wsapi.Workspace {
	for i := range thisRef.state.Workspaces {
		if workspace := &thisRef.state.Workspaces[i]; workspace.ID == thisRef.shownID() {
			change(workspace)
			thisRef.sync()
			return *workspace
		}
	}
	return wsapi.Workspace{}
}

func (thisRef *Screen) toggleFloat() {
	window, ok := thisRef.focused()
	if !ok {
		return
	}
	content := thisRef.desk.Content()
	rect := window.Rect
	if rect.Width == 0 {
		rect = layout.Centred(content.Width, content.Height, 0.6)
	}
	thisRef.call(func(ctx context.Context) error {
		return thisRef.options.Workspaces.Float(ctx, wsapi.Float{Window: window.ID, Floating: !window.Floating, Rect: rect})
	})
}

func (thisRef *Screen) minimise() {
	if window, ok := thisRef.focused(); ok {
		thisRef.call(func(ctx context.Context) error {
			return thisRef.options.Workspaces.Minimise(ctx, wsapi.Minimise{Window: window.ID, Minimised: true})
		})
	}
}

// scratch shows the scratch window, or hides it when it has the keyboard;
// the first time, it opens it, floating in the middle of the desk.
func (thisRef *Screen) scratch() {
	for _, workspace := range thisRef.state.Workspaces {
		for _, window := range workspace.Windows {
			if !window.Scratch {
				continue
			}
			id := window.ID
			switch {
			case workspace.ID == thisRef.shownID() && workspace.Focus == id && !window.Minimised:
				thisRef.call(func(ctx context.Context) error {
					return thisRef.options.Workspaces.Minimise(ctx, wsapi.Minimise{Window: id, Minimised: true})
				})
			case workspace.ID != thisRef.shownID():
				current := thisRef.shownID()
				thisRef.call(func(ctx context.Context) error {
					if err := thisRef.options.Workspaces.Move(ctx, wsapi.Move{Window: id, Workspace: current, Index: -1}); err != nil {
						return err
					}
					return thisRef.options.Workspaces.Focus(ctx, id)
				})
			default:
				thisRef.focus(id)
			}
			return
		}
	}
	content := thisRef.desk.Content()
	thisRef.open(wsapi.Open{Scratch: true, Floating: true, Rect: layout.Centred(content.Width, content.Height, 0.6)})
}

// closeWindow closes the focused window, asking first when a program runs
// in it.
func (thisRef *Screen) closeWindow() {
	window, ok := thisRef.focused()
	if !ok {
		return
	}
	end := func() {
		thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.Close(ctx, window.ID) })
	}
	if session, ok := thisRef.sessions[window.Session]; ok && !session.Running {
		end()
		return
	}
	api := thisRef.options.Sessions
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		busy, err := api.Busy(ctx, window.Session)
		thisRef.app.Do(func() {
			if err == nil && !busy.Busy {
				end()
				return
			}
			what := "A program is running in this window."
			if busy.Program != "" {
				what = busy.Program + " is running in this window."
			}
			thisRef.dialog = widgets.Confirm(thisRef.app, "Close the window?", what+" Closing the window ends it.",
				[]string{"Close the window", "Keep it"}, func(choice int) {
					thisRef.dialog = nil
					if choice == 0 {
						end()
					}
					thisRef.sync()
				}, widgets.DefaultButton(1))
		})
	}()
}

func (thisRef *Screen) closeWorkspace() {
	workspace := thisRef.current()
	if len(workspace.Windows) == 0 {
		thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.CloseWorkspace(ctx, workspace.ID) })
		return
	}
	thisRef.dialog = widgets.Confirm(thisRef.app, "Close the workspace?",
		"Its windows close too, and the programs in them end.",
		[]string{"Close the workspace", "Keep it"}, func(choice int) {
			thisRef.dialog = nil
			if choice == 0 {
				thisRef.call(func(ctx context.Context) error {
					return thisRef.options.Workspaces.CloseWorkspace(ctx, workspace.ID)
				})
			}
			thisRef.sync()
		}, widgets.DefaultButton(1))
}

// ask asks for a name in a dialog, then gives it to done; button is the
// word that says yes.
func (thisRef *Screen) ask(title, placeholder, value, button string, done func(name string)) {
	field := widgets.NewInput(placeholder)
	field.SetText(value)
	var dialog *widgets.Dialog
	finish := func(ok bool) {
		if thisRef.dialog != dialog {
			return
		}
		thisRef.dialog = nil
		dialog.Close()
		if ok {
			done(field.Text())
		}
		thisRef.sync()
	}
	field.OnSubmit(func(string) { finish(true) })
	dialog = widgets.ShowDialog(thisRef.app, title, field,
		widgets.NewButton(button, func() { finish(true) }), widgets.NewButton("Cancel", func() { finish(false) }))
	dialog.OnClose(func() { // Escape too: the keyboard back in the window
		if thisRef.dialog == dialog {
			thisRef.dialog = nil
			thisRef.sync()
		}
	})
	thisRef.dialog = dialog
	field.Focus()
}

func (thisRef *Screen) renameWindow() {
	window, ok := thisRef.focused()
	if !ok {
		return
	}
	session := thisRef.sessions[window.Session]
	thisRef.ask("Rename the window", "the program's title", session.Name, "Rename", func(name string) {
		api := thisRef.options.Sessions
		thisRef.call(func(ctx context.Context) error {
			return api.Rename(ctx, termapi.Rename{Session: window.Session, Name: name})
		})
	})
}

func (thisRef *Screen) renameWorkspace() {
	workspace := thisRef.current()
	thisRef.ask("Rename the workspace", "its number", workspace.Name, "Rename", func(name string) {
		thisRef.call(func(ctx context.Context) error {
			return thisRef.options.Workspaces.RenameWorkspace(ctx, wsapi.Rename{Workspace: workspace.ID, Name: name})
		})
	})
}

func (thisRef *Screen) palette() { widgets.OpenCommandPalette(thisRef.app) }

// showKeys lists the screen's keys, as the app has them (its commands'
// first keys).
func (thisRef *Screen) showKeys() {
	var lines []string
	for _, command := range thisRef.app.Commands() {
		if strings.HasPrefix(command.Name, "ws.") && len(command.Keys) > 0 {
			lines = append(lines, widgets.KeyLabel(command.Keys[0])+"  "+command.Title)
		}
	}
	thisRef.dialog = widgets.Confirm(thisRef.app, "Keys", strings.Join(lines, "\n"), []string{"Close"},
		func(int) { thisRef.dialog = nil; thisRef.sync() })
}

func (thisRef *Screen) leave() {
	if thisRef.fkeysNow() { // Shift+F8 in a window given the F-keys takes them back
		thisRef.takeFKeys()
		return
	}
	thisRef.stopStatus()
	for _, p := range thisRef.panes {
		p.link.Close()
	}
	thisRef.options.Leave()
}

// startPlacing moves and sizes the focused window by keys: the arrows move
// it, Shift and the arrows size it, Enter or Escape end. A tiled window
// floats first.
func (thisRef *Screen) startPlacing() {
	window, ok := thisRef.focused()
	if !ok {
		return
	}
	if !window.Floating {
		thisRef.toggleFloat()
	}
	thisRef.placing = window.ID
	thisRef.showBanner()
}

func (thisRef *Screen) placeKey(key ui.Key) {
	window, _, ok := thisRef.state.Window(thisRef.placing)
	if !ok || key.Matches("enter") || key.Matches("escape") {
		thisRef.placing = ""
		thisRef.showBanner()
		return
	}
	rect := window.Rect
	content := thisRef.desk.Content()
	if rect.Width == 0 {
		rect = layout.Centred(content.Width, content.Height, 0.6)
	}
	for _, each := range []struct {
		key    string
		change func(*wsapi.Rect)
	}{
		{"left", func(r *wsapi.Rect) { r.X-- }}, {"right", func(r *wsapi.Rect) { r.X++ }},
		{"up", func(r *wsapi.Rect) { r.Y-- }}, {"down", func(r *wsapi.Rect) { r.Y++ }},
		{"shift+left", func(r *wsapi.Rect) { r.Width-- }}, {"shift+right", func(r *wsapi.Rect) { r.Width++ }},
		{"shift+up", func(r *wsapi.Rect) { r.Height-- }}, {"shift+down", func(r *wsapi.Rect) { r.Height++ }},
	} {
		if key.Matches(each.key) {
			each.change(&rect)
		}
	}
	thisRef.place(window.ID, layout.Keep(rect, content.Width, content.Height))
}

// place moves a floating window at once on this screen, and tells the
// daemon.
func (thisRef *Screen) place(id string, rect wsapi.Rect) {
	for i := range thisRef.state.Workspaces {
		for j := range thisRef.state.Workspaces[i].Windows {
			if window := &thisRef.state.Workspaces[i].Windows[j]; window.ID == id {
				window.Rect = rect
			}
		}
	}
	thisRef.desk.Relayout()
	thisRef.call(func(ctx context.Context) error {
		return thisRef.options.Workspaces.Place(ctx, wsapi.Place{Window: id, Rect: rect})
	})
}

// SetWorkspaces gives the screen the daemon's API, once its link is made.
// Call it before the app runs.
func (thisRef *Screen) SetWorkspaces(api wsapi.Workspaces) { thisRef.options.Workspaces = api }
