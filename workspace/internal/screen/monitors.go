package screen

import (
	"context"
)

// A workspace of its own for each monitor (E3, Options.OwnWorkspace): the
// graphics card's console runs a screen on each monitor, and each shows
// the workspace last chosen on it. The desk's current workspace is the
// active screen's, the one used last: that screen follows it, as a
// script's --do changes it; the others keep theirs. A screen used again
// tells the daemon its workspace as it becomes the active one; its calls
// go in order, the first making it active, so the daemon never takes a
// switch on one monitor for the other's.

// shownID is the workspace this screen shows.
func (thisRef *Screen) shownID() string {
	if thisRef.options.OwnWorkspace && thisRef.own != "" {
		return thisRef.own
	}
	return thisRef.state.Current
}

// showOn shows a workspace on this screen, and makes it the desk's
// current one.
func (thisRef *Screen) showOn(id string) {
	if thisRef.options.OwnWorkspace {
		thisRef.own = id
		thisRef.sync()
	}
	thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.Show(ctx, id) })
}

// ownFor makes the workspace holding a window the one this screen shows,
// as the window is focused.
func (thisRef *Screen) ownFor(window string) {
	if !thisRef.options.OwnWorkspace {
		return
	}
	if _, workspace, ok := thisRef.state.Window(window); ok {
		thisRef.own = workspace.ID
	}
}

// followOwn keeps the screen's workspace as the desk changes: before
// followActive, which notes whether the screen was the active one.
func (thisRef *Screen) followOwn() {
	if !thisRef.options.OwnWorkspace {
		return
	}
	if _, ok := thisRef.state.Workspace(thisRef.own); !ok { // first, or closed
		thisRef.own, thisRef.pushing = thisRef.state.Current, ""
	}
	was, now := thisRef.active.Load(), thisRef.isActive()
	switch {
	case now && !was: // used again: the desk shows its workspace
		if thisRef.state.Current != thisRef.own {
			own := thisRef.own
			thisRef.pushing = own
			thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.Show(ctx, own) })
		}
	case now && thisRef.pushing != "":
		if thisRef.state.Current == thisRef.pushing {
			thisRef.pushing = ""
		}
	case now:
		thisRef.own = thisRef.state.Current
	default:
		thisRef.pushing = ""
	}
}

// beforeCall makes the screen the active one before its call, when it is
// not (OwnWorkspace): its calls go in order, so the daemon has it active
// before a switch made on it. Off the UI goroutine.
func (thisRef *Screen) beforeCall(ctx context.Context) error {
	if thisRef.calls == nil || thisRef.active.Load() || thisRef.options.Workspaces == nil {
		return nil
	}
	return thisRef.options.Workspaces.Activate(ctx, thisRef.id)
}

// startCalls starts the calls' queue (OwnWorkspace).
func (thisRef *Screen) startCalls() {
	thisRef.calls = make(chan func(), 256)
	go func() {
		for call := range thisRef.calls {
			call()
		}
	}()
}

