package screen

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/codemodify/blinux/workspace/internal/apps"
	"github.com/codemodify/blinux/workspace/wsapi"
	widgets "goframework.io/terminal-ui-widgets"
	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
)

// Go to anything (Window ▸ Go to…): one list of the windows of every
// workspace, the workspaces, the projects, the saved layouts, the apps and
// the commands, found by typing; the one chosen is shown, opened or run.

// usesName is the apps' uses, in the screen's state folder, for listing the
// most used first.
const usesName = "app-uses.json"

// gotoAnything opens the list.
func (thisRef *Screen) gotoAnything() {
	api := thisRef.options.Workspaces
	type found struct {
		projects []wsapi.Project
		layouts  []string
	}
	fetch(thisRef, func(ctx context.Context) (found, error) {
		projects, _ := api.Projects(ctx) // a part missing leaves the others
		layouts, _ := api.Layouts(ctx)
		return found{projects, layouts}, nil
	}, func(f found) {
		var rows []choice
		var runs []func()
		add := func(title, detail string, run func()) {
			rows = append(rows, choice{title: title, detail: detail})
			runs = append(runs, run)
		}
		for _, workspace := range thisRef.state.Workspaces {
			for _, window := range workspace.Windows {
				id := window.ID
				detail := "window · " + workspace.Name
				if window.Minimised {
					detail += " · minimised"
				}
				add(thisRef.label(window), detail, func() { thisRef.focus(id) })
			}
		}
		for _, workspace := range thisRef.state.Workspaces {
			id := workspace.ID
			add(workspace.Name, "workspace", func() {
				thisRef.leaveHome()
				thisRef.call(func(ctx context.Context) error { return api.Show(ctx, id) })
			})
		}
		for _, project := range f.projects {
			project := project
			add(project.Name, "project · "+short(project.Folder), func() { thisRef.openProject(project) })
		}
		for _, name := range f.layouts {
			name := name
			add(name, "saved layout", func() {
				thisRef.call(func(ctx context.Context) error { _, err := api.LoadLayout(ctx, name); return err })
			})
		}
		for _, app := range thisRef.appsByUse() {
			app := app
			detail := "app"
			if app.Comment != "" {
				detail += " · " + app.Comment
			}
			add(app.Name, detail, func() { thisRef.openApp(app) })
		}
		for _, each := range thisRef.app.Commands() { // the screen's own (not the package's list: it names this)
			if !strings.HasPrefix(each.Name, "ws.") || each.Name == "ws.goto" {
				continue
			}
			name, detail := each.Name, "command"
			if len(each.Keys) > 0 {
				detail += " · " + widgets.KeyLabel(each.Keys[0])
			}
			add(strings.TrimSuffix(each.Title, "…"), detail, func() { thisRef.app.RunCommand(name) })
		}
		thisRef.choose("Go to", "Type to find a window, workspace, project, layout, app or command", rows, func(index int) {
			runs[index]()
		})
	})
}

// openApp opens an app in a new window, and counts the use.
func (thisRef *Screen) openApp(app apps.App) {
	thisRef.used(app.ID)
	thisRef.open(wsapi.Open{Command: app.Command, Name: app.Name, Folder: app.Folder})
}

// appsByUse are the apps, the most used first, then by name.
func (thisRef *Screen) appsByUse() []apps.App {
	list := slices.Clone(thisRef.options.Apps())
	uses := thisRef.uses()
	slices.SortStableFunc(list, func(a, b apps.App) int { return uses[b.ID] - uses[a.ID] })
	return list
}

// uses are how many times each app was opened from the workspace.
func (thisRef *Screen) uses() map[string]int {
	uses := map[string]int{}
	if thisRef.options.State == "" {
		return uses
	}
	if text, err := disk.ReadFile(filepath.Join(thisRef.options.State, usesName)); err == nil {
		json.Unmarshal(text, &uses)
	}
	return uses
}

// used counts an app's use.
func (thisRef *Screen) used(id string) {
	if thisRef.options.State == "" || id == "" {
		return
	}
	uses := thisRef.uses()
	uses[id]++
	text, _ := json.Marshal(uses)
	if err := disk.WriteFile(filepath.Join(thisRef.options.State, usesName), text, vfs.Mode(0o600)); err != nil {
		thisRef.options.Logf("keeping the apps' uses: %v", err)
	}
}
