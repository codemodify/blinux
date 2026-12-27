// Package wsprog is for a program that wants more of the Terminal Workspace
// than its window: its own actions in the workspace's command palette, a
// notice on the workspace's screen, a window opened beside its own. It is
// opt-in: outside the workspace FromEnv says so (ErrNotInWorkspace) and the
// program goes on as it does anywhere.
//
//	ws, err := wsprog.FromEnv("mail-tui", version)
//	if err == nil {
//		defer ws.Close()
//		ws.SetActions([]wsapi.Action{{ID: "new", Title: "New mail"}}, func(id string) { ... })
//		ws.Notify("3 new mails", wsapi.Info)
//	}
//
// It never starts the workspace's daemon: a program is only in a window
// while the daemon runs, and when the daemon is gone a while (restarted),
// the calls fail until it is back.
package wsprog

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/codemodify/blinux/workspace/wsapi"
	client "goframework.io/app-plugin/client"
)

// ErrNotInWorkspace is a program not run in a Terminal Workspace window.
var ErrNotInWorkspace = errors.New("not in a Terminal Workspace window")

// timeout bounds each call.
const timeout = 10 * time.Second

// Workspace is a program's line to the workspace it runs in.
type Workspace struct {
	window     string
	api        wsapi.Programs
	connection *client.Connection

	lock    sync.Mutex
	run     func(id string) // the program's, for its actions
	actions []wsapi.Action  // set again at each connection
	tile    *wsapi.Tile     // set again at each connection
	status  *wsapi.Status   // set again at each connection
	seen    int64           // the last choice seen, or counted when the actions were offered
}

// FromEnv connects to the workspace this program's window is in, named by
// its environment (wsapi.EnvAddress, wsapi.EnvWindow). name and version
// are the program's.
func FromEnv(name, version string) (*Workspace, error) {
	return Connect(os.Getenv(wsapi.EnvAddress), os.Getenv(wsapi.EnvWindow), name, version)
}

// Connect connects to the workspace at address, for the program of window.
func Connect(address, window, name, version string) (*Workspace, error) {
	if address == "" || window == "" {
		return nil, ErrNotInWorkspace
	}
	thisRef := &Workspace{window: window}
	ready := make(chan struct{})
	var once sync.Once
	connection, err := client.New(client.Options{Address: address, Name: name, Version: version, Reconnect: true,
		Connected: func(ctx context.Context, _ *client.Connection) {
			once.Do(func() { close(ready) })
			thisRef.lock.Lock()
			actions, tile, status := thisRef.actions, thisRef.tile, thisRef.status
			thisRef.lock.Unlock()
			if status != nil {
				go thisRef.call(func(ctx context.Context) error { return thisRef.api.SetStatus(ctx, *status) })
			}
			if tile != nil {
				go thisRef.call(func(ctx context.Context) error { return thisRef.api.SetTile(ctx, *tile) })
			}
			if actions != nil { // a daemon started again has forgotten them
				go thisRef.sendActions(actions)
			}
			<-ctx.Done()
		},
	}, client.OnState(wsapi.ChosenState, func(_ context.Context, chosen wsapi.Chosen) { thisRef.chosen(chosen) }))
	if err != nil {
		return nil, err
	}
	thisRef.connection = connection
	thisRef.api = wsapi.NewPrograms(connection)
	connection.Start()
	select { // the first calls made at once then reach the daemon
	case <-ready:
	case <-time.After(firstWait):
	}
	return thisRef, nil
}

// firstWait bounds Connect's wait for its first connection.
const firstWait = 3 * time.Second

// Window is this program's window.
func (thisRef *Workspace) Window() string { return thisRef.window }

// chosen runs the program's action when the choice is new and its own.
func (thisRef *Workspace) chosen(chosen wsapi.Chosen) {
	thisRef.lock.Lock()
	fresh := chosen.Count > thisRef.seen
	thisRef.seen = max(thisRef.seen, chosen.Count)
	run := thisRef.run
	thisRef.lock.Unlock()
	if !fresh || chosen.Window != thisRef.window || run == nil {
		return
	}
	run(chosen.Action)
}

func (thisRef *Workspace) call(work func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return work(ctx)
}

// SetActions offers actions in the workspace's command palette, in place
// of those offered before; run is called with an action's ID when it is
// chosen, on the connection's goroutine. None takes them away.
func (thisRef *Workspace) SetActions(actions []wsapi.Action, run func(id string)) error {
	thisRef.lock.Lock()
	thisRef.actions = append([]wsapi.Action{}, actions...)
	thisRef.run = run
	thisRef.lock.Unlock()
	err := thisRef.sendActions(actions)
	if errors.Is(err, client.ErrNotSent) {
		return nil // sent at the next connection
	}
	return err
}

// sendActions offers the actions; the choices counted so far are not this
// program's (chosen before it offered them).
func (thisRef *Workspace) sendActions(actions []wsapi.Action) error {
	return thisRef.call(func(ctx context.Context) error {
		count, err := thisRef.api.SetActions(ctx, wsapi.Actions{Window: thisRef.window, Actions: actions})
		if err == nil {
			thisRef.lock.Lock()
			thisRef.seen = max(thisRef.seen, count)
			thisRef.lock.Unlock()
		}
		return err
	})
}

// Notify shows a notice on the workspace's screen.
func (thisRef *Workspace) Notify(text string, level wsapi.Level) error {
	return thisRef.call(func(ctx context.Context) error {
		return thisRef.api.Notify(ctx, wsapi.Notice{Window: thisRef.window, Text: text, Level: level})
	})
}

// OpenBeside opens a program in a window beside this one; no command
// opens the user's shell. folder "" is the home folder.
func (thisRef *Workspace) OpenBeside(command []string, folder, name string) error {
	return thisRef.call(func(ctx context.Context) error {
		_, err := thisRef.api.OpenBeside(ctx, wsapi.OpenBeside{Window: thisRef.window, Command: command,
			Folder: folder, Name: name})
		return err
	})
}

// Close ends the line; the program's actions stay offered until its window
// closes.
func (thisRef *Workspace) Close() error { return thisRef.connection.Close() }

// SetTile sets this program's tile on the workspace's home screen: a title
// and at most 6 short lines; an empty title takes it away.
func (thisRef *Workspace) SetTile(title string, lines []string) error {
	tile := wsapi.Tile{Window: thisRef.window, Title: title, Lines: append([]string{}, lines...)}
	thisRef.lock.Lock()
	thisRef.tile = &tile
	thisRef.lock.Unlock()
	err := thisRef.call(func(ctx context.Context) error { return thisRef.api.SetTile(ctx, tile) })
	if errors.Is(err, client.ErrNotSent) {
		return nil // sent at the next connection
	}
	return err
}

// SetStatus says what this program is doing (wsapi.Working, Waiting for
// the person, Done, Failed), marked on the workspace's taskbar, with a
// few words; no state takes it away.
func (thisRef *Workspace) SetStatus(state wsapi.WindowState, text string) error {
	status := wsapi.Status{Window: thisRef.window, State: state, Text: text}
	thisRef.lock.Lock()
	thisRef.status = &status
	thisRef.lock.Unlock()
	err := thisRef.call(func(ctx context.Context) error { return thisRef.api.SetStatus(ctx, status) })
	if errors.Is(err, client.ErrNotSent) {
		return nil // sent at the next connection
	}
	return err
}
