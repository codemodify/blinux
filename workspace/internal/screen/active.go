package screen

import (
	"context"
	"crypto/rand"
	"encoding/hex"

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
	if !thisRef.screen.active.Load() {
		return nil
	}
	return thisRef.Sessions.Resize(ctx, size)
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
