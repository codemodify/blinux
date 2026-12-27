package model

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/codemodify/blinux/workspace/wsapi"
)

// mostFolders bounds the project folders; longestFolder a folder's path.
const (
	mostFolders   = 20
	longestFolder = 4096
)

// SetSettings changes the workspace's settings: checked, applied at once,
// shown on every screen, and kept (Options.SaveSettings).
func (thisRef *Model) SetSettings(_ context.Context, settings wsapi.Settings) error {
	settings, err := checkSettings(settings)
	if err != nil {
		return err
	}
	settings.ProjectFolders = tidyFolders(settings.ProjectFolders)
	if thisRef.use(settings) && thisRef.options.SaveSettings != nil {
		return thisRef.options.SaveSettings(settings)
	}
	return nil
}

// UseSettings applies settings read from where they are kept (by hand
// too): what does not hold is left out, and told to Options.Errorf.
func (thisRef *Model) UseSettings(settings wsapi.Settings) {
	if _, err := checkSettings(settings); err != nil {
		thisRef.options.Errorf("the settings: %v", err)
		if !slices.Contains(wsapi.Layouts, settings.Layout) {
			settings.Layout = ""
		}
		settings.ProjectFolders = tidyFolders(settings.ProjectFolders)
	}
	thisRef.use(settings)
}

// use applies settings, checked; it tells whether they changed anything.
func (thisRef *Model) use(settings wsapi.Settings) bool {
	settings.ProjectFolders = tidyFolders(settings.ProjectFolders)
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if reflect.DeepEqual(thisRef.state.Settings, settings) {
		return false
	}
	thisRef.state.Settings = settings
	if thisRef.options.Projects != nil {
		thisRef.options.Projects.SetRoots(settings.ProjectFolders)
	}
	thisRef.changed()
	return true
}

// checkSettings checks settings that are being set.
func checkSettings(settings wsapi.Settings) (wsapi.Settings, error) {
	if settings.Layout != "" && !slices.Contains(wsapi.Layouts, settings.Layout) {
		return settings, fmt.Errorf("no layout %q (main, columns, rows, grid)", settings.Layout)
	}
	if len(settings.ProjectFolders) > mostFolders {
		return settings, fmt.Errorf("at most %d project folders", mostFolders)
	}
	for _, folder := range settings.ProjectFolders {
		if len(folder) > longestFolder || strings.ContainsAny(folder, "\x00\n") {
			return settings, fmt.Errorf("not a folder: %q", folder)
		}
	}
	return settings, nil
}

// tidyFolders are folders without blanks, repeats or ones that are no path.
func tidyFolders(folders []string) []string {
	var kept []string
	for _, folder := range folders {
		folder = strings.TrimSpace(folder)
		if folder == "" || len(folder) > longestFolder || strings.ContainsAny(folder, "\x00\n") || slices.Contains(kept, folder) {
			continue
		}
		kept = append(kept, folder)
		if len(kept) == mostFolders {
			break
		}
	}
	return kept
}

// Activate makes a screen the one that sizes the windows (State.Active).
func (thisRef *Model) Activate(_ context.Context, screen string) error {
	if screen == "" || len(screen) > 64 {
		return errors.New("a screen is named by 1 to 64 bytes")
	}
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if thisRef.state.Active != screen {
		thisRef.state.Active = screen
		thisRef.changed()
	}
	return nil
}

// Lock locks the desk, or opens it again (State.Locked): the screens
// check the password.
func (thisRef *Model) Lock(_ context.Context, locked bool) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if thisRef.state.Locked != locked {
		thisRef.state.Locked = locked
		thisRef.changed()
	}
	return nil
}

// newLayout is a new workspace's layout; with the lock held.
func (thisRef *Model) newLayout() wsapi.Layout {
	if thisRef.state.Settings.Layout != "" {
		return thisRef.state.Settings.Layout
	}
	return wsapi.Main
}
