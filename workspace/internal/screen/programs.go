package screen

import (
	"context"
	"fmt"
	"slices"

	"github.com/codemodify/blinux/workspace/wsapi"
	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
)

// kinds are the toasts' kinds of the notices' levels.
var kinds = map[wsapi.Level]widgets.Kind{wsapi.Info: widgets.Info, wsapi.Success: widgets.Success,
	wsapi.Warning: widgets.Warning, wsapi.Failure: widgets.Failure}

// showNotices shows the notices come since the last state, as toasts
// naming their window; at the first state they are only noted (they were
// shown, or the screen was not there).
func (thisRef *Screen) showNotices(first bool) {
	for _, notice := range thisRef.state.Notices {
		if notice.ID <= thisRef.noticed {
			continue
		}
		thisRef.noticed = notice.ID
		if first {
			continue
		}
		text := notice.Text
		if window, _, ok := thisRef.state.Window(notice.Window); ok {
			text = thisRef.label(window) + ": " + text
		}
		widgets.Notify(thisRef.app, text, kinds[notice.Level])
	}
}

// syncActions offers the focused window's actions as the app's commands:
// in the command palette, named after the window.
func (thisRef *Screen) syncActions() {
	window, ok := thisRef.focused()
	var names []string
	if ok {
		label := thisRef.label(window)
		for i, action := range window.Actions {
			name := fmt.Sprintf("ws.do.%d", i)
			names = append(names, name)
			id, choice := window.ID, action.ID
			thisRef.app.AddCommand(ui.Command{Name: name, Title: label + ": " + action.Title, Run: func() {
				thisRef.call(func(ctx context.Context) error {
					return thisRef.options.Workspaces.Choose(ctx, wsapi.Choice{Window: id, Action: choice})
				})
			}})
		}
	}
	for _, name := range thisRef.actions {
		if !slices.Contains(names, name) {
			thisRef.app.RemoveCommand(name)
		}
	}
	thisRef.actions = names
}

// pickNotice lists the last notices, the newest first; choosing one
// focuses its window.
func (thisRef *Screen) pickNotice() {
	notices := slices.Clone(thisRef.state.Notices)
	slices.Reverse(notices)
	if len(notices) == 0 {
		widgets.Notify(thisRef.app, "No program has sent a notice.", widgets.Info)
		return
	}
	rows := make([]choice, len(notices))
	for i, notice := range notices {
		where := "a window closed"
		if window, _, ok := thisRef.state.Window(notice.Window); ok {
			where = thisRef.label(window)
		}
		rows[i] = choice{title: notice.Text, detail: where + " · " + notice.At.Local().Format("15:04")}
	}
	thisRef.choose("Notices", "Type to find a notice", rows, func(index int) {
		if _, _, ok := thisRef.state.Window(notices[index].Window); ok {
			thisRef.focus(notices[index].Window)
		}
	})
}
