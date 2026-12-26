// Package wslink is a screen's connection to terminal-workspace-environmentd:
// the daemon started when it does not answer (the user's service first),
// the connection made again whenever it goes, the desk as it changes.
package wslink

import (
	"context"
	"path/filepath"
	"time"

	"github.com/codemodify/blinux/workspace/wsapi"
	client "goframework.io/app-plugin/client"
	"goframework.io/app-plugin/client/ensure"
	"goframework.io/app-plugin/client/ensure/userservice"
	disk "goframework.io/vfs-source-disk"
)

// SocketAddress is the daemon's Unix socket in runtime, the user's runtime
// folder.
func SocketAddress(runtime string) string {
	folder, err := disk.SocketFolder(runtime, len(wsapi.SocketName))
	if err != nil {
		folder = runtime
	}
	return "unix://" + filepath.ToSlash(filepath.Join(folder, wsapi.SocketName))
}

// DefaultAddress is the daemon's socket for this user.
func DefaultAddress() (string, error) {
	places, err := disk.UserPlaces(wsapi.Name)
	if err != nil {
		return "", err
	}
	return SocketAddress(places.Runtime), nil
}

// Options are a link's settings.
type Options struct {
	// Name and Version are the screen's.
	Name, Version string
	// Address is the daemon's; "": DefaultAddress.
	Address string
	// State is called with the desk at each connection and each change,
	// on the link's goroutine.
	State func(wsapi.State)
	// Connected is called as the connection comes (true) and goes.
	Connected func(bool)
	// Program is the daemon's program, for tests; "": next to this
	// program, else on PATH.
	Program string
	// Env is the daemon's environment when it is started, for tests.
	Env []string
}

// Link is a screen's connection to the daemon.
type Link struct {
	// API is the daemon's: its calls fail while the connection is away.
	API        wsapi.Workspaces
	connection *client.Connection
}

// Start connects in the background, starting the daemon when it does not
// answer, and returns at once.
func Start(options Options) (*Link, error) {
	if options.Address == "" {
		address, err := DefaultAddress()
		if err != nil {
			return nil, err
		}
		options.Address = address
	}
	daemon := ensure.Options{Name: wsapi.Daemon, Address: options.Address, Program: options.Program, Env: options.Env,
		Timeout: 20 * time.Second}
	if options.Program == "" {
		daemon.Service = userservice.Starter(wsapi.Daemon)
		if places, err := disk.UserPlaces(wsapi.Name); err == nil {
			daemon.Logs = places.Logs
		}
	}
	connection, err := client.New(client.Options{
		Address: options.Address, Name: options.Name, Version: options.Version, Reconnect: true,
		BeforeDial: ensure.BeforeDial(daemon), BeforeFirstDial: true,
		Connected: func(ctx context.Context, _ *client.Connection) {
			if options.Connected != nil {
				options.Connected(true)
				defer options.Connected(false)
			}
			<-ctx.Done()
		},
	}, client.OnState(wsapi.WorkspacesState, func(_ context.Context, state wsapi.State) {
		if options.State != nil {
			options.State(state)
		}
	}))
	if err != nil {
		return nil, err
	}
	connection.Start()
	return &Link{API: wsapi.NewWorkspaces(connection), connection: connection}, nil
}

// Close ends the connection; the daemon and the sessions go on.
func (thisRef *Link) Close() error { return thisRef.connection.Close() }
