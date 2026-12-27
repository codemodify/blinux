package main

import (
	"context"
	"strings"
	"testing"

	"github.com/codemodify/blinux/workspace/internal/faketerm"
	"github.com/codemodify/blinux/workspace/internal/model"
)

// TestDo: --do's actions on a desk.
func TestDo(t *testing.T) {
	ctx := context.Background()
	terminald := faketerm.New()
	desk := model.New(model.Options{Sessions: terminald})
	terminald.Changed = desk.SetSessions
	run := func(args ...string) string {
		t.Helper()
		var out strings.Builder
		if err := do(ctx, desk, args, &out); err != nil {
			t.Fatalf("--do %v: %v", args, err)
		}
		return strings.TrimSpace(out.String())
	}
	first := run("open")
	second := run("open", "htop", "-d", "5")
	listed := run("list")
	if !strings.Contains(listed, first) || !strings.Contains(listed, "htop -d 5") || !strings.Contains(listed, "(shell)") ||
		!strings.Contains(listed, "1 (shown)") {
		t.Fatalf("list:\n%s", listed)
	}
	run("focus", first[:6])
	state, _ := desk.Get(ctx)
	if state.Workspaces[0].Focus != first {
		t.Fatal("not focused")
	}
	run("minimise", second)
	run("new", "work")
	run("show", "1")
	if state, _ = desk.Get(ctx); state.Current != state.Workspaces[0].ID || len(state.Workspaces) != 2 || state.Workspaces[1].Name != "work" {
		t.Fatalf("workspaces %+v", state.Workspaces)
	}
	run("close", second)
	if state, _ = desk.Get(ctx); len(state.Workspaces[0].Windows) != 1 {
		t.Fatalf("closed? %+v", state.Workspaces[0].Windows)
	}
	for _, args := range [][]string{{}, {"jump"}, {"focus"}, {"focus", "nothing"}, {"show", "9"}, {"project", "none"}} {
		if err := do(ctx, desk, args, &strings.Builder{}); err == nil {
			t.Errorf("--do %v: no error", args)
		}
	}
}
