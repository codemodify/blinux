package screen

import (
	"context"
	"fmt"

	"github.com/codemodify/blinux/workspace/wsapi"
	ui "goframework.io/terminal-ui"
	"goframework.io/terminal-ui-widgets/terminalview"
)

// Find in the window (Window ▸ Find…): the text asked for is found in the
// focused window's scrollback and screen (the framework's TerminalView.Find,
// R928), selected and scrolled to; then Enter or Down finds the next, Up
// the one before, C copies the match, Escape ends. While it lasts the keys
// are the find's, not the program's.

// finding is a find going on.
type finding struct {
	window, text string
	said         string
}

// startFind asks for the text to find in the focused window.
func (thisRef *Screen) startFind() {
	window, ok := thisRef.focused()
	if !ok || window.Minimised || thisRef.home {
		return
	}
	last := ""
	if thisRef.find != nil {
		last = thisRef.find.text
	}
	thisRef.ask("Find in the window", "the text to find", last, "Find", func(text string) {
		if text == "" {
			return
		}
		thisRef.find = &finding{window: window.ID, text: text}
		thisRef.findNext(false)
	})
}

// findPane is the window's view being searched; nil when it is gone.
func (thisRef *Screen) findPane() *pane {
	if thisRef.find == nil {
		return nil
	}
	window, _, ok := thisRef.state.Window(thisRef.find.window)
	if !ok {
		return nil
	}
	return thisRef.panes[window.Session]
}

// findNext finds the next match, or the one before.
func (thisRef *Screen) findNext(back bool) {
	p := thisRef.findPane()
	if p == nil {
		thisRef.endFind()
		return
	}
	index, count, err := p.view.Find(thisRef.find.text, terminalview.FindOptions{Backwards: back})
	switch {
	case err != nil:
		thisRef.find.said = "Find: " + err.Error()
	case count == 0:
		thisRef.find.said = fmt.Sprintf("%q is not in the window · Esc ends", thisRef.find.text)
	default:
		thisRef.find.said = fmt.Sprintf("%q: %d of %d · Enter or ↓ next, ↑ before, C copies, Esc ends", thisRef.find.text, index, count)
	}
	thisRef.showBanner()
}

// findKey is a key pressed while finding.
func (thisRef *Screen) findKey(key ui.Key) {
	switch {
	case key.Matches("enter"), key.Matches("down"):
		thisRef.findNext(false)
	case key.Matches("up"), key.Matches("shift+enter"):
		thisRef.findNext(true)
	case key.Text == "c" || key.Text == "C":
		if p := thisRef.findPane(); p != nil && p.view.Copy() {
			thisRef.endFind()
			thisRef.notice = "Copied"
			thisRef.bar.Invalidate()
			return
		}
		thisRef.endFind()
	default: // Escape, or any other key: the window's again
		thisRef.endFind()
	}
}

// endFind ends the find; the window keeps its selection and its scroll.
func (thisRef *Screen) endFind() {
	if thisRef.find == nil {
		return
	}
	thisRef.find.window = "" // the view stays where the match is until typed in
	thisRef.showBanner()
}

// findingNow tells whether the keys are the find's.
func (thisRef *Screen) findingNow() bool { return thisRef.find != nil && thisRef.find.window != "" }

// giveFKeys gives the focused window the F-keys, as a program that uses
// them needs (Midnight Commander): until Shift+F8 takes them back, every
// key is its program's; the menus are still a click away.
func (thisRef *Screen) giveFKeys() {
	if window, ok := thisRef.focused(); ok {
		thisRef.fkeys[window.ID] = true
		thisRef.showBanner()
	}
}

// takeFKeys takes the F-keys back from the focused window.
func (thisRef *Screen) takeFKeys() {
	if window, ok := thisRef.focused(); ok {
		delete(thisRef.fkeys, window.ID)
	}
	thisRef.showBanner()
}

// fkeysNow tells whether the focused window has the F-keys, and the
// keyboard.
func (thisRef *Screen) fkeysNow() bool {
	window, ok := thisRef.focused()
	return ok && thisRef.fkeys[window.ID] && thisRef.programHasKeys() && !thisRef.locked()
}

// snap floats the focused window over a part of the desk: "left" or
// "right" half, "top" or "bottom" half, or "all" of it (maximised).
func (thisRef *Screen) snap(where string) {
	window, ok := thisRef.focused()
	if !ok || thisRef.home {
		return
	}
	content := thisRef.desk.Content()
	w, h := content.Width, content.Height
	rect := wsapi.Rect{Width: w, Height: h}
	switch where {
	case "left":
		rect.Width = w / 2
	case "right":
		rect.X, rect.Width = w/2, w-w/2
	case "top":
		rect.Height = h / 2
	case "bottom":
		rect.Y, rect.Height = h/2, h-h/2
	}
	thisRef.call(func(ctx context.Context) error {
		return thisRef.options.Workspaces.Float(ctx, wsapi.Float{Window: window.ID, Floating: true, Rect: rect})
	})
}
