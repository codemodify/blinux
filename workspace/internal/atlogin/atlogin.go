// Package atlogin is what a login on a text console starts: a file,
// at-login, in the workspace's configuration folder, which packaging's
// profile script reads. Missing: the plain shell; "on": the workspace on
// the text console; "console": the workspace on the graphics card
// (terminal-workspace-console), the text console's workspace where that
// cannot start.
package atlogin

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
)

// Name is the file's name in the configuration folder.
const Name = "at-login"

// What a login starts.
const (
	Off     = "off"
	On      = "on"
	Console = "console"
)

// Mode is what a login starts now: Off, On or Console.
func Mode(folder string) string {
	text, err := disk.ReadFile(filepath.Join(folder, Name))
	if err != nil {
		return Off
	}
	if strings.TrimSpace(string(text)) == Console {
		return Console
	}
	return On
}

// IsOn tells whether a login starts the workspace, either way.
func IsOn(folder string) bool { return Mode(folder) != Off }

// Set sets what a login starts.
func Set(folder, mode string) error {
	path := filepath.Join(folder, Name)
	switch mode {
	case On, Console:
		return disk.WriteFile(path, []byte(mode+"\n"), vfs.Mode(0o600))
	case Off:
		if err := disk.Remove(path); err != nil && !errors.Is(err, vfs.ErrNotExist) {
			return err
		}
		return nil
	}
	return fmt.Errorf("at login: on, console or off, not %q", mode)
}
