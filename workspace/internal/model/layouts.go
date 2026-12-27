package model

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/codemodify/blinux/workspace/internal/projects"
	"github.com/codemodify/blinux/workspace/layoutfile"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/termapi"
	disk "goframework.io/vfs-source-disk"
)

// errNoProjects is a model made without projects (in tests).
var errNoProjects = errors.New("projects are not kept here")

// Apply opens a layout in a new workspace, shown: its windows' sessions
// opened in order, each in its folder against base, a window's run line
// typed in its shell. folder is the project the workspace is for; "" for
// none. A window that does not open ends it there, with the windows
// opened so far kept.
func (thisRef *Model) Apply(ctx context.Context, file layoutfile.File, base, folder string) (wsapi.Workspace, error) {
	thisRef.lock.Lock()
	name := file.Name
	if name == "" {
		name = strconv.Itoa(len(thisRef.state.Workspaces) + 1)
	}
	chosen := file.Layout
	if chosen == "" {
		chosen = thisRef.newLayout()
	}
	id := newID("s")
	thisRef.state.Workspaces = append(thisRef.state.Workspaces,
		wsapi.Workspace{ID: id, Name: name, Layout: chosen, Folder: folder})
	thisRef.state.Current = id
	thisRef.changed()
	thisRef.lock.Unlock()

	home := ""
	if thisRef.options.Projects != nil {
		home = thisRef.options.Projects.Home()
	}
	var failed error
	opened := make([]string, len(file.Windows)) // window IDs, by the file's order
	for i, each := range file.Windows {
		openCtx, cancel := context.WithTimeout(ctx, timeout)
		windowID := newID("w")
		session, err := thisRef.openSession(openCtx, termapi.OpenRequest{Command: thisRef.wrap(each.Command, true, false),
			Folder: layoutfile.Folder(each.Folder, base, home), Name: each.Name, Env: thisRef.env(windowID)})
		cancel()
		if err != nil {
			failed = fmt.Errorf("terminald: %w", err)
			break
		}
		window := wsapi.Window{ID: windowID, Session: session.ID, Floating: each.Floating, Rect: each.Rect,
			Minimised: each.Minimised, Command: each.Command, Run: each.Run, Keep: len(each.Command) > 0}
		thisRef.lock.Lock()
		thisRef.pending[session.ID] = true
		workspace, err := thisRef.workspace(id)
		if err != nil { // closed meanwhile
			thisRef.lock.Unlock()
			thisRef.closeSession(ctx, session.ID)
			return wsapi.Workspace{}, err
		}
		workspace.Windows = append(workspace.Windows, window)
		opened[i] = window.ID
		thisRef.changed()
		thisRef.lock.Unlock()
		if each.Run != "" && len(each.Command) == 0 {
			writeCtx, cancel := context.WithTimeout(ctx, timeout)
			err := thisRef.options.Sessions.Write(writeCtx, termapi.Input{Session: session.ID, Data: []byte(each.Run + "\r")})
			cancel()
			if err != nil {
				thisRef.options.Errorf("typing in window %s: %v", window.ID, err)
			}
		}
	}

	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	workspace, err := thisRef.workspace(id)
	if err != nil {
		return wsapi.Workspace{}, err
	}
	if at := file.FocusIndex(); at >= 0 && opened[at] != "" {
		workspace.Focus = opened[at]
	}
	fixFocus(workspace)
	workspace.Zoomed = file.Zoom && workspace.Focus != ""
	thisRef.changed()
	return *workspace, failed
}

// Projects lists the projects.
func (thisRef *Model) Projects(ctx context.Context) ([]wsapi.Project, error) {
	if thisRef.options.Projects == nil {
		return nil, errNoProjects
	}
	thisRef.lock.Lock()
	open := map[string]string{}
	for _, workspace := range thisRef.state.Workspaces {
		if workspace.Folder != "" {
			open[workspace.Folder] = workspace.ID
		}
	}
	thisRef.lock.Unlock()
	return thisRef.options.Projects.List(ctx, open), nil
}

