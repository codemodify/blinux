// Package layout is the Terminal Workspace's geometry: where each window of
// a workspace goes on a desk of a given size. It is plain arithmetic, the
// same for the daemon and every screen, so two screens of the same size
// draw the same desk.
package layout

import (
	"math"

	"github.com/codemodify/blinux/workspace/wsapi"
)

// Placed is a window and where it is drawn, in drawing order (the last on
// top).
type Placed struct {
	Window wsapi.Window
	Rect   wsapi.Rect
}

// Desk places a workspace's windows on a desk of width by height cells:
// the tiled ones by its layout, sharing their borders (the focused one
// last of them, so the borders it shares are drawn as its own), then the
// floating ones over them, kept on the desk. Minimised windows are left out. A zoomed workspace shows only
// its focused window, over the whole desk.
func Desk(workspace wsapi.Workspace, width, height int) []Placed {
	if width <= 0 || height <= 0 {
		return nil
	}
	whole := wsapi.Rect{Width: width, Height: height}
	if workspace.Zoomed {
		for _, window := range workspace.Windows {
			if window.ID == workspace.Focus && !window.Minimised {
				return []Placed{{window, whole}}
			}
		}
	}
	var tiled, floating []wsapi.Window
	for _, window := range workspace.Windows {
		switch {
		case window.Minimised:
		case window.Floating:
			floating = append(floating, window)
		default:
			tiled = append(tiled, window)
		}
	}
	rects := Share(Tile(workspace.Layout, len(tiled), whole), width, height)
	if workspace.Layout == wsapi.Stacked {
		focus := len(tiled) - 1
		for i, window := range tiled {
			if window.ID == workspace.Focus {
				focus = i
			}
		}
		if stacked := Stack(len(tiled), focus, whole); stacked != nil {
			rects = stacked
		}
	}
	placed := make([]Placed, 0, len(tiled)+len(floating))
	focused := -1
	for i, window := range tiled {
		if window.ID == workspace.Focus {
			focused = i
			continue
		}
		placed = append(placed, Placed{window, rects[i]})
	}
	if focused >= 0 { // drawn last of the tiles: the borders it shares show its focus
		placed = append(placed, Placed{tiled[focused], rects[focused]})
	}
	for _, window := range floating {
		placed = append(placed, Placed{window, Keep(window.Rect, width, height)})
	}
	return placed
}

// Share makes tiles side by side share their borders: each one not on the
// desk's right or bottom edge grows a cell that way, so its border is drawn
// in the same cells as its neighbour's, and the two join (terminal-ui joins
// lines met in a cell: ├, ┬, ┼) into one line between them.
func Share(rects []wsapi.Rect, width, height int) []wsapi.Rect {
	shared := make([]wsapi.Rect, len(rects))
	for i, r := range rects {
		if r.X+r.Width < width {
			r.Width++
		}
		if r.Y+r.Height < height {
			r.Height++
		}
		shared[i] = r
	}
	return shared
}

// Tile splits area into n tiles by layout.
func Tile(layout wsapi.Layout, n int, area wsapi.Rect) []wsapi.Rect {
	switch {
	case n <= 0:
		return nil
	case n == 1:
		return []wsapi.Rect{area}
	}
	switch layout {
	case wsapi.Rows, wsapi.Stacked: // stacked as rows where the desk is too low for it (Desk)
		return split(area, n, true)
	case wsapi.Columns:
		return split(area, n, false)
	case wsapi.Grid:
		columns := int(math.Ceil(math.Sqrt(float64(n))))
		rows := (n + columns - 1) / columns
		var rects []wsapi.Rect
		for r, line := range split(area, rows, true) {
			count := columns
			if r == rows-1 {
				count = n - columns*(rows-1) // the last row takes what is left, wider
			}
			rects = append(rects, split(line, count, false)...)
		}
		return rects
	default: // Main
		halves := split(area, 2, false)
		return append([]wsapi.Rect{halves[0]}, split(halves[1], n-1, true)...)
	}
}

// Stack places n windows one under another, the one at focus taking the
// room and every other one a line, its title: a window's line and the next
// one's title share a row, as tiles share their borders, but the focused
// one shares none, so its border is whole. nil where the focused one would
// have less than a line inside its border.
func Stack(n, focus int, area wsapi.Rect) []wsapi.Rect {
	if n <= 0 || focus < 0 || focus >= n {
		return nil
	}
	own := area.Height - (n - 1)
	if own < 3 {
		return nil
	}
	rects := make([]wsapi.Rect, n)
	y := area.Y
	for i := range rects {
		switch {
		case i == focus:
			rects[i] = wsapi.Rect{X: area.X, Y: y, Width: area.Width, Height: own}
			y += own
		case i == n-1: // at the bottom: its title alone
			rects[i] = wsapi.Rect{X: area.X, Y: y, Width: area.Width, Height: 1}
			y++
		default: // its title, and a row under it that the next one's title covers
			rects[i] = wsapi.Rect{X: area.X, Y: y, Width: area.Width, Height: 2}
			y++
		}
	}
	return rects
}

// split cuts area into n parts across (side by side) or down (one under
// another), the leftover cells going to the first parts.
func split(area wsapi.Rect, n int, down bool) []wsapi.Rect {
	room := area.Width
	if down {
		room = area.Height
	}
	rects := make([]wsapi.Rect, n)
	at := 0
	for i := range rects {
		size := room / n
		if i < room%n {
			size++
		}
		if down {
			rects[i] = wsapi.Rect{X: area.X, Y: area.Y + at, Width: area.Width, Height: size}
		} else {
			rects[i] = wsapi.Rect{X: area.X + at, Y: area.Y, Width: size, Height: area.Height}
		}
		at += size
	}
	return rects
}

// The smallest floating window: a border and a little room.
const (
	MinWidth  = 12
	MinHeight = 4
)

// Keep keeps a floating window on a desk of width by height: no smaller
// than MinWidth by MinHeight (nor than the desk), no larger than the desk,
// and wholly on it.
func Keep(rect wsapi.Rect, width, height int) wsapi.Rect {
	rect.Width = min(max(rect.Width, min(MinWidth, width)), width)
	rect.Height = min(max(rect.Height, min(MinHeight, height)), height)
	rect.X = min(max(rect.X, 0), width-rect.Width)
	rect.Y = min(max(rect.Y, 0), height-rect.Height)
	return rect
}

// Centred is a floating window's first place: share of the desk's width
// and height (0.6 for three fifths), in its middle.
func Centred(width, height int, share float64) wsapi.Rect {
	w, h := int(float64(width)*share), int(float64(height)*share)
	return Keep(wsapi.Rect{X: (width - w) / 2, Y: (height - h) / 2, Width: w, Height: h}, width, height)
}
