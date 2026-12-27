// Package atlogin is the workspace's start at login: a file, at-login, in
// its configuration folder, which packaging's profile script looks for on
// a text console.
package atlogin

import (
	"errors"
	"path/filepath"

	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
)

// Name is the file's name in the configuration folder.
const Name = "at-login"

// On tells whether the workspace starts at login.
func On(folder string) bool {
	_, err := disk.ReadFile(filepath.Join(folder, Name))
	return err == nil
}

// Set turns the start at login on or off.
func Set(folder string, on bool) error {
	path := filepath.Join(folder, Name)
	if on {
		return disk.WriteFile(path, []byte("on\n"), vfs.Mode(0o600))
	}
	if err := disk.Remove(path); err != nil && !errors.Is(err, vfs.ErrNotExist) {
		return err
	}
	return nil
}
