// Package open gives an interface the settings of this machine and its user.
package open

import (
	"context"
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

// Settings connects to the machine's settings and opens the user's own. ask is
// used when a change needs an administrator's password.
func Settings(ask Ask) (rpc.Service, error) {
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		state = filepath.Join(home, ".local/state")
	}
	state = filepath.Join(state, "system-config")
	own, err := engine.New(state, linux.User(linux.NewHost(state))...)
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
	return rpc.Both{Machine: machine, User: rpc.Local{Engine: own}}, nil
}
