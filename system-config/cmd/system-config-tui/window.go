package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/form"
	"github.com/codemodify/baselinelinux/system-config/rpc"
	"github.com/codemodify/baselinelinux/system-config/settings"
	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
)

// window is the areas at the left and the chosen one's page at the right.
type window struct {
	service rpc.Service
	app     *ui.App
	root    *ui.Flex
	areas   []settings.Area
	list    *widgets.List
	page    *ui.Flex
	scroll  *widgets.ScrollView
	status  *widgets.Label
	current string // the area shown
	asked   int    // counts pages asked for, so that a late one is dropped
	leave   func() // stops watching the area shown
	waiting bool   // the question whether to keep a change shows
}

func newWindow() *window {
	w := &window{page: ui.Column(), status: widgets.NewLabel("")}
	w.list = widgets.NewList(0, func(p *ui.Painter, i int, style ui.Style) { p.Text(1, 0, w.areas[i].Title, style) })
	w.list.SetName("areas")
	w.list.SetWidth(ui.Cells(28))
	w.list.SetBorder(true, "Settings")
	w.list.OnSelect(func(i int) { w.show(w.areas[i].ID) })
	w.list.OnActivate(func(int) { w.enterPage() })
	w.page.SetGap(1)
	w.scroll = widgets.NewScrollView(w.page)
	w.scroll.SetWidth(ui.Fill(1))
	w.scroll.SetBorder(true, "")
	w.scroll.SetPadding(ui.Edges{Left: 1, Right: 1})
	body := ui.Row(w.list, w.scroll)
	body.SetHeight(ui.Fill(1))
	hints := widgets.NewKeyHints()
	hints.SetCommands("window.history", "window.refresh", "window.quit")
	hints.SetWidth(ui.Fill(1))
	w.root = ui.Column(body, ui.Row(hints, w.status))
	return w
}

func (w *window) run(options ui.Options) error {
	w.app = ui.New(options)
	w.start()
	return w.app.Run(w.root)
}

// start adds what needs the app; it may run before the first frame.
func (w *window) start() {
	w.app.AddCommand(ui.Command{Name: "window.history", Title: "Changes", Keys: []string{"f2"}, Run: w.history})
	w.app.AddCommand(ui.Command{Name: "window.refresh", Title: "Refresh", Keys: []string{"f5"}, Run: w.refresh})
	w.app.AddCommand(ui.Command{Name: "window.quit", Title: "Quit", Keys: []string{"f10", "ctrl+q"}, Run: w.app.Quit})
	w.app.AddCommand(ui.Command{Name: "window.areas", Title: "Back to the list", Keys: []string{"escape"}, Hidden: true, Run: w.list.Focus})
	w.background(func(ctx context.Context) func() {
		areas, err := w.service.Areas(ctx)
		_, pending, _ := w.service.History(ctx)
		return func() {
			if err != nil {
				w.message(err.Error(), settings.Area{Title: "Settings"})
				return
			}
			w.areas = areas
			w.list.SetCount(len(areas))
			w.list.SetSelected(0)
			w.list.Focus()
			if w.current == "" {
				w.show(areas[0].ID)
			}
			w.settle(pending)
		}
	})
}

// background works off the screen's goroutine, then shows the result on it.
func (w *window) background(work func(ctx context.Context) func()) {
	w.app.Go(func(ctx context.Context) {
		if show := work(ctx); show != nil {
			w.app.Do(show)
		}
	})
}

func (w *window) enterPage() {
	for _, child := range w.page.Children() {
		if focusFirst(child) {
			return
		}
	}
}

func focusFirst(widget ui.Widget) bool {
	node := ui.NodeOf(widget)
	if node.Focusable() && !node.Hidden() {
		if _, label := widget.(*widgets.Label); !label {
			node.Focus()
			return true
		}
	}
	for _, child := range node.Children() {
		if focusFirst(child) {
			return true
		}
	}
	return false
}

func (w *window) refresh() { w.show(w.current) }

// show reads an area and draws its page.
func (w *window) show(area string) {
	if area == "" {
		return
	}
	again := area == w.current
	w.current = area
	w.asked++
	asked := w.asked
	w.status.SetText("Reading… ")
	if w.leave != nil {
		w.leave()
	}
	watching, leave := context.WithCancel(context.Background())
	w.leave = leave
	// say runs on the screen's goroutine, unless another page was asked for since.
	say := func(show func()) {
		w.app.Do(func() {
			if asked == w.asked {
				w.status.SetText("")
				show()
			}
		})
	}
	w.app.Go(func(app context.Context) {
		defer context.AfterFunc(app, leave)()
		for {
			err := w.service.Watch(watching, area, func(a settings.Area) {
				say(func() {
					w.draw(a, again)
					again = true
				})
			})
			if watching.Err() != nil {
				return
			}
			say(func() {
				a := settings.Area{Title: area}
				for _, known := range w.areas {
					if known.ID == area {
						a = known
					}
				}
				w.message(err.Error(), a)
			})
			select { // it may come back, as after an update
			case <-watching.Done():
				return
			case <-time.After(tryAgain):
			}
		}
	})
}

