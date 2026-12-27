package screen

import (
	"context"
	"strings"
	"time"

	"github.com/codemodify/blinux/workspace/layout"
	"github.com/codemodify/blinux/workspace/wsapi"
	ui "goframework.io/terminal-ui"
)

// desk is where the windows of the workspace shown are: its children are
// their views, in drawing order (the tiles, then the floating windows, the
// last on top), placed by the workspace's layout. A press on a window's
// border focuses it; on a floating window's top border it moves the window,
// on its bottom right corner it sizes it.
type desk struct {
	ui.Node
	screen *Screen
	placed []layout.Placed
	drag   *drag
}

// drag is a floating window moved (grip on its top border) or sized
// (grip on its bottom right corner) by the mouse.
type drag struct {
	window  string
	sizing  bool
	from    ui.Point
	rect    wsapi.Rect
	current wsapi.Rect
}

func (thisRef *desk) Measure(constraints ui.Constraints) ui.Size { return constraints.Max }

// Arrange places each window's view on the desk.
func (thisRef *desk) Arrange(content ui.Rect) {
	thisRef.placed = layout.Desk(thisRef.screen.current(), content.Width, content.Height)
	for _, each := range thisRef.placed {
		p := thisRef.screen.panes[each.Window.Session]
		if p == nil {
			continue
		}
		r := each.Rect
		ui.Place(p.view, ui.Rect{X: content.X + r.X, Y: content.Y + r.Y, Width: r.Width, Height: r.Height})
	}
}

// Paint draws an empty desk's word on what to do.
func (thisRef *desk) Paint(painter *ui.Painter) {
	if len(thisRef.placed) > 0 {
		return
	}
	theme := painter.Theme()
	size := painter.Size()
	lines := []string{"This workspace has no windows.", "", "F2 opens a window · F10 the scratch window",
		"F1 lists every command · F9 opens the menus"}
	if minimised := len(thisRef.screen.current().Windows); minimised > 0 {
		lines = append(lines, "", "Its windows are minimised: F4 brings one back.")
	}
	top := max((size.Height-len(lines))/2, 0)
	for i, line := range lines {
		width := painter.Width(line)
		painter.Text(max((size.Width-width)/2, 0), top+i, line, theme.Muted)
	}
}

// at is the window drawn on top at point, on the desk's content.
func (thisRef *desk) at(point ui.Point) (layout.Placed, bool) {
	for i := len(thisRef.placed) - 1; i >= 0; i-- {
		r := thisRef.placed[i].Rect
		if point.X >= r.X && point.X < r.X+r.Width && point.Y >= r.Y && point.Y < r.Y+r.Height {
			return thisRef.placed[i], true
		}
	}
	return layout.Placed{}, false
}

func (thisRef *desk) Handle(event ui.Event) bool {
	mouse, ok := event.(ui.Mouse)
	if !ok {
		return false
	}
	switch mouse.Action {
	case ui.MousePress:
		if mouse.Button != ui.MouseLeft {
			return false
		}
		placed, ok := thisRef.at(mouse.Point)
		if !ok {
			return true
		}
		thisRef.screen.focus(placed.Window.ID)
		if p := thisRef.screen.panes[placed.Window.Session]; p != nil {
			p.view.Focus()
		}
		r := placed.Rect
		if placed.Window.Floating && !thisRef.screen.current().Zoomed {
			corner := mouse.Point.X == r.X+r.Width-1 && mouse.Point.Y == r.Y+r.Height-1
			if corner || mouse.Point.Y == r.Y {
				thisRef.drag = &drag{window: placed.Window.ID, sizing: corner, from: mouse.Point, rect: r, current: r}
			}
		}
		return true
	case ui.MouseMotion:
		if thisRef.drag == nil {
			return false
		}
		d := thisRef.drag
		dx, dy := mouse.Point.X-d.from.X, mouse.Point.Y-d.from.Y
		rect := d.rect
		if d.sizing {
			rect.Width, rect.Height = rect.Width+dx, rect.Height+dy
		} else {
			rect.X, rect.Y = rect.X+dx, rect.Y+dy
		}
		content := thisRef.Content()
		d.current = layout.Keep(rect, content.Width, content.Height)
		thisRef.screen.moveLocally(d.window, d.current)
		return true
	case ui.MouseRelease:
		if thisRef.drag == nil {
			return false
		}
		d := thisRef.drag
		thisRef.drag = nil
		if d.current != d.rect {
			thisRef.screen.place(d.window, d.current)
		}
		return true
	}
	return false
}

