package screen

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/codemodify/terminal/termapi"
	text "goframework.io/terminal-ui-text"
	widgets "goframework.io/terminal-ui-widgets"
	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
)

// The composer (Window ▸ Compose…): several lines written in an editor
// (terminal-ui-text's TextArea), then sent to the focused window, or to
// every window of the workspace, as if typed: each line ends with Enter.
// And saving a window's text (Window ▸ Save the text…): its scrollback and
// screen, as plain text, to a file.

// composed is what the composer last held, shown again when it opens.
type composed struct{ text string }

// compose opens the composer.
func (thisRef *Screen) compose() {
	window, ok := thisRef.focused()
	if !ok || thisRef.home {
		return
	}
	area := text.NewTextArea("Lines to send; each ends with Enter")
	area.SetRows(4, 12)
	area.SetText(thisRef.composed.text)
	var dialog *widgets.Dialog
	finish := func(to []string) {
		if thisRef.dialog != dialog {
			return
		}
		thisRef.dialog = nil
		thisRef.composed.text = area.Text()
		dialog.Close()
		if data := typed(area.Text()); to != nil && data != "" {
			thisRef.composed.text = ""
			api := thisRef.options.Sessions
			thisRef.call(func(ctx context.Context) error {
				for _, session := range to {
					if err := api.Write(ctx, termapi.Input{Session: session, Data: []byte(data)}); err != nil {
						return err
					}
				}
				return nil
			})
		}
		thisRef.sync()
	}
	one := []string{window.Session}
	area.OnSubmit(func(string) { finish(one) })
	dialog = widgets.ShowDialog(thisRef.app, "Compose (Ctrl+Enter sends)", area,
		widgets.NewButton("Send", func() { finish(one) }),
		widgets.NewButton("Send to every window", func() { finish(thisRef.everyWindow()) }),
		widgets.NewButton("Cancel", func() { finish(nil) }))
	dialog.OnClose(func() { // Escape too: the text kept for next time
		if thisRef.dialog == dialog {
			thisRef.dialog = nil
			thisRef.composed.text = area.Text()
			thisRef.sync()
		}
	})
	thisRef.dialog = dialog
	area.Focus()
}

// homeDir is the user's home folder, where a window's text is saved by
// default; a test changes it.
var homeDir = os.UserHomeDir

// typed is text as typed into a terminal: each line ends with Enter (a
// carriage return), the blank lines at the end left out.
func typed(text string) string {
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return strings.ReplaceAll(text, "\n", "\r") + "\r"
}

// everyWindow are the sessions of the workspace shown's windows on the
// desk.
func (thisRef *Screen) everyWindow() []string {
	list := []string{}
	for _, window := range thisRef.current().Windows {
		if !window.Minimised {
			list = append(list, window.Session)
		}
	}
	return list
}

// saveText asks where to save the focused window's text, then saves it.
func (thisRef *Screen) saveText() {
	window, ok := thisRef.focused()
	if !ok || thisRef.home {
		return
	}
	p := thisRef.panes[window.Session]
	if p == nil {
		return
	}
	home, _ := homeDir()
	name := safeName(thisRef.label(window)) + "-" + now().Format("2006-01-02-150405") + ".txt"
	thisRef.ask("Save the window's text", "the file", filepath.Join(home, name), "Save", func(path string) {
		if path == "" {
			return
		}
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(home, path[2:])
		}
		if err := disk.WriteFile(path, []byte(windowText(p)), vfs.Mode(0o600)); err != nil {
			thisRef.say("Saving the text: " + err.Error())
			return
		}
		thisRef.say("Saved to " + short(path))
	})
}

// windowText is a window's scrollback and screen as plain text: a line the
// program's output wrapped is one line, the blank lines at the end left
// out.
func windowText(p *pane) string {
	emulator := p.view.Emulator()
	_, rows := emulator.Size()
	var out strings.Builder
	for row := -emulator.Scrollback(); row < rows; row++ {
		out.WriteString(emulator.Text(row))
		if !emulator.Wrapped(row) {
			out.WriteByte('\n')
		}
	}
	return strings.TrimRight(out.String(), "\n") + "\n"
}

// safeName is a window's label as a file name.
func safeName(label string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == ':' || r < ' ':
			return '-'
		case r == ' ':
			return '_'
		}
		return r
	}, strings.TrimSpace(label))
	if name == "" || name == "." || name == ".." {
		return "window"
	}
	return name
}

// sayFor is how long a word said on the bar stays.
var sayFor = 6 * time.Second

// say puts a word on the bar for a while, as Copied is; then the bar shows
// the windows again (or what lasts: a find, a recording).
func (thisRef *Screen) say(words string) {
	thisRef.notice = words
	thisRef.bar.Invalidate()
	thisRef.app.After(sayFor, func() {
		if thisRef.notice == words {
			thisRef.showBanner()
		}
	})
}