const tryAgain = 3 * time.Second

func (w *window) message(text string, a settings.Area) {
	w.scroll.SetBorder(true, a.Title)
	w.page.Clear()
	l := widgets.NewLabel(text)
	l.SetWrap(true)
	w.page.Add(l)
}

// draw replaces the page. Drawn again, it keeps the focus and the rows chosen.
func (w *window) draw(a settings.Area, again bool) {
	focused, rows := "", map[string]int{}
	if again {
		if f := w.app.Focused(); f != nil {
			focused = ui.NodeOf(f).Name()
		}
		for _, s := range a.Sections {
			if t, ok := w.app.Find("rows/" + s.ID).(*widgets.Table); ok {
				rows[s.ID] = t.Selected()
			}
		}
	}
	inPage := strings.Contains(focused, "/")
	w.scroll.SetBorder(true, a.Title)
	w.page.Clear()
	if len(a.Sections) == 0 {
		w.message("This machine has nothing to set here.", a)
	}
	for _, s := range a.Sections {
		w.page.Add(w.section(a, s, rows[s.ID]))
	}
	if !again {
		w.scroll.ScrollTo(0)
	}
	if inPage {
		if f := w.app.Find(focused); f != nil {
			ui.NodeOf(f).Focus()
		} else {
			w.enterPage()
		}
	}
}

func (w *window) section(a settings.Area, s settings.Section, row int) ui.Widget {
	column := ui.Column()
	title := widgets.NewLabel(s.Title)
	title.SetTone(widgets.ToneAccent)
	column.Add(title)
	if s.Help != "" {
		help := widgets.NewLabel(s.Help)
		help.SetTone(widgets.ToneMuted)
		help.SetWrap(true)
		column.Add(help)
	}
	var buttons []ui.Widget
	button := func(name, title string, press func()) {
		b := widgets.NewButton(title, press)
		b.SetName("action/" + s.ID + "/" + name)
		buttons = append(buttons, b)
	}
	if s.List {
		if len(s.Records) == 0 {
			none := widgets.NewLabel("None")
			none.SetTone(widgets.ToneMuted)
			column.Add(none)
		} else {
			column.Add(w.table(a, s, row))
		}
	} else if len(s.Records) > 0 {
		r := s.Records[0]
		for _, f := range s.Fields {
			if f.Kind == settings.Secret || f.ReadOnly && r.Values[f.ID] == "" {
				continue
			}
			name := widgets.NewLabel(f.Title)
			name.SetWidth(ui.Cells(34))
			value := widgets.NewLabel(f.Show(r.Values[f.ID]))
			value.SetWidth(ui.Fill(1))
			column.Add(ui.Row(name, value))
		}
		if s.Settable() {
			button("change", "Change…", func() { w.change(a, s, r) })
		}
		for _, action := range r.Actions {
			button(action.ID, action.Title, func() { w.do(a, s, r, action) })
		}
	}
	for _, action := range s.Actions {
		button(action.ID, action.Title, func() { w.do(a, s, settings.Record{}, action) })
	}
	if len(buttons) > 0 {
		line := ui.Row(buttons...)
		line.SetGap(1)
		line.SetWrap(true)
		line.SetMargin(ui.Edges{Top: 1})
		column.Add(line)
	}
	return column
}

const tableRows = 12

// table shows a section's records. Enter opens what can be done with one.
func (w *window) table(a settings.Area, s settings.Section, row int) ui.Widget {
	var fields []settings.Field
	columns := []widgets.Column{{Title: "Name", Width: ui.Auto()}}
	for _, f := range s.Fields {
		if f.Kind == settings.Secret {
			continue
		}
		fields = append(fields, f)
		columns = append(columns, widgets.Column{Title: f.Title, Width: ui.Auto()})
	}
	t := widgets.NewTable(columns, len(s.Records), func(row, column int) string {
		r := s.Records[row]
		if column == 0 {
			return r.Title
		}
		return fields[column-1].Show(r.Values[fields[column-1].ID])
	})
	t.SetName("rows/" + s.ID)
	t.SetHeight(ui.Cells(min(len(s.Records), tableRows) + 1))
	t.SetSelected(min(max(row, 0), len(s.Records)-1))
	t.OnActivate(func(i int) { w.menu(a, s, s.Records[i]) })
	return t
}

