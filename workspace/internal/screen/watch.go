package screen

import (
	"context"

	"github.com/codemodify/blinux/workspace/wsapi"
)

// watches are the chooser's rows for Watch the window: what a window not
// looked at is marked for, on the bar and the rail (A5).
var watches = []struct {
	watch         wsapi.Watch
	title, detail string
}{
	{"", "Only a bell", "! when it rings"},
	{wsapi.Activity, "Activity", "# when its program starts writing"},
	{wsapi.Silence, "Silence", "~ when it has written nothing for 30 seconds"},
}

// watchWindow asks what the focused window is watched for.
func (thisRef *Screen) watchWindow() {
	window, ok := thisRef.focused()
	if !ok {
		return
	}
	rows := make([]choice, len(watches))
	for i, each := range watches {
		rows[i] = choice{title: each.title, detail: each.detail}
		if each.watch == window.Watch {
			rows[i].detail = "(now) " + rows[i].detail
		}
	}
	id := window.ID
	thisRef.choose("Watch "+thisRef.label(window)+" for", "", rows, func(index int) {
		watch := watches[index].watch
		thisRef.call(func(ctx context.Context) error {
			return thisRef.options.Workspaces.Watch(ctx, wsapi.Watching{Window: id, Watch: watch})
		})
	})
}