// moveLocally moves a floating window on this screen only, as the mouse
// drags it; place tells the daemon once it is let go.
func (thisRef *Screen) moveLocally(id string, rect wsapi.Rect) {
	for i := range thisRef.state.Workspaces {
		for j := range thisRef.state.Workspaces[i].Windows {
			if window := &thisRef.state.Workspaces[i].Windows[j]; window.ID == id {
				window.Rect = rect
			}
		}
	}
	thisRef.desk.Relayout()
}

// bar is the top line after the menus: the workspaces, the windows of the
// one shown (a taskbar: the focused one marked, minimised ones in
// brackets), and the clock. A click on a workspace shows it, on a window
// focuses it.
type bar struct {
	ui.Node
	screen *Screen
	spans  []barSpan
}

type barSpan struct {
	from, to  int
	workspace string
	window    string
}

func (thisRef *bar) Measure(constraints ui.Constraints) ui.Size {
	return constraints.Constrain(ui.Size{Width: constraints.Max.Width, Height: 1})
}

func (thisRef *bar) Paint(painter *ui.Painter) {
	theme := painter.Theme()
	painter.FillAll(theme.Control)
	thisRef.spans = thisRef.spans[:0]
	s := thisRef.screen
	width := painter.Size().Width
	clock := " " + time.Now().Format("15:04") + " "
	if words := s.status.Words(); len(words) > 0 {
		clock = " " + strings.Join(words, " · ") + " │" + clock
	}
	room := width - painter.Width(clock)
	x := 1
	put := func(text string, style ui.Style, span barSpan) {
		if x >= room {
			return
		}
		if w := painter.Width(text); x+w > room {
			text = cut(painter, text, room-x)
		}
		span.from = x
		x += painter.Text(x, 0, text, style)
		span.to = x
		if span.workspace != "" || span.window != "" {
			thisRef.spans = append(thisRef.spans, span)
		}
	}
	for _, workspace := range s.state.Workspaces {
		style := theme.Control
		text := " " + workspace.Name + " "
		if workspace.ID == s.state.Current {
			style = theme.ControlFocused
			text = "[" + workspace.Name + "]"
		}
		put(text, style, barSpan{workspace: workspace.ID})
	}
	workspace := s.current()
	put(" │ "+string(workspace.Layout)+" │", theme.Control, barSpan{})
	if s.notice != "" {
		put(" "+s.notice, theme.ControlFocused, barSpan{})
		painter.Text(width-painter.Width(clock), 0, clock, theme.Control)
		return
	}
	for _, window := range workspace.Windows {
		text := " " + s.label(window) + " "
		style := theme.Control
		switch {
		case window.Minimised:
			text = " (" + s.label(window) + ") "
		case window.ID == workspace.Focus:
			style = theme.ControlFocused
		}
		put(text, style, barSpan{window: window.ID})
	}
	painter.Text(width-painter.Width(clock), 0, clock, theme.Control)
}

// cut cuts text to room cells, an ellipsis last.
func cut(painter *ui.Painter, text string, room int) string {
	if room <= 0 {
		return ""
	}
	runes := []rune(text)
	for len(runes) > 0 && painter.Width(string(runes))+1 > room {
		runes = runes[:len(runes)-1]
	}
	return strings.TrimRight(string(runes), " ") + "…"
}

func (thisRef *bar) Handle(event ui.Event) bool {
	mouse, ok := event.(ui.Mouse)
	if !ok || mouse.Action != ui.MousePress || mouse.Button != ui.MouseLeft {
		return false
	}
	s := thisRef.screen
	for _, span := range thisRef.spans {
		if mouse.Point.X < span.from || mouse.Point.X >= span.to {
			continue
		}
		switch {
		case span.workspace != "":
			id := span.workspace
			s.call(func(ctx context.Context) error { return s.options.Workspaces.Show(ctx, id) })
		case span.window != "":
			s.focus(span.window)
		}
		return true
	}
	return false
}
