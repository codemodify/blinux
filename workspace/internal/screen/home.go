package screen

import (
	"fmt"
	"time"

	ui "goframework.io/terminal-ui"
	"goframework.io/terminal/input"
)

// homeTile is a tile on the home screen: a heading and a few lines;
// choosing it runs choose, when it has one.
type homeTile struct {
	title  string
	lines  []string
	choose func()
}

// The tiles' size, in cells: room for a program's 6 lines and the border.
const (
	tileWidth  = 40
	tileHeight = 8
	tileGap    = 1
)

// showingHome tells whether the desk shows the home screen: asked for, or
// a workspace with no window on its desk.
func (thisRef *Screen) showingHome() bool {
	return thisRef.home || len(thisRef.visible()) == 0
}

// toggleHome shows the home screen in place of the windows, or the windows
// again.
func (thisRef *Screen) toggleHome() {
	thisRef.home = !thisRef.home
	thisRef.sync()
}

// leaveHome shows the windows again, as a window is opened or focused.
func (thisRef *Screen) leaveHome() {
	if thisRef.home || thisRef.overview {
		thisRef.home, thisRef.overview = false, false
		thisRef.sync()
	}
}

// homeTiles are the home screen's tiles: the machine, the notices, the
// workspaces, a word on the keys for a desk without windows, then each
// program's own.
func (thisRef *Screen) homeTiles() []homeTile {
	machine := thisRef.status.Words()
	if len(machine) == 0 {
		machine = []string{"Nothing to tell."}
	}
	machine = append([]string{time.Now().Format("Monday 2 January, 15:04")}, machine...)
	tiles := []homeTile{{title: "This machine", lines: machine}}

	var notices []string
	for i := len(thisRef.state.Notices) - 1; i >= 0 && len(notices) < 5; i-- {
		notices = append(notices, thisRef.state.Notices[i].Text)
	}
	if len(notices) == 0 {
		notices = []string{"No notice yet."}
	}
	tiles = append(tiles, homeTile{title: "Notices", lines: notices, choose: thisRef.pickNotice})

	var spaces []string
	for _, workspace := range thisRef.state.Workspaces {
		mark := "  "
		if workspace.ID == thisRef.shownID() {
			mark = "▸ "
		}
		count := fmt.Sprintf("%d windows", len(workspace.Windows))
		switch len(workspace.Windows) {
		case 0:
			count = "no window"
		case 1:
			count = "1 window"
		}
		spaces = append(spaces, mark+workspace.Name+": "+count)
		if len(spaces) == 6 {
			break
		}
	}
	tiles = append(tiles, homeTile{title: "Workspaces", lines: spaces})

	if len(thisRef.visible()) == 0 {
		keys := []string{"F2 opens a window", "F10 the scratch window", "F1 lists every command", "F9 opens the menus"}
		if len(thisRef.current().Windows) > 0 {
			keys = append(keys, "", "Its windows are minimised:", "F4 brings one back.")
		} else {
			keys = append(keys, "Window ▸ Open an app", "Workspace ▸ Open a project")
		}
		tiles = append(tiles, homeTile{title: "This workspace has no windows", lines: keys})
	}
	for _, tile := range thisRef.state.Tiles {
		window, _, ok := thisRef.state.Window(tile.Window)
		if !ok {
			continue
		}
		id := window.ID
		tiles = append(tiles, homeTile{title: thisRef.label(window) + ": " + tile.Title, lines: tile.Lines,
			choose: func() { thisRef.leaveHome(); thisRef.focus(id) }})
	}
	if load := thisRef.loadLines(); len(load) > 0 { // last: the tiles above keep their places
		tiles = append(tiles, homeTile{title: "Load (the last 90 seconds)", lines: load})
	}
	return tiles
}

// homeColumns is how many tiles go side by side on a desk this wide.
func homeColumns(width int) int { return max(1, (width+tileGap)/(tileWidth+tileGap)) }

// paintHome draws the tiles in rows, the selected one's border marked.
func (thisRef *desk) paintHome(painter *ui.Painter) {
	theme := painter.Theme()
	size := painter.Size()
	tiles := thisRef.screen.homeTiles()
	s := thisRef.screen
	s.homeSelected = min(max(s.homeSelected, 0), len(tiles)-1)
	columns := homeColumns(size.Width)
	width := min(tileWidth, size.Width)
	left := max((size.Width-(columns*(width+tileGap)-tileGap))/2, 0)
	for i, tile := range tiles {
		x := left + (i%columns)*(width+tileGap)
		y := 1 + (i/columns)*(tileHeight+tileGap)
		if y+tileHeight > size.Height {
			break
		}
		border, title := theme.Border, theme.Title
		if i == s.homeSelected {
			border, title = theme.BorderFocused, theme.TitleFocused
		}
		painter.Box(ui.Rect{X: x, Y: y, Width: width, Height: tileHeight}, ui.LineRounded, border)
		painter.Text(x+2, y, " "+fit(painter, tile.title, width-6)+" ", title)
		for j, line := range tile.lines {
			if j >= tileHeight-2 {
				break
			}
			painter.Text(x+2, y+1+j, fit(painter, line, width-4), theme.Text)
		}
	}
	hint := "Arrows choose a tile · Enter opens it"
	if s.home {
		hint += " · Escape shows the windows"
	}
	painter.Text(max((size.Width-painter.Width(hint))/2, 0), size.Height-1, hint, theme.Muted)
}

// homeKey moves the selection or opens the selected tile.
func (thisRef *desk) homeKey(key ui.Key) bool {
	if key.Action == input.Release {
		return false
	}
	s := thisRef.screen
	columns := homeColumns(thisRef.Content().Width)
	count := len(s.homeTiles())
	switch {
	case key.Matches("left"):
		s.homeSelected--
	case key.Matches("right"):
		s.homeSelected++
	case key.Matches("up"):
		s.homeSelected -= columns
	case key.Matches("down"):
		s.homeSelected += columns
	case key.Matches("enter"):
		tiles := s.homeTiles()
		if s.homeSelected >= 0 && s.homeSelected < len(tiles) && tiles[s.homeSelected].choose != nil {
			tiles[s.homeSelected].choose()
		}
		return true
	case key.Matches("escape") && s.home:
		s.toggleHome()
		return true
	default:
		return false
	}
	s.homeSelected = min(max(s.homeSelected, 0), count-1)
	thisRef.Invalidate()
	return true
}

// fit is text as it is when it fits in room, else cut.
func fit(painter *ui.Painter, text string, room int) string {
	if painter.Width(text) <= room {
		return text
	}
	return cut(painter, text, room)
}
