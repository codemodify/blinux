package screen

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/codemodify/blinux/workspace/wsapi"
	ui "goframework.io/terminal-ui"
	"goframework.io/terminal/input"
)

// The overview (B10, Alt+0): every window of every workspace as a tile on
// the desk, its last lines live, its mark and its workspace on its title.
// Arrows choose, Enter or a click goes to the window, Escape or Alt+0 goes
// back. Alt+1 to Alt+9 show the workspaces by their place (the owner's
// exception to F-keys only, 2026-12-27); a program that needs those keys
// gets them with Give the F-keys to the window.

// overviewTile is a window on the overview.
type overviewTile struct {
	window    wsapi.Window
	workspace string // its name
}

// overviewTiles are every workspace's windows, in order.
func (thisRef *Screen) overviewTiles() []overviewTile {
	var tiles []overviewTile
	for _, workspace := range thisRef.state.Workspaces {
		for _, window := range workspace.Windows {
			tiles = append(tiles, overviewTile{window: window, workspace: workspace.Name})
		}
	}
	return tiles
}

// toggleOverview shows the overview in place of the windows, or the
// windows again. Shown, each window is attached, for its text, and the
// tiles are drawn again every half second.
func (thisRef *Screen) toggleOverview() {
	thisRef.overview = !thisRef.overview
	if thisRef.overview {
		thisRef.home = false
		tiles := thisRef.overviewTiles()
		thisRef.overviewSelected = 0
		focus := thisRef.current().Focus
		for i, tile := range tiles {
			thisRef.paneFor(tile.window)
			if tile.window.ID == focus {
				thisRef.overviewSelected = i
			}
		}
		thisRef.overviewTick()
	}
	thisRef.sync()
}

// overviewTick draws the tiles again while the overview is shown.
func (thisRef *Screen) overviewTick() {
	thisRef.app.After(500*time.Millisecond, func() {
		if thisRef.overview {
			thisRef.desk.Invalidate()
			thisRef.overviewTick()
		}
	})
}

// overviewGrid is how many columns and rows of tiles fit n windows on a
// desk this big, the last line kept for the hint.
func overviewGrid(n int, size ui.Size) (columns, rows int) {
	if n == 0 {
		return 1, 1
	}
	columns = int(math.Ceil(math.Sqrt(float64(n))))
	columns = max(1, min(columns, size.Width/24))
	rows = (n + columns - 1) / columns
	return columns, rows
}

// overviewRect is tile i's place.
func overviewRect(i, n int, size ui.Size) ui.Rect {
	columns, rows := overviewGrid(n, size)
	width, height := size.Width/columns, max((size.Height-1)/rows, 3)
	return ui.Rect{X: (i % columns) * width, Y: (i / columns) * height, Width: width, Height: height}
}

// paintOverview draws the tiles, the chosen one's border marked.
func (thisRef *desk) paintOverview(painter *ui.Painter) {
	theme := painter.Theme()
	size := painter.Size()
	s := thisRef.screen
	tiles := s.overviewTiles()
	s.overviewSelected = min(max(s.overviewSelected, 0), max(len(tiles)-1, 0))
	for i, tile := range tiles {
		r := overviewRect(i, len(tiles), size)
		if r.Y+r.Height > size.Height-1 {
			break
		}
		border, title := theme.Border, theme.Title
		if i == s.overviewSelected {
			border, title = theme.BorderFocused, theme.TitleFocused
		}
		painter.Box(r, ui.LineRounded, border)
		heading := fmt.Sprintf(" %s · %s ", tile.workspace, s.label(tile.window))
		if mark, markStyle, ok := windowMark(theme, tile.window); ok {
			painter.Text(r.X+1, r.Y, mark, markStyle)
		}
		painter.Text(r.X+2, r.Y, fit(painter, heading, r.Width-4), title)
		p := s.panes[tile.window.Session]
		if p == nil || r.Height < 3 {
			continue
		}
		lines := strings.Split(strings.TrimRight(screenText(p), " \n"), "\n")
		if room := r.Height - 2; len(lines) > room {
			lines = lines[len(lines)-room:]
		}
		for j, line := range lines {
			painter.Text(r.X+1, r.Y+1+j, fit(painter, strings.TrimRight(line, " "), r.Width-2), theme.Text)
		}
	}
	if len(tiles) == 0 {
		painter.Text(1, 1, "No windows: F2 opens one.", theme.Text)
	}
	hint := "Arrows choose · Enter goes to the window · Escape goes back"
	painter.Text(max((size.Width-painter.Width(hint))/2, 0), size.Height-1, hint, theme.Muted)
}

// overviewKey moves the choice, goes to the window chosen, or leaves.
func (thisRef *desk) overviewKey(key ui.Key) bool {
	if key.Action == input.Release {
		return false
	}
	s := thisRef.screen
	tiles := s.overviewTiles()
	content := thisRef.Content()
	columns, _ := overviewGrid(len(tiles), ui.Size{Width: content.Width, Height: content.Height})
	switch {
	case key.Matches("left"):
		s.overviewSelected--
	case key.Matches("right"):
		s.overviewSelected++
	case key.Matches("up"):
		s.overviewSelected -= columns
	case key.Matches("down"):
		s.overviewSelected += columns
	case key.Matches("enter"):
		if s.overviewSelected >= 0 && s.overviewSelected < len(tiles) {
			s.overviewGo(tiles[s.overviewSelected].window.ID)
		}
		return true
	case key.Matches("escape"):
		s.toggleOverview()
		return true
	default:
		return false
	}
	s.overviewSelected = min(max(s.overviewSelected, 0), max(len(tiles)-1, 0))
	thisRef.Invalidate()
	return true
}

// overviewClick goes to the window whose tile is at point.
func (thisRef *desk) overviewClick(point ui.Point) {
	s := thisRef.screen
	tiles := s.overviewTiles()
	content := thisRef.Content()
	for i, tile := range tiles {
		r := overviewRect(i, len(tiles), ui.Size{Width: content.Width, Height: content.Height})
		if point.X >= r.X && point.X < r.X+r.Width && point.Y >= r.Y && point.Y < r.Y+r.Height {
			s.overviewGo(tile.window.ID)
			return
		}
	}
}

// overviewGo leaves the overview for a window.
func (thisRef *Screen) overviewGo(id string) {
	thisRef.overview = false
	thisRef.focus(id)
	thisRef.sync()
}

// showWorkspace shows the workspace at place n (1 the first), for Alt+N.
func (thisRef *Screen) showWorkspace(n int) {
	if n > len(thisRef.state.Workspaces) {
		thisRef.say(fmt.Sprintf("No workspace %d", n))
		return
	}
	id := thisRef.state.Workspaces[n-1].ID
	thisRef.overview = false
	thisRef.leaveHome()
	thisRef.showOn(id)
}
