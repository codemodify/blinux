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
	if _, err := programs.SetActions(ctx, wsapi.Actions{Window: window.ID, Actions: []wsapi.Action{
		{ID: "new", Title: "New   mail\n"}, {ID: "next", Title: "Next"}}}); err != nil {
		t.Fatal(err)
	}
	state, _ := model.Get(ctx)
	got, _, _ := state.Window(window.ID)
	if len(got.Actions) != 2 || got.Actions[0].Title != "New mail" {
		t.Fatalf("%+v", got.Actions)
	}
	for _, bad := range [][]wsapi.Action{{{ID: "", Title: "x"}}, {{ID: "a", Title: " "}}, {{ID: "a", Title: "x"}, {ID: "a", Title: "y"}}} {
		if _, err := programs.SetActions(ctx, wsapi.Actions{Window: window.ID, Actions: bad}); err == nil {
			t.Errorf("%+v taken", bad)
		}
	}
	if _, err := programs.SetActions(ctx, wsapi.Actions{Window: "none", Actions: nil}); err == nil {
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

// TestTiles: a window's tile is set, replaced, checked, taken away, and
// goes with its window.
func TestTiles(t *testing.T) {
	model, _, _ := newModel(t, wsapi.State{})
	window, _ := model.Open(ctx, wsapi.Open{})
	other, _ := model.Open(ctx, wsapi.Open{})
	programs := model.Programs()
	tiles := func() []wsapi.Tile { state, _ := model.Get(ctx); return state.Tiles }
	if err := programs.SetTile(ctx, wsapi.Tile{Window: window.ID, Title: "Mail", Lines: []string{"3 new"}}); err != nil {
		t.Fatal(err)
	}
	if err := programs.SetTile(ctx, wsapi.Tile{Window: window.ID, Title: "Mail\n", Lines: []string{"4 new", strings.Repeat("x", 100)}}); err != nil {
		t.Fatal(err)
	}
	programs.SetTile(ctx, wsapi.Tile{Window: other.ID, Title: "Build"})
	got := tiles()
	if len(got) != 2 || got[0].Title != "Mail" || got[0].Lines[0] != "4 new" || len([]rune(got[0].Lines[1])) > longestLine {
		t.Fatalf("the tiles: %+v", got)
	}
	if err := programs.SetTile(ctx, wsapi.Tile{Window: window.ID, Title: "x", Lines: make([]string, mostLines+1)}); err == nil {
		t.Fatal("too many lines were taken")
	}
	if err := programs.SetTile(ctx, wsapi.Tile{Window: "nobody", Title: "x"}); err == nil {
		t.Fatal("a tile for no window was taken")
	}
	programs.SetTile(ctx, wsapi.Tile{Window: other.ID})
	if got := tiles(); len(got) != 1 || got[0].Window != window.ID {
		t.Fatalf("an empty title did not take the tile away: %+v", got)
	}
	model.Close(ctx, window.ID)
	if got := tiles(); len(got) != 0 {
		t.Fatalf("the closed window's tile is kept: %+v", got)
	}
}

// TestSettings: settings checked, kept once, applied to a new workspace.
func TestSettings(t *testing.T) {
	model, _, _ := newModel(t, wsapi.State{})
	var saved []wsapi.Settings
	model.options.SaveSettings = func(settings wsapi.Settings) error { saved = append(saved, settings); return nil }
	if err := model.SetSettings(ctx, wsapi.Settings{Layout: "spiral"}); err == nil {
		t.Fatal("an unknown layout was taken")
	}
	settings := wsapi.Settings{Layout: wsapi.Grid, HideClock: true, ProjectFolders: []string{" ~/src ", "", "~/src", "work"}}
	if err := model.SetSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	model.SetSettings(ctx, settings) // the same: not saved again
	if len(saved) != 1 || !slices.Equal(saved[0].ProjectFolders, []string{"~/src", "work"}) {
		t.Fatalf("saved %+v", saved)
	}
	workspace, _ := model.AddWorkspace(ctx, wsapi.NewWorkspace{})
	if workspace.Layout != wsapi.Grid {
		t.Fatalf("a new workspace's layout: %q", workspace.Layout)
	}
	// from the file, by hand: what does not hold is left out, nothing saved
	model.UseSettings(wsapi.Settings{Layout: "spiral", HideKeys: true})
	state, _ := model.Get(ctx)
	if state.Settings.Layout != "" || !state.Settings.HideKeys || len(saved) != 1 {
		t.Fatalf("used %+v; saved %d", state.Settings, len(saved))
	}
}

// TestStatus: a window's state is kept on it; starting to wait is a
// notice too, once; an unknown state is refused; none takes it away.
func TestStatus(t *testing.T) {
	model, _, _ := newModel(t, wsapi.State{})
	window, err := model.Open(ctx, wsapi.Open{})
	if err != nil {
		t.Fatal(err)
	}
	programs := model.Programs()
	if err := programs.SetStatus(ctx, wsapi.Status{Window: window.ID, State: "sleeping"}); err == nil {
		t.Fatal("an unknown state was taken")
	}
	for range 2 {
		if err := programs.SetStatus(ctx, wsapi.Status{Window: window.ID, State: wsapi.Waiting, Text: "approve the plan?"}); err != nil {
			t.Fatal(err)
		}
	}
	state, _ := model.Get(ctx)
	got := state.Workspaces[0].Windows[0]
	if got.State != wsapi.Waiting || got.StateText != "approve the plan?" || len(state.Notices) != 1 ||
		state.Notices[0].Text != "waiting: approve the plan?" || state.Notices[0].Level != wsapi.Warning {
		t.Fatalf("waiting: %+v, notices %+v", got, state.Notices)
	}
	if err := programs.SetStatus(ctx, wsapi.Status{Window: window.ID}); err != nil {
		t.Fatal(err)
	}
	state, _ = model.Get(ctx)
	if state.Workspaces[0].Windows[0].State != "" {
		t.Fatalf("not taken away: %+v", state.Workspaces[0].Windows[0])
	}
}
