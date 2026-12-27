package screen

import (
	"strings"

	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
)

// choice is a row of a chooser: its title, and a word on its right.
type choice struct {
	title, detail string
}

// chooser is a list to choose one from, filtered by what is typed, as the
// command palette is: Enter chooses, Escape closes.
//
// It stands in for the framework's own, which only lists commands
// (widgets.OpenCommandPalette); app-requests.md has the row asking for
// one over any rows (R1030).
type chooser struct {
	*ui.Flex
	list   *widgets.List
	choose func()
	layer  *ui.Layer
}

func (thisRef *chooser) Handle(event ui.Event) bool {
	key, ok := event.(ui.Key)
	if !ok {
		return false
	}
	move := 0
	switch {
	case key.Matches("enter"):
		thisRef.choose()
		return true
	case key.Matches("escape"):
		thisRef.layer.Close()
		return true
	case key.Matches("up"):
		move = -1
	case key.Matches("down"):
		move = 1
	case key.Matches("pageup"):
		move = -10
	case key.Matches("pagedown"):
		move = 10
	default:
		return false
	}
	thisRef.list.SetSelected(thisRef.list.Selected() + move)
	return true
}

// matches tells whether text holds the query's letters in order, case
// left aside.
func matches(text, query string) bool {
	text = strings.ToLower(text)
	for _, wanted := range strings.ToLower(strings.TrimSpace(query)) {
		if wanted == ' ' {
			continue
		}
		at := strings.IndexRune(text, wanted)
		if at < 0 {
			return false
		}
		text = text[at+len(string(wanted)):]
	}
	return true
}

// choose shows a chooser over the desk; done is given the index of the row
// chosen, and not called when it is closed without a choice.
func (thisRef *Screen) choose(title, placeholder string, rows []choice, done func(index int)) {
	shown := make([]int, len(rows)) // the rows matching, by index
	for i := range rows {
		shown[i] = i
	}
	input := widgets.NewInput(placeholder)
	input.SetWidth(ui.Fill(1))
	list := widgets.NewList(len(shown), func(painter *ui.Painter, index int, style ui.Style) {
		row := rows[shown[index]]
		painter.Text(1, 0, row.title, style)
		if row.detail != "" {
			painter.Text(painter.Size().Width-1-painter.Width(row.detail), 0, row.detail, style)
		}
	})
	width := min(76, max(thisRef.app.Size().Width-4, 20))
	list.SetHeight(ui.Cells(min(max(len(rows), 1), max(thisRef.app.Size().Height-8, 3))))
	panel := &chooser{Flex: ui.Column(input, list), list: list}
	panel.SetBorder(true, title)
	panel.SetFillRole(ui.FillSurface)
	panel.SetSurface(true)
	panel.SetWidth(ui.Cells(width))
	chosen := -1
	panel.choose = func() {
		if len(shown) == 0 {
			return
		}
		chosen = shown[list.Selected()]
		panel.layer.Close()
	}
	list.OnActivate(func(int) { panel.choose() })
	input.OnChange(func(query string) {
		shown = shown[:0]
		for i, row := range rows {
			if matches(row.title+" "+row.detail, query) {
				shown = append(shown, i)
			}
		}
		list.SetCount(len(shown))
		list.SetSelected(0)
	})
	panel.layer = thisRef.app.Open(panel, ui.At(ui.Point{X: (thisRef.app.Size().Width - width) / 2, Y: 1}), ui.Popup)
	panel.layer.SetAppKeys(ui.AppKeysClose)
	thisRef.overlay = panel.layer
	panel.layer.OnClose(func() {
		thisRef.app.Do(func() {
			if thisRef.overlay == panel.layer {
				thisRef.overlay = nil
			}
			thisRef.sync()
			if chosen >= 0 {
				done(chosen)
			}
		})
	})
	input.Focus()
}
