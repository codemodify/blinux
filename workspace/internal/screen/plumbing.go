package screen

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/codemodify/blinux/workspace/internal/plumb"
	"github.com/codemodify/blinux/workspace/wsapi"
)

// Open from the screen (Window ▸ Open from the screen…): the same list as
// Pick from the screen, but the one chosen is opened by the plumber's
// rules (internal/plumb; the user's in the config folder's "plumbing"
// file): a file in the editor at its line, a folder with a shell in it, a
// picture or anything else as the user's rules say, in a new window.

// windowFolder is where the focused window's program is: the folder its
// shell says (OSC 7), else where it started, else the home folder.
func (thisRef *Screen) windowFolder(window wsapi.Window, p *pane) string {
	if said := p.view.WorkingDirectory(); said != "" {
		if place, err := url.Parse(said); err == nil && place.Path != "" {
			return place.Path
		}
	}
	if session, ok := thisRef.sessions[window.Session]; ok && session.Folder != "" {
		return session.Folder
	}
	home, _ := homeDir()
	return home
}

// openFromScreen lists what can be opened on the focused window's screen.
func (thisRef *Screen) openFromScreen() {
	window, ok := thisRef.focused()
	if !ok || thisRef.home {
		return
	}
	p := thisRef.panes[window.Session]
	if p == nil {
		return
	}
	found := pickIn(screenText(p))
	if len(found) == 0 {
		thisRef.say("No link, path or hash on the screen")
		return
	}
	rows := make([]choice, len(found))
	for i, each := range found {
		rows[i] = choice{title: each, detail: pickKind(each)}
	}
	folder := thisRef.windowFolder(window, p)
	thisRef.choose("Open from the screen", "Type to narrow; Enter opens it", rows, func(index int) {
		thisRef.plumb(found[index], folder)
	})
}

// plumb opens text as the rules say.
func (thisRef *Screen) plumb(text, folder string) {
	var rules []plumb.Rule
	if thisRef.options.Config != "" {
		var err error
		if rules, err = plumb.Read(filepath.Join(thisRef.options.Config, plumb.FileName)); err != nil {
			thisRef.say("The plumbing file: " + err.Error())
		}
	}
	home, _ := homeDir()
	plumbed, ok := plumb.Plumb(text, rules, plumb.Place{Folder: folder, Home: home, Editor: plumb.Editor(os.Getenv, exec.LookPath)})
	switch {
	case !ok:
		thisRef.say("Nothing opens " + text + ": it is not there")
	case plumbed.Copy:
		thisRef.copied(text)
		thisRef.say("Copied (" + plumbed.Why + ")")
	default:
		thisRef.open(wsapi.Open{Command: plumbed.Command, Folder: plumbed.Folder, Name: filepath.Base(text)})
	}
}