func (w *window) menu(a settings.Area, s settings.Section, r settings.Record) {
	var items []widgets.MenuItem
	if s.Settable() {
		items = append(items, widgets.MenuItem{Title: "Change…", Run: func() { w.change(a, s, r) }})
	}
	for _, action := range r.Actions {
		items = append(items, widgets.MenuItem{Title: widgets.EscapeMnemonic(action.Title), Run: func() { w.do(a, s, r, action) }})
	}
	if len(items) == 0 {
		items = []widgets.MenuItem{{Title: "Nothing to change", Disabled: true}}
	}
	items = append([]widgets.MenuItem{{Title: widgets.EscapeMnemonic(r.Title), Heading: true}}, items...)
	widgets.ShowMenu(w.app, items, ui.Centered())
}

func (w *window) change(a settings.Area, s settings.Section, r settings.Record) {
	title := s.Title
	if s.List {
		title = r.Title
	}
	w.ask(title, "Apply", s.Fields, r.Values, settings.Request{Area: a.ID, Section: s.ID, Key: r.Key}, false)
}

func (w *window) do(a settings.Area, s settings.Section, r settings.Record, action settings.Action) {
	request := settings.Request{Area: a.ID, Section: s.ID, Key: r.Key, Action: action.ID}
	next := func() {
		if len(action.Fields) == 0 {
			w.apply(request, action.Title, action.Long, nil)
			return
		}
		w.ask(action.Title, action.Title, action.Fields, nil, request, action.Long)
	}
	if action.Confirm == "" {
		next()
		return
	}
	widgets.Confirm(w.app, action.Title, action.Confirm, []string{"Cancel", action.Title}, func(i int) {
		if i == 1 {
			next()
		}
	}, widgets.DefaultButton(0))
}

// ask shows fields and applies what is entered. The form stays until the change
// is made, so that a mistake can be corrected.
func (w *window) ask(title, submit string, fields []settings.Field, values settings.Values, request settings.Request, long bool) {
	f := form.New(fields, values)
	f.SetButtons(submit, "Cancel")
	dialog := widgets.ShowDialog(w.app, title, f)
	dialog.SetWidth(ui.Cells(min(76, max(40, w.app.Size().Width-4))))
	f.OnCancel(dialog.Close)
	f.OnSubmit(func(map[string]any) {
		request.Values = f.Settings()
		if long {
			dialog.Close()
			w.apply(request, title, true, nil)
			return
		}
		f.SubmitButton().SetDisabled(true)
		w.apply(request, title, false, func(err error) bool {
			f.SubmitButton().SetDisabled(false)
			if err == nil {
				dialog.Close()
				return true
			}
			return f.ShowError(err)
		})
	})
	if len(f.Items()) > 0 {
		ui.NodeOf(f.Items()[0].Field()).Focus()
	}
}

