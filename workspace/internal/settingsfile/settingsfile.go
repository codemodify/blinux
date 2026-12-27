// Package settingsfile follows the workspace's settings' file
// (wsapi.SettingsFile in its configuration folder): read now and again at
// each change, made by the daemon or by hand; a file gone or broken is the
// defaults. The daemon follows it, and so does the console (its text size).
package settingsfile

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/codemodify/blinux/workspace/wsapi"
	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
	watch "goframework.io/vfs-watch"
)

// Follow gives use the settings now, and again after each change until ctx
// ends; errorf is told what could not be read.
func Follow(ctx context.Context, folder string, use func(wsapi.Settings), errorf func(string, ...any)) error {
	path := filepath.Join(folder, wsapi.SettingsFile)
	load := func() {
		var settings wsapi.Settings
		text, err := disk.ReadFile(path)
		switch {
		case errors.Is(err, vfs.ErrNotExist):
		case err != nil:
			errorf("the settings: %v", err)
			return
		default:
			if err := json.Unmarshal(text, &settings); err != nil {
				errorf("the settings in %s: %v (the defaults are used)", path, err)
				settings = wsapi.Settings{}
			}
		}
		use(settings)
	}
	load()
	if err := disk.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	fsys, err := disk.Open(folder)
	if err != nil {
		return err
	}
	watcher, err := watch.Start(ctx, fsys, ".", watch.Only(wsapi.SettingsFile))
	if err != nil {
		fsys.Close()
		return err
	}
	go func() {
		defer fsys.Close()
		defer watcher.Close()
		for range watcher.Changes() {
			load()
		}
	}()
	return nil
}
