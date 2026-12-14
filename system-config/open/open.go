// Package open gives an interface the settings of this machine and its user.
package open

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/internal/linux"
	"github.com/codemodify/baselinelinux/system-config/internal/polkit"
	"github.com/codemodify/baselinelinux/system-config/rpc"
)

// Ask shows a question for a password; ok is false when the person gives up.
type Ask = polkit.Ask

// stateDir is where the record of the user's own changes goes. Root's home may be
// on a read-only system.
func stateDir() (string, error) {
	if os.Geteuid() == 0 {
		return "/var/lib/system-config/root", nil
	}
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		state = filepath.Join(home, ".local/state")
	}
	return filepath.Join(state, "system-config"), nil
}

// Settings connects to the machine's settings and opens the user's own. ask is
// used when a change needs an administrator's password.
func Settings(ask Ask) (rpc.Service, error) {
	own, err := user()
	if err != nil {
		return nil, err
	}
	machine := rpc.Remote{Path: rpc.Socket}
	if os.Geteuid() != 0 {
		var mu sync.Mutex
		registered := false
		machine.Prepare = func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			if registered {
				return nil
			}
			// It lives as long as the program, like the approval it obtains.
			_, err := polkit.Register(context.Background(), ask)
			registered = err == nil
			return err
		}
	}
	return rpc.Both{Machine: machine, User: own}, nil
}

// user is the user's settings service. Where none runs, as for root or before a
// login, this process does the work.
func user() (rpc.Service, error) {
	if path := rpc.UserSocket(); path != "" && os.Geteuid() != 0 {
		if c, err := net.Dial("unix", path); err == nil {
			c.Close()
			return rpc.Remote{Path: path}, nil
		}
	}
	e, err := UserEngine()
	if err != nil {
		return nil, err
	}
	return rpc.Local{Engine: e}, nil
}

// UserEngine changes the settings of this process's user.
func UserEngine() (*engine.Engine, error) {
	state, err := stateDir()
	if err != nil {
		return nil, err
	}
	return engine.New(state, linux.User(linux.NewHost(state))...)
}
