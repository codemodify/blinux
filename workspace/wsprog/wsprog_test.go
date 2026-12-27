package wsprog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/codemodify/blinux/workspace/internal/faketerm"
	"github.com/codemodify/blinux/workspace/internal/model"
	"github.com/codemodify/blinux/workspace/wsapi"
	app "goframework.io/app-as-service-w-plugins"
	"goframework.io/app-spec/protocol"
	logspec "goframework.io/logging-spec"
)

// serve serves a desk as the daemon does, on a socket in a new folder.
func serve(t *testing.T) (*model.Model, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "wsprog") // short: a socket's path is bounded
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	address := "unix://" + filepath.Join(dir, "ws.sock")
	var clients *app.Clients
	desk := model.New(model.Options{Sessions: faketerm.New(), Address: address,
		Chosen: func(chosen wsapi.Chosen) {
			if clients != nil {
				clients.SetState(wsapi.ChosenState, chosen)
			}
		}})
	clients = app.NewClients(app.ClientsConfig{Listen: []string{address}, LocalSockets: true},
		app.Implement[wsapi.Workspaces](desk, wsapi.Version), app.Implement[wsapi.Programs](desk.Programs(), wsapi.Version))
	clients.SetState(wsapi.ChosenState, wsapi.Chosen{})
	if err := clients.Start(context.Background(), protocol.Info{Name: "test", Version: "1"}, logspec.Discard); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clients.Stop(context.Background()) })
	return desk, address
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("waited for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAProgramInAWindow(t *testing.T) {
	ctx := context.Background()
	desk, address := serve(t)
	window, err := desk.Open(ctx, wsapi.Open{})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := desk.Open(ctx, wsapi.Open{})
	ws, err := Connect(address, window.ID, "test-program", "1")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ran := make(chan string, 4)
	if err := ws.SetActions([]wsapi.Action{{ID: "hello", Title: "Say hello"}}, func(id string) { ran <- id }); err != nil {
		t.Fatal(err)
	}
	state, _ := desk.Get(ctx)
	if got, _, _ := state.Window(window.ID); len(got.Actions) != 1 {
		t.Fatalf("the actions did not arrive: %+v", got)
	}
	// another window's choice is not this program's
	desk.Programs().SetActions(ctx, wsapi.Actions{Window: other.ID, Actions: []wsapi.Action{{ID: "hello", Title: "x"}}})
	desk.Choose(ctx, wsapi.Choice{Window: other.ID, Action: "hello"})
	desk.Choose(ctx, wsapi.Choice{Window: window.ID, Action: "hello"})
	select {
	case id := <-ran:
		if id != "hello" {
			t.Fatalf("ran %q", id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the action chosen did not reach the program")
	}
	select {
	case id := <-ran:
		t.Fatalf("ran again: %q", id)
	case <-time.After(300 * time.Millisecond):
	}
	if err := ws.Notify("done", wsapi.Success); err != nil {
		t.Fatal(err)
	}
	if err := ws.OpenBeside([]string{"htop"}, "", "top"); err != nil {
		t.Fatal(err)
	}
	if err := ws.SetTile("Mail", []string{"3 new"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the notice, the tile and the window beside", func() bool {
		state, _ := desk.Get(ctx)
		workspace, _ := state.Workspace(state.Current)
		return len(state.Notices) == 1 && state.Notices[0].Text == "done" && len(workspace.Windows) == 3 &&
			len(state.Tiles) == 1 && state.Tiles[0].Window == window.ID && state.Tiles[0].Lines[0] == "3 new"
	})
}

func TestNotInAWorkspace(t *testing.T) {
	t.Setenv(wsapi.EnvAddress, "")
	t.Setenv(wsapi.EnvWindow, "")
	if _, err := FromEnv("p", "1"); !errors.Is(err, ErrNotInWorkspace) {
		t.Fatalf("%v", err)
	}
}
