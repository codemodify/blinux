package model

import (
	"slices"
	"strings"
	"testing"

	"github.com/codemodify/blinux/workspace/wsapi"
)

func TestPrograms(t *testing.T) {
	model, terminald, _ := newModel(t, wsapi.State{})
	var chosen []wsapi.Chosen
	model.options.Address = "unix:///run/ws.sock"
	model.options.Chosen = func(c wsapi.Chosen) { chosen = append(chosen, c) }
	window, err := model.Open(ctx, wsapi.Open{})
	if err != nil {
		t.Fatal(err)
	}
	if env := terminald.env[window.Session]; !slices.Equal(env, []string{"TERMINAL_WORKSPACE=unix:///run/ws.sock",
		"TERMINAL_WORKSPACE_WINDOW=" + window.ID}) {
		t.Fatalf("the program's environment: %q", env)
	}
	programs := model.Programs()

	// actions: set, checked, chosen
	if err := programs.SetActions(ctx, wsapi.Actions{Window: window.ID, Actions: []wsapi.Action{
		{ID: "new", Title: "New   mail\n"}, {ID: "next", Title: "Next"}}}); err != nil {
		t.Fatal(err)
	}
	state, _ := model.Get(ctx)
	got, _, _ := state.Window(window.ID)
	if len(got.Actions) != 2 || got.Actions[0].Title != "New mail" {
		t.Fatalf("%+v", got.Actions)
	}
	for _, bad := range [][]wsapi.Action{{{ID: "", Title: "x"}}, {{ID: "a", Title: " "}}, {{ID: "a", Title: "x"}, {ID: "a", Title: "y"}}} {
		if err := programs.SetActions(ctx, wsapi.Actions{Window: window.ID, Actions: bad}); err == nil {
			t.Errorf("%+v taken", bad)
		}
	}
	if err := programs.SetActions(ctx, wsapi.Actions{Window: "none", Actions: nil}); err == nil {
		t.Error("a window that is not there")
	}
	if err := model.Choose(ctx, wsapi.Choice{Window: window.ID, Action: "next"}); err != nil {
		t.Fatal(err)
	}
	model.Choose(ctx, wsapi.Choice{Window: window.ID, Action: "new"})
	if err := model.Choose(ctx, wsapi.Choice{Window: window.ID, Action: "gone"}); err == nil {
		t.Error("an action not offered was chosen")
	}
	if len(chosen) != 2 || chosen[0] != (wsapi.Chosen{Window: window.ID, Action: "next", Count: 1}) || chosen[1].Count != 2 {
		t.Fatalf("chosen %+v", chosen)
	}

	// notices: kept, the oldest going past the bound, IDs rising after a restart
	if err := programs.Notify(ctx, wsapi.Notice{Window: window.ID, Text: "  built\n"}); err != nil {
		t.Fatal(err)
	}
	if err := programs.Notify(ctx, wsapi.Notice{Window: window.ID, Text: "x", Level: "loud"}); err == nil {
		t.Error("an unknown level taken")
	}
	if err := programs.Notify(ctx, wsapi.Notice{Window: window.ID, Text: strings.Repeat("a", 1000), Level: wsapi.Failure}); err != nil {
		t.Fatal(err)
	}
	state, _ = model.Get(ctx)
	if len(state.Notices) != 2 || state.Notices[0].Text != "built" || state.Notices[0].Level != wsapi.Info ||
		len([]rune(state.Notices[1].Text)) != longestText || state.Notices[1].ID != 2 {
		t.Fatalf("%+v", state.Notices)
	}
	for range mostNotices {
		programs.Notify(ctx, wsapi.Notice{Window: window.ID, Text: "more"})
	}
	state, _ = model.Get(ctx)
	if len(state.Notices) != mostNotices || state.Notices[len(state.Notices)-1].ID != 2+mostNotices {
		t.Fatalf("%d notices, the last %d", len(state.Notices), state.Notices[len(state.Notices)-1].ID)
	}
	again, _, _ := newModel(t, state)
	again.Programs().Notify(ctx, wsapi.Notice{Window: window.ID, Text: "after"})
	if after, _ := again.Get(ctx); after.Notices[len(after.Notices)-1].ID != 3+mostNotices {
		t.Fatal("the notices' IDs started again")
	}

	// a window beside: on the asking window's workspace, focused
	model.AddWorkspace(ctx, wsapi.NewWorkspace{})
	beside, err := programs.OpenBeside(ctx, wsapi.OpenBeside{Window: window.ID, Command: []string{"vim", "x.go"}})
	if err != nil {
		t.Fatal(err)
	}
	state, _ = model.Get(ctx)
	_, workspace, _ := state.Window(beside.ID)
	_, first, _ := state.Window(window.ID)
	if workspace.ID != first.ID || workspace.Focus != beside.ID || state.Current != first.ID {
		t.Fatalf("%+v", state)
	}
}
