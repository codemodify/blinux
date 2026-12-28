package screen

import (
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
	sweep  *sweep
}

// sweep is a rectangle drawn with the mouse on the desk where no window
// is: let go, a window opens there, floating (rio's way).
type sweep struct {
	from, to ui.Point
}

// rect is the sweep's rectangle, whichever way it was drawn.
func (thisRef *sweep) rect() wsapi.Rect {
	x0, x1 := min(thisRef.from.X, thisRef.to.X), max(thisRef.from.X, thisRef.to.X)
	y0, y1 := min(thisRef.from.Y, thisRef.to.Y), max(thisRef.from.Y, thisRef.to.Y)
	return wsapi.Rect{X: x0, Y: y0, Width: x1 - x0 + 1, Height: y1 - y0 + 1}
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
	thisRef.placed = nil
	if thisRef.screen.home {
		return
	}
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

// Paint draws the home screen, when the desk shows no window, and the
// rectangle being swept.
func (thisRef *desk) Paint(painter *ui.Painter) {
	switch {
	case thisRef.screen.overview:
		thisRef.paintOverview(painter)
	case len(thisRef.placed) == 0:
		thisRef.paintHome(painter)
	}
	if thisRef.sweep != nil {
		r := thisRef.sweep.rect()
		style := painter.Theme().BorderFocused
		for x := r.X; x < r.X+r.Width; x++ {
			painter.Text(x, r.Y, "─", style)
			painter.Text(x, r.Y+r.Height-1, "─", style)
		}
		for y := r.Y; y < r.Y+r.Height; y++ {
			painter.Text(r.X, y, "│", style)
			painter.Text(r.X+r.Width-1, y, "│", style)
		}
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
	if key, ok := event.(ui.Key); ok && thisRef.screen.overview {
		return thisRef.overviewKey(key)
	}
	if key, ok := event.(ui.Key); ok && len(thisRef.placed) == 0 {
		return thisRef.homeKey(key)
	}
	mouse, ok := event.(ui.Mouse)
	if !ok {
		return false
	}
	if thisRef.screen.overview {
		if mouse.Action == ui.MousePress && mouse.Button == ui.MouseLeft {
			thisRef.overviewClick(mouse.Point)
		}
		return true
	}
	switch mouse.Action {
	case ui.MousePress:
		if mouse.Button == ui.MouseRight { // the program did not take it: open what is there
			if placed, ok := thisRef.at(mouse.Point); ok && !thisRef.screen.home {
				thisRef.screen.openAt(placed.Window, placed.Rect, mouse.Point)
				return true
			}
			return false
		}
		if mouse.Button != ui.MouseLeft {
			return false
		}
		placed, ok := thisRef.at(mouse.Point)
		if ok && mouse.Point.Y == placed.Rect.Y && !thisRef.screen.home {
			if word := thisRef.screen.tagAt(placed.Window, placed.Rect, mouse.Point.X); word != "" {
				thisRef.screen.runTag(placed.Window, word)
				return true
			}
		}
		if !ok {
			if !thisRef.screen.home && !thisRef.screen.locked() {
				thisRef.sweep = &sweep{from: mouse.Point, to: mouse.Point}
			}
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
		if thisRef.sweep != nil {
			thisRef.sweep.to = mouse.Point
			thisRef.Invalidate()
			return true
		}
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
		if thisRef.sweep != nil {
			swept := thisRef.sweep
			swept.to = mouse.Point
			thisRef.sweep = nil
			thisRef.Invalidate()
			if r := swept.rect(); r.Width >= layout.MinWidth && r.Height >= layout.MinHeight {
				thisRef.screen.open(wsapi.Open{Floating: true, Rect: r})
			}
			return true
		}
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
	settings := s.state.Settings
	hour := ""
	if !settings.HideClock {
		hour = " " + now().Format("15:04") + " "
	}
	machine := s.status.Words()
	if settings.HideMachine {
		machine = nil
	}
	right := func(load bool, machine []string) string {
		words := machine
		if load && s.load != "" {
			words = append([]string{s.load}, words...)
		}
		switch {
		case len(words) == 0:
			return hour
		case hour == "":
			return " " + strings.Join(words, " · ") + " "
		}
		return " " + strings.Join(words, " · ") + " │" + hour
	}
	// The windows come first: where they do not fit, the load goes, then
	// the machine's words; the clock stays.
	need := thisRef.leftWidth(painter)
	clock := right(true, machine)
	if need > width-painter.Width(clock) {
		clock = right(false, machine)
	}
	if need > width-painter.Width(clock) {
		clock = right(false, nil)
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
		if workspace.ID == s.shownID() {
			style = theme.ControlFocused
			text = "[" + workspace.Name + "]"
		}
		if mark, markStyle, ok := workspaceMark(theme, workspace); ok {
			put(text[:len(text)-1], style, barSpan{workspace: workspace.ID})
			put(mark+text[len(text)-1:], ui.Style{Foreground: markStyle.Foreground, Background: style.Background}, barSpan{workspace: workspace.ID})
			continue
		}
		put(text, style, barSpan{workspace: workspace.ID})
	}
	workspace := s.current()
	put(" │ "+string(workspace.Layout)+" │", theme.Control, barSpan{})
	if !s.isActive() && s.shownID() == s.state.Current { // its windows on the other screen too
		put(" sized by another screen │", theme.Control, barSpan{})
	}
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
		if mark, markStyle, ok := windowMark(theme, window); ok {
			markStyle = ui.Style{Foreground: markStyle.Foreground, Background: style.Background, Attributes: style.Attributes}
			put(" "+mark, markStyle, barSpan{window: window.ID})
			text = text[1:]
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
			s.showOn(id)
		case span.window != "":
			s.focus(span.window)
		}
		return true
	}
	return false
}

// stateMark is the taskbar's mark for what a window's program is doing:
// plain characters every console font has, in the state's colour.
func stateMark(theme *ui.Theme, state wsapi.WindowState) (string, ui.Style, bool) {
	switch state {
	case wsapi.Working:
		return "*", theme.Accent, true
	case wsapi.Waiting:
		return "?", theme.Warning, true
	case wsapi.Done:
		return "+", theme.Success, true
	case wsapi.Failed:
		return "!", theme.Error, true
	}
	return "", ui.Style{}, false
}

// windowMark is a window's mark on the taskbar and the rail: what
// happened while it was not looked at (as tmux marks them: # activity,
// ~ silence, ! a bell), else what its program is doing.
func windowMark(theme *ui.Theme, window wsapi.Window) (string, ui.Style, bool) {
	switch window.Mark {
	case wsapi.MarkActivity:
		return "#", theme.Warning, true
	case wsapi.MarkSilence:
		return "~", theme.Warning, true
	case wsapi.MarkBell:
		return "!", theme.Warning, true
	}
	return stateMark(theme, window.State)
}

// workspaceMark is a workspace's mark on the bar: its windows' marks, a
// bell first.
func workspaceMark(theme *ui.Theme, workspace wsapi.Workspace) (string, ui.Style, bool) {
	mark := marked(workspace)
	if mark == "" {
		return "", ui.Style{}, false
	}
	return windowMark(theme, wsapi.Window{Mark: mark})
}

// marked is the mark of a workspace's windows, a bell first; "": none.
func marked(workspace wsapi.Workspace) wsapi.Mark {
	var mark wsapi.Mark
	for _, window := range workspace.Windows {
		if window.Mark == wsapi.MarkBell {
			return wsapi.MarkBell
		}
		if mark == "" {
			mark = window.Mark
		}
	}
	return mark
}

// now is the clock's time.
var now = time.Now

// leftWidth is how wide the bar's left part would be: the workspaces, the
// layout, the windows of the one shown.
func (thisRef *bar) leftWidth(painter *ui.Painter) int {
	s := thisRef.screen
	width := 1
	for _, workspace := range s.state.Workspaces {
		width += painter.Width(workspace.Name) + 2
		if marked(workspace) != "" {
			width++
		}
	}
	workspace := s.current()
	width += painter.Width(" │ " + string(workspace.Layout) + " │")
	for _, window := range workspace.Windows {
		width += painter.Width(s.label(window)) + 3
	}
	return width
}
