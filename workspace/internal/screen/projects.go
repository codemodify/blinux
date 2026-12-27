package screen

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/codemodify/blinux/workspace/internal/apps"
	"github.com/codemodify/blinux/workspace/wsapi"
	widgets "goframework.io/terminal-ui-widgets"
)

// fetch runs a call to the daemon off the UI goroutine and gives its
// answer to done on it; a failure is told as a toast.
func fetch[T any](thisRef *Screen, work func(ctx context.Context) (T, error), done func(T)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		value, err := work(ctx)
		thisRef.app.Do(func() {
			if err != nil {
				thisRef.options.Logf("%v", err)
				widgets.Notify(thisRef.app, err.Error(), widgets.Failure)
				return
			}
			done(value)
		})
	}()
}

// home is the user's home folder; "" when not known.
var home, _ = os.UserHomeDir()

// short writes a folder under the home folder with ~.
func short(folder string) string {
	if home != "" {
		if rel, err := filepath.Rel(home, folder); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			if rel == "." {
				return "~"
			}
			return "~/" + rel
		}
	}
	return folder
}

// pickProject lists the projects to open one: those opened before first,
// each with its folder and what is known of it, and a last row to choose
// another folder.
func (thisRef *Screen) pickProject() {
	api := thisRef.options.Workspaces
	fetch(thisRef, api.Projects, func(projects []wsapi.Project) {
		rows := make([]choice, 0, len(projects)+1)
		for _, project := range projects {
			detail := short(project.Folder)
			switch {
			case project.Workspace != "":
				detail += " · open"
			case project.Problem != "":
				detail += " · layout broken"
			case project.HasFile && project.Trusted:
				detail += " · layout"
			case project.HasFile:
				detail += " · layout, asks"
			}
			rows = append(rows, choice{title: project.Name, detail: detail})
		}
		rows = append(rows, choice{title: "Another folder…"})
		thisRef.choose("Open a project", "Type to find a project", rows, func(index int) {
			if index == len(projects) {
				thisRef.pickFolder()
				return
			}
			thisRef.openProject(projects[index])
		})
	})
}

// openProject opens a project: its own layout when the user said yes to
// it before, or now; a shell in its folder otherwise.
func (thisRef *Screen) openProject(project wsapi.Project) {
	open := func(useFile bool) {
		api := thisRef.options.Workspaces
		thisRef.call(func(ctx context.Context) error {
			_, err := api.OpenProject(ctx, wsapi.OpenProject{Folder: project.Folder, UseFile: useFile})
			return err
		})
	}
	file := short(filepath.Join(project.Folder, wsapi.ProjectFile))
	switch {
	case project.Workspace != "" || !project.HasFile:
		open(false)
	case project.Problem != "":
		thisRef.dialog = widgets.Confirm(thisRef.app, "The project's layout cannot be used",
			file+": "+project.Problem+"\n\nOpen a shell in its folder?",
			[]string{"Open a shell", "Cancel"}, func(choice int) {
				thisRef.dialog = nil
				if choice == 0 {
					open(false)
				}
				thisRef.sync()
			})
	case project.Trusted || len(project.Runs) == 0:
		open(true)
	default:
		thisRef.dialog = widgets.Confirm(thisRef.app, "Run the project's layout?",
			file+" starts:\n\n  "+strings.Join(project.Runs, "\n  ")+
				"\n\nThey run only if you say yes, and it asks again when the file changes.",
			[]string{"Run them", "Just a shell", "Cancel"}, func(choice int) {
				thisRef.dialog = nil
				if choice < 2 {
					open(choice == 0)
				}
				thisRef.sync()
			}, widgets.DefaultButton(1))
	}
}

// pickFolder opens any folder as a project, chosen on the disk: a shell
// in it (a layout it has is offered the next time, from the list).
func (thisRef *Screen) pickFolder() {
	start := home
	if start == "" {
		start = "/"
	}
	picker := widgets.NewDiskPicker(start, widgets.ChooseFolder)
	layer := widgets.ShowFilePicker(thisRef.app, "Open a folder as a project", picker, func(paths []string) {
		if len(paths) == 0 {
			return
		}
		folder := picker.SystemPath(paths[0])
		api := thisRef.options.Workspaces
		thisRef.call(func(ctx context.Context) error {
			_, err := api.OpenProject(ctx, wsapi.OpenProject{Folder: folder})
			return err
		})
	})
	thisRef.overlay = layer
	layer.OnClose(func() {
		thisRef.app.Do(func() {
			if thisRef.overlay == layer {
				thisRef.overlay = nil
			}
			thisRef.sync()
		})
	})
}

// saveLayout saves the workspace shown: for a project's workspace, into
// the project's own file or as a layout of the user's; else as a layout of
// the user's, under a name asked for.
func (thisRef *Screen) saveLayout() {
	workspace := thisRef.current()
	api := thisRef.options.Workspaces
	save := func(request wsapi.SaveLayout) {
		request.Workspace = workspace.ID
		fetch(thisRef, func(ctx context.Context) (string, error) { return api.SaveLayout(ctx, request) },
			func(path string) { widgets.Notify(thisRef.app, "Saved in "+short(path), widgets.Success) })
	}
	asName := func() {
		thisRef.ask("Save the layout", "the layout's name", workspace.Name, "Save", func(name string) {
			save(wsapi.SaveLayout{Name: name})
		})
	}
	if workspace.Folder == "" {
		asName()
		return
	}
	thisRef.dialog = widgets.Confirm(thisRef.app, "Save the layout",
		"Into the project, as "+short(filepath.Join(workspace.Folder, wsapi.ProjectFile))+
			" (it opens with it, for anyone with the project), or as a layout of yours?",
		[]string{"Into the project", "As a layout of mine", "Cancel"}, func(choice int) {
			thisRef.dialog = nil
			switch choice {
			case 0:
				save(wsapi.SaveLayout{ToProject: true})
			case 1:
				asName()
			}
			thisRef.sync()
		})
}

// pickLayout lists the saved layouts to open one in a new workspace.
func (thisRef *Screen) pickLayout() {
	api := thisRef.options.Workspaces
	fetch(thisRef, api.Layouts, func(names []string) {
		if len(names) == 0 {
			widgets.Notify(thisRef.app, "No layout is saved yet: Workspace ▸ Save the layout saves one.", widgets.Info)
			return
		}
		rows := make([]choice, len(names))
		for i, name := range names {
			rows[i] = choice{title: name}
		}
		thisRef.choose("Open a saved layout", "Type to find a layout", rows, func(index int) {
			name := names[index]
			thisRef.call(func(ctx context.Context) error {
				_, err := api.LoadLayout(ctx, name)
				if errors.Is(err, wsapi.ErrNoLayout) {
					return errors.New("the layout " + name + " is not there any more")
				}
				return err
			})
		})
	})
}

// pickApp lists the apps that run in a terminal, to open one in a new
// window.
func (thisRef *Screen) pickApp() {
	list := thisRef.options.Apps
	fetch(thisRef, func(context.Context) ([]apps.App, error) { return list(), nil }, func(found []apps.App) {
		if len(found) == 0 {
			widgets.Notify(thisRef.app, "No app that runs in a terminal is installed: App Katalog installs them.", widgets.Info)
			return
		}
		rows := make([]choice, len(found))
		for i, app := range found {
			rows[i] = choice{title: app.Name, detail: app.Comment}
		}
		thisRef.choose("Open an app", "Type to find an app", rows, func(index int) {
			app := found[index]
			thisRef.open(wsapi.Open{Command: app.Command, Name: app.Name, Folder: app.Folder})
		})
	})
}