// apply makes a change. handled, which may be nil, hears how it went and reports
// whether it showed an error itself.
func (w *window) apply(request settings.Request, title string, long bool, handled func(error) bool) {
	var progress *form.Progress
	if long {
		progress = form.ShowProgress(w.app, title, "Continue in the background")
	}
	w.status.SetText("Working… ")
	w.background(func(context.Context) func() {
		// Closing the window must not stop a change half way.
		pending, err := w.service.Apply(context.Background(), request, func(text string) {
			if progress != nil {
				progress.Add(text)
			}
		})
		return func() {
			w.status.SetText("")
			shown := handled != nil && handled(err)
			var known *settings.Error
			switch {
			case err == nil && long:
				widgets.Notify(w.app, title+": done", widgets.Success)
				progress.Finish(title + ": done")
			case err == nil || shown:
			case errors.As(err, &known) && known.Code == settings.ByHand:
				widgets.Confirm(w.app, "Changed by hand", known.Message+".\n\nReplace it?", []string{"Leave it", "Replace"}, func(i int) {
					if i == 1 {
						request.Replace = true
						w.apply(request, title, long, handled)
					}
				}, widgets.DefaultButton(0))
				return
			default:
				if progress != nil {
					progress.Finish(title + ": stopped")
				}
				widgets.Alert(w.app, title, sentence(err.Error()), nil)
			}
			w.refresh()
			w.settle(pending)
		}
	})
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// settle asks whether a risky change is kept. Without an answer it is reversed.
func (w *window) settle(pending *engine.Pending) {
	if pending == nil || w.waiting {
		return
	}
	w.waiting = true
	left := func() int { return max(0, int(time.Until(pending.Until).Round(time.Second).Seconds())) }
	text := func() string {
		return fmt.Sprintf("%s\n\nDoes everything still work? Without an answer this is reversed in %d seconds.", pending.Title, left())
	}
	finish := func(work func(context.Context) error) {
		w.background(func(ctx context.Context) func() {
			err := work(ctx)
			return func() {
				if err != nil {
					widgets.Alert(w.app, "Settings", sentence(err.Error()), nil)
				}
				w.refresh()
			}
		})
	}
	var timer *ui.Timer
	dialog := widgets.Confirm(w.app, "Keep this change?", text(), []string{"Reverse it", "Keep"}, func(i int) {
		w.waiting = false
		timer.Stop()
		if i == 1 {
			finish(w.service.Keep)
		} else {
			finish(func(ctx context.Context) error { return w.service.Undo(ctx, pending.ID, true) })
		}
	}, widgets.PrimaryButton(1))
	timer = w.app.Every(time.Second, func() {
		dialog.SetMessage(text())
		if left() == 0 && w.waiting {
			w.waiting = false
			timer.Stop()
			dialog.Close()
			widgets.Notify(w.app, "Reversed: "+pending.Title, widgets.Warning)
			w.refresh()
		}
	})
}

// history lists the changes; Enter undoes one.
func (w *window) history() {
	w.background(func(ctx context.Context) func() {
		all, _, err := w.service.History(ctx)
		return func() {
			if err != nil {
				widgets.Alert(w.app, "Changes", sentence(err.Error()), nil)
				return
			}
			if len(all) == 0 {
				widgets.Alert(w.app, "Changes", "Nothing was changed yet.", nil)
				return
			}
			t := widgets.NewTable([]widgets.Column{{Title: "When", Width: ui.Cells(16)}, {Title: "Who", Width: ui.Auto()}, {Title: "What", Width: ui.Fill(1)}, {Title: "", Width: ui.Auto()}},
				len(all), func(row, column int) string {
					e := all[row]
					switch column {
					case 0:
						return e.Time.Local().Format("2006-01-02 15:04")
					case 1:
						return e.User
					case 2:
						return e.Title
					}
					switch {
					case e.Undone:
						return "undone"
					case e.Undo == nil:
						return "final"
					}
					return ""
				})
			size := w.app.Size()
			t.SetWidth(ui.Cells(min(110, max(40, size.Width-8))))
			t.SetHeight(ui.Cells(min(len(all)+1, max(5, size.Height-10))))
			dialog := widgets.ShowDialog(w.app, "Changes: Enter undoes one", t, widgets.NewButton("Close", nil))
			t.OnActivate(func(i int) {
				if e := all[i]; e.Undo != nil && !e.Undone {
					widgets.Confirm(w.app, "Undo", "Undo this change?\n\n"+e.Title, []string{"Cancel", "Undo"}, func(choice int) {
						if choice == 1 {
							dialog.Close()
							w.undo(e.ID, false)
						}
					}, widgets.PrimaryButton(1))
				}
			})
			t.Focus()
		}
	})
}

func (w *window) undo(id int, replace bool) {
	w.background(func(context.Context) func() {
		err := w.service.Undo(context.Background(), id, replace)
		return func() {
			var known *settings.Error
			if errors.As(err, &known) && known.Code == settings.ByHand && !replace {
				widgets.Confirm(w.app, "Undo", sentence(known.Message)+"\n\nUndo it anyway?", []string{"Cancel", "Undo"}, func(i int) {
					if i == 1 {
						w.undo(id, true)
					}
				}, widgets.DefaultButton(0))
				return
			}
			if err != nil {
				widgets.Alert(w.app, "Undo", sentence(err.Error()), nil)
			} else {
				widgets.Notify(w.app, "Undone", widgets.Success)
			}
			w.refresh()
		}
	})
}

// askPassword answers the policy service, from a goroutine of its own.
func (w *window) askPassword(ctx context.Context, question string) ([]byte, bool) {
	answer := make(chan []byte, 1)
	var dialog *widgets.Dialog
	w.app.Do(func() {
		input := widgets.NewSecretInput("")
		input.SetWidth(ui.Cells(40))
		send := func() {
			answer <- input.Take()
			dialog.Close()
		}
		input.OnSubmit(send)
		label := widgets.NewLabel("Changing the machine's settings needs an administrator.\n\n" + question + ":")
		label.SetWrap(true)
		dialog = widgets.ShowDialog(w.app, "Approval", ui.Column(label, input))
		dialog.OnCancel(func() { answer <- nil; dialog.Close() })
		input.Focus()
	})
	select {
	case password := <-answer:
		return password, password != nil
	case <-ctx.Done():
		w.app.Do(dialog.Close)
		return nil, false
	}
}
