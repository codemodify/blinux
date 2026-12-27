package main

import (
	"context"
	"os/user"
	"time"

	"github.com/codemodify/blinux/display/pam"
	"github.com/codemodify/blinux/workspace/internal/screen"
	"github.com/codemodify/blinux/workspace/wsapi"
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
	connection, err := connect()
	if err != nil {
		return err
	}
	defer connection.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return wsapi.NewWorkspaces(connection).Lock(ctx, true)
}
