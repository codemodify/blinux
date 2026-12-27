package screen

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"

	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/termapi"
)

// The workspace can be on several screens at once (the console, an SSH
// login, a Terminal window): the one used last sizes the windows'
// sessions (wsapi.State.Active), and the others show them at its sizes,
// so two screens of different sizes never take turns resizing every
// program.

// newScreenID names this screen to the daemon.
func newScreenID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return "screen-" + hex.EncodeToString(b)
}

// sizing is terminald's API for the windows' views, but for their sizes,
// which go on only while this screen is the active one.
type sizing struct {
	termapi.Sessions
	screen *Screen
}

func (thisRef sizing) Resize(ctx context.Context, size termapi.Size) error {
	if !thisRef.screen.active.Load() || size.Columns < 1 || size.Rows < 1 {
		return nil // a window shrunk to its title (stacked) keeps its program's size
	}
	return thisRef.Sessions.Resize(ctx, size)
}

// Write is what a window's view sends its program; while typing goes to
// every window of the workspace (ws.together), what the focused one is
// sent goes to the others too, as tmux's synchronized panes.
func (thisRef sizing) Write(ctx context.Context, input termapi.Input) error {
	err := thisRef.Sessions.Write(ctx, input)
	if list := thisRef.screen.together.Load(); list != nil && slices.Contains(*list, input.Session) {
		for _, other := range *list {
			if other != input.Session {
				thisRef.Sessions.Write(ctx, termapi.Input{Session: other, Data: input.Data})
			}
		}
	}
	return err
}

// isActive tells whether this screen sizes the windows: it is the one used
// last, or none is yet.
func (thisRef *Screen) isActive() bool {
	return thisRef.state.Active == "" || thisRef.state.Active == thisRef.id
}

// followActive notes the state's active screen; when this screen becomes
// it, its windows' sizes go to terminald.
func (thisRef *Screen) followActive() {
	thisRef.activating = false
	now := thisRef.isActive()
	if now == thisRef.active.Swap(now) || !now {
		return
	}
	for _, p := range thisRef.panes {
		go p.link.SendSize()
	}
}

// activate makes this screen the active one, as it is used.
func (thisRef *Screen) activate() {
	if !thisRef.haveState || !thisRef.connected || thisRef.state.Active == thisRef.id || thisRef.activating {
		return
	}
	thisRef.activating = true
	id := thisRef.id
	thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.Activate(ctx, id) })
}

// toggleTogether turns typing into every window of the workspace on or off.
func (thisRef *Screen) toggleTogether() {
	thisRef.togetherOn = !thisRef.togetherOn
	thisRef.followTogether(thisRef.current())
	thisRef.showBanner()
}

// followTogether keeps the sessions typed into together those of the
// workspace shown, its windows on the desk.
func (thisRef *Screen) followTogether(workspace wsapi.Workspace) {
	if !thisRef.togetherOn {
		thisRef.together.Store(nil)
		return
	}
	var list []string
	for _, window := range workspace.Windows {
		if !window.Minimised {
			list = append(list, window.Session)
		}
	}
	thisRef.together.Store(&list)
}