// OpenProject opens a project in a workspace of its own, or shows the one
// open for it.
func (thisRef *Model) OpenProject(ctx context.Context, request wsapi.OpenProject) (wsapi.Workspace, error) {
	store := thisRef.options.Projects
	if store == nil {
		return wsapi.Workspace{}, errNoProjects
	}
	folder := filepath.Clean(request.Folder)
	if !filepath.IsAbs(folder) {
		return wsapi.Workspace{}, fmt.Errorf("a project's folder is a full path, not %q", request.Folder)
	}
	thisRef.lock.Lock()
	for _, workspace := range thisRef.state.Workspaces {
		if workspace.Folder == folder {
			thisRef.state.Current = workspace.ID
			thisRef.changed()
			thisRef.lock.Unlock()
			return workspace, store.Opened(folder, projects.File{}, false)
		}
	}
	thisRef.lock.Unlock()
	if entry, err := disk.Open(folder); err != nil {
		return wsapi.Workspace{}, err
	} else {
		entry.Close()
	}
	file := projects.Read(folder)
	useFile := request.UseFile && file.There && file.Problem == nil
	if err := store.Opened(folder, file, useFile); err != nil {
		thisRef.options.Errorf("noting the project opened: %v", err)
	}
	layout := layoutfile.File{Windows: []layoutfile.Window{{}}}
	if useFile {
		layout = file.Layout
		if len(layout.Windows) == 0 {
			layout.Windows = []layoutfile.Window{{}}
		}
	}
	if layout.Name == "" {
		layout.Name = filepath.Base(folder)
	}
	return thisRef.Apply(ctx, layout, folder, folder)
}

// Layouts lists the user's saved layouts.
func (thisRef *Model) Layouts(context.Context) ([]string, error) {
	if thisRef.options.Projects == nil {
		return nil, errNoProjects
	}
	return thisRef.options.Projects.Layouts()
}

// SaveLayout writes a workspace's windows as a layout: the scratch window
// is left out, each window's folder is where its program started.
func (thisRef *Model) SaveLayout(_ context.Context, request wsapi.SaveLayout) (string, error) {
	store := thisRef.options.Projects
	if store == nil {
		return "", errNoProjects
	}
	thisRef.lock.Lock()
	workspace, err := thisRef.workspace(request.Workspace)
	if err != nil {
		thisRef.lock.Unlock()
		return "", err
	}
	base := store.Home()
	if request.ToProject {
		if workspace.Folder == "" {
			thisRef.lock.Unlock()
			return "", errors.New("this workspace was not opened for a project")
		}
		base = workspace.Folder
	}
	file := thisRef.layoutOf(*workspace, base, store.Home())
	name := request.Name
	if name == "" {
		name = workspace.Name
	}
	folder := workspace.Folder
	thisRef.lock.Unlock()
	if request.ToProject {
		return store.WriteProject(folder, file)
	}
	return store.WriteLayout(name, file)
}

// layoutOf is a workspace as a layout, with the lock held.
func (thisRef *Model) layoutOf(workspace wsapi.Workspace, base, home string) layoutfile.File {
	file := layoutfile.File{Name: workspace.Name, Layout: workspace.Layout, Zoom: workspace.Zoomed}
	names := map[string]int{}
	focus := -1
	for _, window := range workspace.Windows {
		if window.Scratch {
			continue
		}
		session := thisRef.sessions[window.Session]
		if window.ID == workspace.Focus {
			focus = len(file.Windows)
		}
		names[session.Name]++
		file.Windows = append(file.Windows, layoutfile.Window{Name: session.Name,
			Folder: layoutfile.Relative(session.Folder, base, home), Run: window.Run, Command: window.Command,
			Floating: window.Floating, Rect: window.Rect, Minimised: window.Minimised})
	}
	if focus >= 0 {
		if name := file.Windows[focus].Name; name != "" && names[name] == 1 {
			file.Focus = name
		} else {
			file.Focus = strconv.Itoa(focus + 1)
		}
	}
	return file
}

// LoadLayout opens a saved layout in a new workspace.
func (thisRef *Model) LoadLayout(ctx context.Context, name string) (wsapi.Workspace, error) {
	store := thisRef.options.Projects
	if store == nil {
		return wsapi.Workspace{}, errNoProjects
	}
	file, err := store.ReadLayout(name)
	if err != nil {
		return wsapi.Workspace{}, err
	}
	if file.Name == "" {
		file.Name = name
	}
	return thisRef.Apply(ctx, file, store.Home(), "")
}
