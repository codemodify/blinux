package main

import (
	"context"
	"errors"
	"os/user"
	"sync"
	"time"

	"github.com/codemodify/blinux/display/pam"
	"github.com/codemodify/blinux/workspace/internal/screen"
	"github.com/codemodify/blinux/workspace/internal/wslink"
	"github.com/codemodify/blinux/workspace/wsapi"
	client "goframework.io/app-plugin/client"
)

// pamService is the lock's file in pam.d, which packaging installs.
const pamService = wsapi.Name

// withLock gives the screen the lock's password check, for the person
// logged in.
func withLock(options screen.Options) screen.Options {
	me, err := user.Current()
	if err != nil {
		return options // no lock with no name to check
	}
	options.Who = me.Username
	options.CheckPassword = func(password []byte) (string, error) {
		return pam.Check(pamService, me.Username, password, nil)
	}
	options.CanLock = func() error { return pam.Usable(pamService) }
	return options
}

// lockNow locks the desk from outside it (--lock): every screen of it
// shows the lock, and one opened later does too. Never where the password
// could not be checked.
func lockNow() error {
	if err := pam.Usable(pamService); err != nil {
		return err
	}
	address, err := wslink.DefaultAddress()
	if err != nil {
		return err
	}
	connected := make(chan struct{})
	var once sync.Once
	connection, err := client.New(client.Options{Address: address, Name: wsapi.Name, Version: Version,
		Connected: func(ctx context.Context, _ *client.Connection) {
			once.Do(func() { close(connected) })
			<-ctx.Done()
		}})
	if err != nil {
		return err
	}
	defer connection.Close()
	connection.Start()
	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		return errors.New("the workspace's daemon does not answer: no desk to lock")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return wsapi.NewWorkspaces(connection).Lock(ctx, true)
}
