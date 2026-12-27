package screen

import (
	"context"
	"errors"
	"strings"

	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
)

// The lock: Workspace ▸ Lock (or terminal-workspace-environment --lock)
// locks the desk in the daemon (State.Locked), and every screen of it then
// shows the lock page in place of the windows, the menus and the F-keys:
// no command runs, no key or click reaches a window, and Shift+F8 does not
// leave for the shell under the workspace. The person's password, checked
// through the system's PAM on the screen it is typed on, opens it again on
// all of them. A screen that sees the daemon start again while locked (it
// keeps no lock past a restart, so that a new login is not locked) locks
// it again.

// lockPage is the lock's page and what it holds.
type lockPage struct {
	root     *ui.Flex
	password *widgets.SecretInput
	said     *widgets.Label
	checking bool
}

// locked tells whether this screen shows the lock.
func (thisRef *Screen) locked() bool { return thisRef.lockPage != nil }

// lockDesk locks the desk, where the password can be checked to open it
// again: never a lock with no key.
func (thisRef *Screen) lockDesk() {
	if thisRef.options.CheckPassword == nil {
		widgets.Notify(thisRef.app, "The workspace cannot be locked here: passwords cannot be checked.", widgets.Failure)
		return
	}
	if usable := thisRef.options.CanLock; usable != nil {
		if err := usable(); err != nil {
			widgets.Notify(thisRef.app, "The workspace cannot be locked: "+err.Error(), widgets.Failure)
			return
		}
	}
	thisRef.showLock()
	thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.Lock(ctx, true) })
}

// followLock follows the desk's lock in a new state.
func (thisRef *Screen) followLock() {
	switch {
	case thisRef.state.Locked:
		thisRef.relock = false
		thisRef.showLock()
	case thisRef.locked() && thisRef.relock:
		// The daemon started again, and forgot: this screen was locked.
		thisRef.relock = false
		thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.Lock(ctx, true) })
	case thisRef.locked() && !thisRef.lockPage.checking:
		thisRef.hideLock() // opened on another screen
	}
}

// showLock puts the lock page in place of everything.
func (thisRef *Screen) showLock() {
	if thisRef.locked() {
		return
	}
	for _, layer := range thisRef.app.Layers() { // dialogs, choosers, menus
		layer.Close()
	}
	thisRef.dialog, thisRef.overlay = nil, nil
	if thisRef.placing != "" {
		thisRef.placing = ""
		thisRef.showBanner()
	}
	page := &lockPage{password: widgets.NewSecretInput("password"), said: widgets.NewLabel("")}
	page.said.SetTone(widgets.ToneDanger)
	page.said.SetAlign(ui.Center)
	page.password.SetWidth(ui.Cells(34))
	page.password.OnSubmit(func() { thisRef.unlock() })
	title := widgets.NewLabel("Locked")
	title.SetTone(widgets.ToneAccent)
	title.SetAlign(ui.Center)
	who := thisRef.options.Who
	if who == "" {
		who = "the person logged in"
	}
	hint := widgets.NewLabel("Type the password of " + who + ", then Enter.")
	hint.SetAlign(ui.Center)
	box := ui.Column(title, hint, page.password, page.said)
	box.SetGap(1)
	box.SetAlign(ui.Center)
	box.SetWidth(ui.Cells(60))
	row := ui.Row(box)
	row.SetJustify(ui.JustifyCenter)
	row.SetWidth(ui.Fill(1))
	page.root = ui.Column(row)
	page.root.SetJustify(ui.JustifyCenter)
	page.root.SetWidth(ui.Fill(1))
	page.root.SetHeight(ui.Fill(1))
	thisRef.lockPage = page
	thisRef.root.Clear()
	thisRef.root.Add(page.root)
	thisRef.app.SetTitle("Locked")
	page.password.Focus()
}

// hideLock takes the lock page away: the desk again.
func (thisRef *Screen) hideLock() {
	if !thisRef.locked() {
		return
	}
	thisRef.lockPage.password.Wipe()
	thisRef.lockPage = nil
	thisRef.root.Clear()
	thisRef.root.Add(thisRef.top, thisRef.middle)
	if !thisRef.state.Settings.HideKeys {
		thisRef.root.Add(thisRef.hints)
	}
	thisRef.sync()
}

// unlock checks the password typed, off the screen's goroutine: PAM may
// take seconds (a wrong password waits on purpose).
func (thisRef *Screen) unlock() {
	page := thisRef.lockPage
	if page == nil || page.checking || page.password.Len() == 0 {
		return
	}
	page.checking = true
	page.said.SetTone(widgets.ToneMuted)
	page.said.SetText("Checking…")
	page.password.SetDisabled(true)
	password := page.password.Take()
	go func() {
		said, err := thisRef.options.CheckPassword(password)
		clear(password)
		thisRef.app.Do(func() {
			if thisRef.lockPage != page {
				return
			}
			page.checking = false
			page.password.SetDisabled(false)
			if err != nil {
				text := "That is not the password. Try again."
				if said = strings.TrimSpace(said); said != "" {
					text += " " + said
				} else if !errors.Is(err, errWrongPassword) && !strings.Contains(err.Error(), "uthentication failure") {
					text = "The password could not be checked: " + err.Error()
				}
				page.said.SetTone(widgets.ToneDanger)
				page.said.SetText(text)
				page.password.Focus()
				return
			}
			thisRef.hideLock()
			thisRef.call(func(ctx context.Context) error { return thisRef.options.Workspaces.Lock(ctx, false) })
		})
	}()
}

// errWrongPassword is a check's answer for a wrong password, in tests.
var errWrongPassword = errors.New("authentication failure")
