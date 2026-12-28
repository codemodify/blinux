package screen

import (
	"context"
	"strings"
	"unicode"

	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/termapi"
	ui "goframework.io/terminal-ui"
	"goframework.io/terminal/cells"
)

// Tag lines (G3) and a right click on the text (G2), acme's ways with the
// mouse, kept off what the program in a window has: a tag line is on the
// window's border, which is the workspace's, and a right click goes to the
// workspace only where the program has not taken the mouse, or with Shift
// held (terminalview's rule).

// tagCommands are the words of a tag line that run a command of the
// workspace's on the window, by their lower case.
var tagCommands = map[string]string{
	"zoom": "ws.zoom", "float": "ws.float", "close": "ws.close", "minimise": "ws.minimise",
	"find": "ws.find", "rename": "ws.rename", "record": "ws.record", "save": "ws.savetext",
	"pick": "ws.pick", "open": "ws.plumb", "watch": "ws.watch", "compose": "ws.compose",
}

// tagWords are a window's tag line's words; none when tag lines are off.
func (thisRef *Screen) tagWords(window wsapi.Window) []string {
	if thisRef.state.Settings.HideTags {
		return nil
	}
	tag := window.Tag
	if tag == "" {
		tag = wsapi.DefaultTag
	}
	return strings.Fields(tag)
}

// tagText is the tag line as the border's title shows it after the
// window's own: each word in brackets.
func (thisRef *Screen) tagText(window wsapi.Window) string {
	words := thisRef.tagWords(window)
	if len(words) == 0 {
		return ""
	}
	return "  [" + strings.Join(words, "] [") + "]"
}

// tagAt is the tag line's word at x on a window's top border, its rect r;
// "" for none. The border's title starts 2 cells in, after a space
// (terminal-ui's border), and is cut 2 cells before the end.
func (thisRef *Screen) tagAt(window wsapi.Window, r wsapi.Rect, x int) string {
	at := r.X + 3 + cells.Width(thisRef.title(window)) + 2
	end := r.X + r.Width - 2
	for _, word := range thisRef.tagWords(window) {
		width := cells.Width(word) + 2
		if at+width > end {
			return ""
		}
		if x >= at && x < at+width {
			return word
		}
		at += width + 1
	}
	return ""
}

// runTag runs a tag line's word for a window: a command of the
// workspace's once the window has the keyboard, else the word typed in
// the window as a command line, when no program runs there.
func (thisRef *Screen) runTag(window wsapi.Window, word string) {
	if command, ok := tagCommands[strings.ToLower(word)]; ok {
		if focused, ok := thisRef.focused(); ok && focused.ID == window.ID {
			thisRef.app.RunCommand(command)
			return
		}
		thisRef.afterFocus = &pendingCommand{window: window.ID, command: command}
		thisRef.focus(window.ID)
		return
	}
	api, session := thisRef.options.Sessions, window.Session
	thisRef.focus(window.ID)
	thisRef.call(func(ctx context.Context) error {
		if busy, err := api.Busy(ctx, session); err == nil && busy.Busy {
			thisRef.app.Do(func() { thisRef.say(word + " is not typed: a program runs in the window") })
			return nil
		}
		return api.Write(ctx, termapi.Input{Session: session, Data: []byte(word + "\r")})
	})
}

// pendingCommand is a tag line's command waiting for its window to have
// the keyboard.
type pendingCommand struct {
	window, command string
}

// runAfterFocus runs the command waiting for the window focused now.
func (thisRef *Screen) runAfterFocus() {
	pending := thisRef.afterFocus
	if pending == nil {
		return
	}
	if focused, ok := thisRef.focused(); ok && focused.ID == pending.window {
		thisRef.afterFocus = nil
		thisRef.app.RunCommand(pending.command)
	} else if _, _, ok := thisRef.state.Window(pending.window); !ok {
		thisRef.afterFocus = nil
	}
}

// openAt opens what is under a right click in a window: the word there,
// handed to the plumber as Open from the screen does.
func (thisRef *Screen) openAt(window wsapi.Window, r wsapi.Rect, point ui.Point) {
	p := thisRef.panes[window.Session]
	if p == nil {
		return
	}
	row, column := point.Y-r.Y-1, point.X-r.X-1
	emulator := p.view.Emulator()
	if _, rows := emulator.Size(); row < 0 || row >= rows || column < 0 {
		return
	}
	word := wordAt(emulator.Text(row), column)
	if word == "" {
		return
	}
	thisRef.focus(window.ID)
	thisRef.plumb(word, thisRef.windowFolder(window, p))
}

// wordAt is the word on a line at a column (cells): the characters
// around it that are not spaces, without the quotes, brackets and
// punctuation around them.
func wordAt(line string, column int) string {
	runes := []rune(line)
	at, x := -1, 0
	for i, r := range runes {
		width := max(cells.Width(string(r)), 1)
		if column >= x && column < x+width {
			at = i
			break
		}
		x += width
	}
	if at < 0 || unicode.IsSpace(runes[at]) {
		return ""
	}
	from, to := at, at+1
	for from > 0 && !unicode.IsSpace(runes[from-1]) {
		from--
	}
	for to < len(runes) && !unicode.IsSpace(runes[to]) {
		to++
	}
	return strings.TrimRight(strings.Trim(string(runes[from:to]), "\"'`()<>[]{}"), ".,;:!?\"'`)]}>")
}

// editTag asks for the focused window's tag line.
func (thisRef *Screen) editTag() {
	window, ok := thisRef.focused()
	if !ok {
		return
	}
	tag := window.Tag
	if tag == "" {
		tag = wsapi.DefaultTag
	}
	id := window.ID
	thisRef.ask("The window's tag line", "words: Zoom Float Close Find Pick Open Record Save Watch, or a command line's", tag, "Save", func(text string) {
		thisRef.call(func(ctx context.Context) error {
			return thisRef.options.Workspaces.SetTag(ctx, wsapi.Tagging{Window: id, Tag: text})
		})
	})
}
