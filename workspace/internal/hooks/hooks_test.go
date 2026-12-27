package hooks

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/codemodify/blinux/workspace/wsapi"
)

func desk(locked bool, current string, windows ...wsapi.Window) wsapi.State {
	return wsapi.State{Current: current, Locked: locked, Workspaces: []wsapi.Workspace{
		{ID: "s1", Name: "1", Windows: windows}, {ID: "s2", Name: "work"}}}
}

// TestDiff: what happened between two desks.
func TestDiff(t *testing.T) {
	a := wsapi.Window{ID: "a", Command: []string{"htop", "-d", "5"}}
	b := wsapi.Window{ID: "b"}
	waiting := b
	waiting.State, waiting.StateText = wsapi.Waiting, "approve"
	names := func(events []Event) string {
		var list []string
		for _, event := range events {
			list = append(list, event.Name)
		}
		return strings.Join(list, " ")
	}
	if got := names(Diff(desk(false, "s1", a), desk(false, "s1", a))); got != "" {
		t.Fatalf("no change: %q", got)
	}
	if got := names(Diff(desk(false, "s1", a), desk(false, "s1", a, b))); got != WindowOpened {
		t.Fatalf("opened: %q", got)
	}
	events := Diff(desk(false, "s1", a, b), desk(true, "s2", waiting))
	if got := names(events); got != "window-closed window-state workspace-shown locked" {
		t.Fatalf("several: %q", got)
	}
	if events[0].Env[EnvCommand] != "htop -d 5" || events[1].Env[EnvState] != "waiting" || events[1].Env[EnvText] != "approve" ||
		events[2].Env[EnvWorkspace] != "work" {
		t.Fatalf("their words: %+v", events)
	}
	if got := names(Diff(desk(true, "s1", waiting), desk(false, "s1", b))); got != "window-state unlocked" {
		t.Fatalf("back: %q", got)
	}
	belled := a
	belled.Mark = wsapi.MarkBell
	if events := Diff(desk(false, "s1", a), desk(false, "s1", belled)); names(events) != WindowMarked || events[0].Env[EnvMark] != "bell" {
		t.Fatalf("marked: %+v", events)
	}
	if got := names(Diff(desk(false, "s1", belled), desk(false, "s1", a))); got != "" {
		t.Fatalf("the mark taken away: %q", got)
	}
	if got := names(Diff(wsapi.State{}, desk(false, "s1", a))); got != WindowOpened {
		t.Fatalf("first desk: %q", got)
	}
}

// TestRun: a hook in the folder runs with the event's words; one missing
// is not run.
func TestRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hooks here are shell scripts")
	}
	folder := t.TempDir()
	out := filepath.Join(folder, "out")
	os.WriteFile(filepath.Join(folder, WindowOpened), []byte("#!/bin/sh\necho \"$WORKSPACE_EVENT $WORKSPACE_WINDOW $WORKSPACE_COMMAND\" >> "+out+"\n"), 0o755)
	var said []string
	h := New(folder, func(format string, args ...any) { said = append(said, format) }, nil)
	h.Changed(desk(false, "s1"), desk(true, "s2", wsapi.Window{ID: "a", Command: []string{"ls", "-l"}}))
	deadline := time.Now().Add(10 * time.Second)
	for {
		text, _ := os.ReadFile(out)
		if string(text) == "window-opened a ls -l\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the hook wrote %q", text)
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.Close()
	if len(said) != 0 {
		t.Fatalf("logged %q", said)
	}
}
