// Package hooks runs the user's own programs as the desk changes: an
// executable file named after the event in the workspace's hooks folder
// (~/.config/terminal-workspace-environment/hooks/window-opened, …) is run
// with what happened in its environment. There are none until the user
// puts one there. They run one at a time, in the order of the events, each
// for at most a minute, the whole tree of what it started stopped then.
package hooks

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/codemodify/blinux/workspace/wsapi"
	process "goframework.io/system-process-all"
	spec "goframework.io/system-process-spec"
)

// The events, each a file's name in the hooks folder.
const (
	WindowOpened   = "window-opened"   // a window came: its ID, workspace and command
	WindowClosed   = "window-closed"   // a window went
	WindowState    = "window-state"    // a window's program said what it is doing
	WindowMarked   = "window-marked"   // a window not looked at was marked: activity, silence or bell
	WorkspaceShown = "workspace-shown" // another workspace is shown
	Locked         = "locked"          // the desk was locked
	Unlocked       = "unlocked"        // the desk was unlocked
)

// The environment a hook is given.
const (
	EnvEvent     = "WORKSPACE_EVENT"     // the event
	EnvWindow    = "WORKSPACE_WINDOW"    // the window's ID
	EnvWorkspace = "WORKSPACE_WORKSPACE" // the workspace's name
	EnvCommand   = "WORKSPACE_COMMAND"   // the window's command, its words joined by spaces
	EnvState     = "WORKSPACE_STATE"     // the window's state: working, waiting, done, failed, or none
	EnvText      = "WORKSPACE_TEXT"      // the words that came with the state
	EnvMark      = "WORKSPACE_MARK"      // the window's mark: activity, silence or bell
)

// Timeout bounds a hook's run.
const Timeout = time.Minute

// queued is how many events wait at most; past it they are dropped, said
// in the log: a hook stuck must not hold the desk.
const queued = 256

// Event is a change of the desk.
type Event struct {
	Name string
	Env  map[string]string
}

// Hooks runs the hooks of a folder.
type Hooks struct {
	folder string
	logf   func(string, ...any)
	log    io.Writer
	events chan Event
	done   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
}

// New runs the hooks in folder; logf tells what went wrong, and log takes
// the hooks' own output (nil: dropped).
func New(folder string, logf func(string, ...any), log io.Writer) *Hooks {
	ctx, cancel := context.WithCancel(context.Background())
	thisRef := &Hooks{folder: folder, logf: logf, log: log, events: make(chan Event, queued), done: make(chan struct{}),
		ctx: ctx, cancel: cancel}
	go thisRef.loop()
	return thisRef
}

// Changed takes the desk before and after a change, and runs the hooks of
// what happened. It never waits for a hook.
func (thisRef *Hooks) Changed(before, after wsapi.State) {
	for _, event := range Diff(before, after) {
		if !thisRef.has(event.Name) {
			continue
		}
		select {
		case thisRef.events <- event:
		default:
			thisRef.logf("hook %s not run: too many waiting", event.Name)
		}
	}
}

// Close stops the hook running, and runs no more.
func (thisRef *Hooks) Close() {
	thisRef.cancel()
	<-thisRef.done
}

// has tells whether the folder has the event's hook.
func (thisRef *Hooks) has(name string) bool {
	info, err := os.Stat(filepath.Join(thisRef.folder, name))
	return err == nil && info.Mode().IsRegular()
}

func (thisRef *Hooks) loop() {
	defer close(thisRef.done)
	for {
		select {
		case <-thisRef.ctx.Done():
			return
		case event := <-thisRef.events:
			thisRef.run(event)
		}
	}
}

// run runs a hook to its end, or for Timeout.
func (thisRef *Hooks) run(event Event) {
	env := map[string]string{EnvEvent: event.Name}
	for name, value := range event.Env {
		env[name] = value
	}
	program, err := process.Start(spec.Definition{Program: filepath.Join(thisRef.folder, event.Name), Dir: os.Getenv("HOME"),
		Environment: env, Stdout: thisRef.log})
	if err != nil {
		thisRef.logf("hook %s: %v", event.Name, err)
		return
	}
	ctx, cancel := context.WithTimeout(thisRef.ctx, Timeout)
	defer cancel()
	if err := program.Wait(ctx); err != nil {
		if ctx.Err() != nil {
			program.Kill()
			program.Wait(context.Background())
			thisRef.logf("hook %s: stopped after %v", event.Name, Timeout)
			return
		}
		thisRef.logf("hook %s: %v", event.Name, err)
	}
}

// Diff is what happened between two desks, in this order: windows gone,
// windows come, states told, the workspace shown, the lock.
func Diff(before, after wsapi.State) []Event {
	type placed struct {
		window    wsapi.Window
		workspace string
	}
	index := func(state wsapi.State) map[string]placed {
		all := map[string]placed{}
		for _, workspace := range state.Workspaces {
			for _, window := range workspace.Windows {
				all[window.ID] = placed{window, workspace.Name}
			}
		}
		return all
	}
	was, now := index(before), index(after)
	env := func(p placed) map[string]string {
		return map[string]string{EnvWindow: p.window.ID, EnvWorkspace: p.workspace, EnvCommand: strings.Join(p.window.Command, " ")}
	}
	var events []Event
	for _, id := range sortedKeys(was) {
		if _, ok := now[id]; !ok {
			events = append(events, Event{WindowClosed, env(was[id])})
		}
	}
	for _, id := range sortedKeys(now) {
		p := now[id]
		old, ok := was[id]
		if !ok {
			events = append(events, Event{WindowOpened, env(p)})
		}
		if p.window.State != old.window.State || p.window.StateText != old.window.StateText {
			if !ok && p.window.State == "" {
				continue
			}
			e := env(p)
			e[EnvState] = string(p.window.State)
			if e[EnvState] == "" {
				e[EnvState] = "none"
			}
			e[EnvText] = p.window.StateText
			events = append(events, Event{WindowState, e})
		}
		if p.window.Mark != "" && p.window.Mark != old.window.Mark {
			e := env(p)
			e[EnvMark] = string(p.window.Mark)
			events = append(events, Event{WindowMarked, e})
		}
	}
	if after.Current != before.Current && before.Current != "" {
		for _, workspace := range after.Workspaces {
			if workspace.ID == after.Current {
				events = append(events, Event{WorkspaceShown, map[string]string{EnvWorkspace: workspace.Name}})
			}
		}
	}
	if after.Locked != before.Locked {
		name := Unlocked
		if after.Locked {
			name = Locked
		}
		events = append(events, Event{name, nil})
	}
	return events
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
