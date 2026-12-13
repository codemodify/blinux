package form

import (
	"strings"
	"sync"

	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
)

// Progress is a dialog with the output of something that takes minutes.
type Progress struct {
	*widgets.Dialog
	Button *widgets.Button
	log    *widgets.LogView
	mu     sync.Mutex
	rest   string
}

// ShowProgress opens the dialog; button closes it.
func ShowProgress(app *ui.App, title, button string) *Progress {
	p := &Progress{log: widgets.NewLogView()}
	p.log.SetTimestamps(false)
	p.log.SetWrap(true)
	size := app.Size()
	p.log.SetWidth(ui.Cells(min(100, max(30, size.Width-8))))
	p.log.SetHeight(ui.Cells(min(24, max(5, size.Height-8))))
	p.Button = widgets.NewButton(button, nil)
	p.Dialog = widgets.ShowDialog(app, title, p.log, p.Button)
	return p
}

// Add shows more output. Any goroutine may call it.
func (p *Progress) Add(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	lines := strings.Split(p.rest+text, "\n")
	p.rest = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		// A program redraws a line by starting it over; the last state counts.
		line = strings.TrimSuffix(line, "\r")
		line = line[strings.LastIndexByte(line, '\r')+1:]
		p.log.Append(widgets.GuessLogLevel(line), line)
	}
}

// Finish names the outcome.
func (p *Progress) Finish(title string) {
	p.SetTitle(title)
	p.Button.SetTitle("Close")
}
