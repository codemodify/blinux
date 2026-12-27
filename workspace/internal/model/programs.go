package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codemodify/blinux/workspace/wsapi"
)

// The bounds of what a program sends.
const (
	mostActions  = 32
	mostNotices  = 50 // kept
	longestTitle = 80
	longestText  = 300
	longestID    = 64
	mostLines    = 6
	longestHead  = 40
	longestLine  = 60
)

// Programs is the model as the programs in its windows see it
// (wsapi.Programs); its calls name their window.
type Programs struct{ model *Model }

// Programs returns the programs' API of the model.
func (thisRef *Model) Programs() Programs { return Programs{thisRef} }

// tidy makes a program's text one line, cut at most runes.
func tidy(text string, most int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > most {
		text = string([]rune(text)[:most-1]) + "…"
	}
	return text
}

// SetActions sets a window's actions.
func (thisRef Programs) SetActions(_ context.Context, request wsapi.Actions) (int64, error) {
	if len(request.Actions) > mostActions {
		return 0, fmt.Errorf("at most %d actions", mostActions)
	}
	actions := make([]wsapi.Action, 0, len(request.Actions))
	seen := map[string]bool{}
	for _, action := range request.Actions {
		title := tidy(action.Title, longestTitle)
		if action.ID == "" || len(action.ID) > longestID || seen[action.ID] || title == "" {
			return 0, errors.New("each action has an ID of its own (at most 64 bytes) and a title")
		}
		seen[action.ID] = true
		actions = append(actions, wsapi.Action{ID: action.ID, Title: title})
	}
	m := thisRef.model
	m.lock.Lock()
	defer m.lock.Unlock()
	window, _, _, err := m.window(request.Window)
	if err != nil {
		return 0, err
	}
	window.Actions = actions
	m.changed()
	return m.chosen, nil
}

// Notify keeps a notice, shown by the screens.
func (thisRef Programs) Notify(_ context.Context, notice wsapi.Notice) error {
	text := tidy(notice.Text, longestText)
	if text == "" {
		return errors.New("a notice has a text")
	}
	switch notice.Level {
	case "":
		notice.Level = wsapi.Info
	case wsapi.Info, wsapi.Success, wsapi.Warning, wsapi.Failure:
	default:
		return fmt.Errorf("no level %q", notice.Level)
	}
	m := thisRef.model
	m.lock.Lock()
	defer m.lock.Unlock()
	if _, _, _, err := m.window(notice.Window); err != nil {
		return err
	}
	m.notices++
	notice.ID, notice.Text, notice.At = m.notices, text, time.Now().UTC().Truncate(time.Second)
	m.state.Notices = append(m.state.Notices, notice)
	if extra := len(m.state.Notices) - mostNotices; extra > 0 {
		m.state.Notices = append([]wsapi.Notice(nil), m.state.Notices[extra:]...)
	}
	m.changed()
	return nil
}

// OpenBeside opens a window on the asking window's workspace.
func (thisRef Programs) OpenBeside(ctx context.Context, request wsapi.OpenBeside) (wsapi.Window, error) {
	m := thisRef.model
	m.lock.Lock()
	_, workspace, _, err := m.window(request.Window)
	if err != nil {
		m.lock.Unlock()
		return wsapi.Window{}, err
	}
	id := workspace.ID
	m.lock.Unlock()
	return m.Open(ctx, wsapi.Open{Workspace: id, Command: request.Command, Folder: request.Folder,
		Name: tidy(request.Name, longestTitle)})
}

// Choose runs a window's action: its program is told.
func (thisRef *Model) Choose(_ context.Context, choice wsapi.Choice) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	window, _, _, err := thisRef.window(choice.Window)
	if err != nil {
		return err
	}
	for _, action := range window.Actions {
		if action.ID == choice.Action {
			thisRef.chosen++
			thisRef.options.Chosen(wsapi.Chosen{Window: choice.Window, Action: choice.Action, Count: thisRef.chosen})
			return nil
		}
	}
	return fmt.Errorf("the window offers no action %q", choice.Action)
}

// SetChosen sets what is told each action chosen (Options.Chosen).
func (thisRef *Model) SetChosen(chosen func(wsapi.Chosen)) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.options.Chosen = chosen
}

// SetTile sets a window's tile on the home screen.
func (thisRef Programs) SetTile(_ context.Context, tile wsapi.Tile) error {
	tile.Title = tidy(tile.Title, longestHead)
	if len(tile.Lines) > mostLines {
		return fmt.Errorf("at most %d lines", mostLines)
	}
	lines := make([]string, len(tile.Lines))
	for i, line := range tile.Lines {
		lines[i] = tidy(line, longestLine)
	}
	tile.Lines = lines
	m := thisRef.model
	m.lock.Lock()
	defer m.lock.Unlock()
	if _, _, _, err := m.window(tile.Window); err != nil {
		return err
	}
	at := slices.IndexFunc(m.state.Tiles, func(each wsapi.Tile) bool { return each.Window == tile.Window })
	switch {
	case tile.Title == "" && at >= 0:
		m.state.Tiles = slices.Delete(m.state.Tiles, at, at+1)
	case tile.Title == "":
		return nil
	case at >= 0:
		m.state.Tiles[at] = tile
	default:
		m.state.Tiles = append(m.state.Tiles, tile)
	}
	m.changed()
	return nil
}

// SetStatus sets what a window's program is doing; starting to wait for
// the person is told as a notice too.
func (thisRef Programs) SetStatus(_ context.Context, status wsapi.Status) error {
	switch status.State {
	case "", wsapi.Working, wsapi.Waiting, wsapi.Done, wsapi.Failed:
	default:
		return fmt.Errorf("no state %q", status.State)
	}
	text := tidy(status.Text, longestLine)
	m := thisRef.model
	m.lock.Lock()
	defer m.lock.Unlock()
	window, _, _, err := m.window(status.Window)
	if err != nil {
		return err
	}
	if window.State == status.State && window.StateText == text {
		return nil
	}
	if status.State == wsapi.Waiting && window.State != wsapi.Waiting {
		said := "waiting"
		if text != "" {
			said += ": " + text
		}
		m.notices++
		m.state.Notices = append(m.state.Notices, wsapi.Notice{ID: m.notices, Window: window.ID, Text: said,
			Level: wsapi.Warning, At: time.Now().UTC().Truncate(time.Second)})
		if extra := len(m.state.Notices) - mostNotices; extra > 0 {
			m.state.Notices = append([]wsapi.Notice(nil), m.state.Notices[extra:]...)
		}
	}
	window.State, window.StateText = status.State, text
	m.changed()
	return nil
}
