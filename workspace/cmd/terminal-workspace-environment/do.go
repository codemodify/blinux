package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/codemodify/blinux/workspace/internal/wslink"
	"github.com/codemodify/blinux/workspace/wsapi"
	client "goframework.io/app-plugin/client"
)

// The workspace's actions from a shell or a script (--do), for the desk as
// it runs: every screen of it follows. The daemon is not started for them:
// with no desk there is nothing to act on.

// doHelp is --do's words.
const doHelp = `--do ACTION [ARGUMENTS]: act on the workspace's desk
  list                 the workspaces and their windows
  open [COMMAND...]    open a window (the shell with no command) in the workspace shown
  focus WINDOW         show and focus a window (its ID, or the start of it)
  close WINDOW         close a window; its program ends
  minimise WINDOW      minimise a window, or bring it back
  watch WINDOW [activity|silence|none]  mark the window, not looked at, when that happens
  show WORKSPACE       show a workspace (its name or ID)
  new [NAME]           add a workspace
  layout NAME          open a saved layout in a new workspace
  project NAME         open a project (its own windows when you said yes to its file)
`

// connect connects to the user's workspace daemon, failing when it does
// not answer.
func connect() (*client.Connection, error) {
	address, err := wslink.DefaultAddress()
	if err != nil {
		return nil, err
	}
	connected := make(chan struct{})
	var once sync.Once
	connection, err := client.New(client.Options{Address: address, Name: wsapi.Name, Version: Version,
		Connected: func(ctx context.Context, _ *client.Connection) {
			once.Do(func() { close(connected) })
			<-ctx.Done()
		}})
	if err != nil {
		return nil, err
	}
	connection.Start()
	select {
	case <-connected:
		return connection, nil
	case <-time.After(5 * time.Second):
		connection.Close()
		return nil, errors.New("the workspace's daemon does not answer: no desk to act on")
	}
}

// doNow runs --do's action against the user's daemon.
func doNow(args []string, out io.Writer) error {
	connection, err := connect()
	if err != nil {
		return err
	}
	defer connection.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return do(ctx, wsapi.NewWorkspaces(connection), args, out)
}

// do runs an action of --do.
func do(ctx context.Context, api wsapi.Workspaces, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("--do needs an action:\n" + doHelp)
	}
	action, rest := args[0], args[1:]
	one := func() (string, error) {
		if len(rest) != 1 {
			return "", fmt.Errorf("--do %s takes one argument", action)
		}
		return rest[0], nil
	}
	state, err := api.Get(ctx)
	if err != nil {
		return err
	}
	switch action {
	case "list":
		return list(state, out)
	case "open":
		window, err := api.Open(ctx, wsapi.Open{Command: rest})
		if err == nil {
			fmt.Fprintln(out, window.ID)
		}
		return err
	case "focus", "close", "minimise":
		name, err := one()
		if err != nil {
			return err
		}
		window, err := findWindow(state, name)
		if err != nil {
			return err
		}
		switch action {
		case "focus":
			return api.Focus(ctx, window.ID)
		case "close":
			return api.Close(ctx, window.ID)
		}
		return api.Minimise(ctx, wsapi.Minimise{Window: window.ID, Minimised: !window.Minimised})
	case "watch":
		if len(rest) != 2 && len(rest) != 1 {
			return errors.New("--do watch takes a window, and activity, silence or none")
		}
		window, err := findWindow(state, rest[0])
		if err != nil {
			return err
		}
		watch := wsapi.Activity
		if len(rest) == 2 {
			watch = wsapi.Watch(rest[1])
		}
		if watch == "none" {
			watch = ""
		}
		return api.Watch(ctx, wsapi.Watching{Window: window.ID, Watch: watch})
	case "show":
		name, err := one()
		if err != nil {
			return err
		}
		for _, workspace := range state.Workspaces {
			if workspace.ID == name || workspace.Name == name {
				return api.Show(ctx, workspace.ID)
			}
		}
		return fmt.Errorf("no workspace %q", name)
	case "new":
		workspace, err := api.AddWorkspace(ctx, wsapi.NewWorkspace{Name: strings.Join(rest, " ")})
		if err == nil {
			fmt.Fprintln(out, workspace.ID)
		}
		return err
	case "layout":
		name, err := one()
		if err != nil {
			return err
		}
		_, err = api.LoadLayout(ctx, name)
		return err
	case "project":
		name, err := one()
		if err != nil {
			return err
		}
		projects, err := api.Projects(ctx)
		if err != nil {
			return err
		}
		for _, project := range projects {
			if project.Name == name || project.Folder == name {
				_, err := api.OpenProject(ctx, wsapi.OpenProject{Folder: project.Folder, UseFile: project.HasFile && project.Trusted})
				return err
			}
		}
		return fmt.Errorf("no project %q", name)
	}
	return fmt.Errorf("no action %q:\n%s", action, doHelp)
}

// list writes the workspaces and their windows, one window a line.
func list(state wsapi.State, out io.Writer) error {
	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "WORKSPACE\tWINDOW\tSTATE\tCOMMAND")
	for _, workspace := range state.Workspaces {
		name := workspace.Name
		if workspace.ID == state.Current {
			name += " (shown)"
		}
		if len(workspace.Windows) == 0 {
			fmt.Fprintf(table, "%s\t-\t\t\n", name)
		}
		for _, window := range workspace.Windows {
			marks := []string{}
			if window.ID == workspace.Focus {
				marks = append(marks, "focused")
			}
			if window.Minimised {
				marks = append(marks, "minimised")
			}
			if window.State != "" {
				marks = append(marks, string(window.State))
			}
			if window.Watch != "" {
				marks = append(marks, "watched:"+string(window.Watch))
			}
			if window.Mark != "" {
				marks = append(marks, "marked:"+string(window.Mark))
			}
			command := strings.Join(window.Command, " ")
			if command == "" {
				command = "(shell)"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", name, window.ID, strings.Join(marks, ","), command)
		}
	}
	return table.Flush()
}

// findWindow is the window of this ID, or the one whose ID starts so.
func findWindow(state wsapi.State, name string) (wsapi.Window, error) {
	var found []wsapi.Window
	for _, workspace := range state.Workspaces {
		for _, window := range workspace.Windows {
			if window.ID == name {
				return window, nil
			}
			if name != "" && strings.HasPrefix(window.ID, name) {
				found = append(found, window)
			}
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return wsapi.Window{}, fmt.Errorf("no window %q (--do list lists them)", name)
	}
	return wsapi.Window{}, fmt.Errorf("%d windows start with %q", len(found), name)
}
