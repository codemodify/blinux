// Package form shows settings fields as a terminal form. system-config and the
// installer share it.
package form

import (
	"errors"
	"strconv"
	"strings"

	"github.com/codemodify/baselinelinux/system-config/settings"
	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
)

// Form is a form whose values are settings values.
type Form struct {
	*widgets.Form
	fields []settings.Field
	// OnChoose, when set, hears each choice the person makes from a list.
	OnChoose func(field, value string)
}

// manyOptions is where a list to search is better than a menu.
const manyOptions = 12

// New makes a form of the fields that can be changed, holding values.
func New(fields []settings.Field, values settings.Values) *Form {
	f := &Form{Form: widgets.NewForm()}
	for _, field := range fields {
		if field.ReadOnly {
			continue
		}
		f.fields = append(f.fields, field)
		input := f.newField(field)
		item := f.AddField(field.ID, field.Title, input)
		if field.Help != "" {
			item.Help(field.Help)
		}
		_ = item.SetValue(toWidget(field, field.Start(values)))
		item.Validate(func(value any) error {
			err := field.Check(toSetting(field, value))
			var known *settings.Error
			if errors.As(err, &known) {
				return errors.New(known.Message)
			}
			return err
		})
	}
	return f
}

func (form *Form) newField(f settings.Field) widgets.Field {
	chosen := func(value any) {
		if form.OnChoose != nil {
			form.OnChoose(f.ID, toSetting(f, value))
		}
	}
	switch f.Kind {
	case settings.Switch:
		return widgets.NewSwitchField("")
	case settings.Secret:
		return widgets.NewPasswordField("Ctrl+R shows it")
	case settings.Number:
		least, most := f.Min, f.Max
		if most == 0 {
			most = 1 << 40
		}
		return widgets.NewIntegerField(least, most)
	case settings.Choice:
		if len(f.Options) > manyOptions {
			return newSearchField(f, chosen)
		}
		s := widgets.NewSelectField(titles(f)...)
		s.OnChange(chosen)
		return s
	}
	return widgets.NewTextField("")
}

func titles(f settings.Field) []string {
	out := make([]string, len(f.Options))
	for i, o := range f.Options {
		out[i] = o.Label()
	}
	return out
}

func toWidget(f settings.Field, value string) any {
	switch f.Kind {
	case settings.Switch:
		return value == settings.On
	case settings.Number:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil
		}
		return n
	case settings.Choice:
		if value == "" {
			return nil
		}
		return f.Show(value)
	}
	return value
}

func toSetting(f settings.Field, value any) string {
	switch v := value.(type) {
	case bool:
		return settings.SwitchValue(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case string:
		if f.Kind == settings.Choice {
			for _, o := range f.Options {
				if o.Label() == v {
					return o.Value
				}
			}
		}
		if f.Kind == settings.Text {
			return strings.TrimSpace(v)
		}
		return v
	}
	return ""
}

// Settings returns what the form holds.
func (f *Form) Settings() settings.Values {
	out := settings.Values{}
	for _, field := range f.fields {
		out[field.ID] = toSetting(field, f.Item(field.ID).Value())
	}
	return out
}

// ShowError puts an error under the field it is about, and reports whether it
// is about one.
func (f *Form) ShowError(err error) bool {
	var known *settings.Error
	if !errors.As(err, &known) || known.Field == "" {
		return false
	}
	item := f.Item(known.Field)
	if item == nil {
		return false
	}
	item.SetError(errors.New(known.Message))
	ui.NodeOf(item.Field()).Focus()
	return true
}

// searchField is a choice of many options: a button that opens a list to search.
type searchField struct {
	*widgets.Button
	options []string
	value   string
	chosen  func(any)
}

func newSearchField(f settings.Field, chosen func(any)) widgets.Field {
	s := &searchField{options: titles(f), chosen: chosen}
	s.Button = widgets.NewButton("Choose…", s.open)
	return widgets.FieldOf(s, func() any {
		if s.value == "" {
			return nil
		}
		return s.value
	}, func(value any) error {
		s.value, _ = value.(string)
		s.show()
		return nil
	})
}

// Paint draws it like the other choices, not as a button.
func (s *searchField) Paint(p *ui.Painter) {
	theme, width, focused := p.Theme(), p.Size().Width, s.Focused()
	style := theme.InputStyle(focused)
	p.FillAll(style)
	if s.value == "" {
		p.Text(1, 0, "Choose…", widgets.PlaceholderStyle(theme.Muted, style, focused))
	} else {
		p.Text(1, 0, p.Model().Truncate(s.value, max(width-4, 1), "…"), style)
	}
	p.Text(width-2, 0, "▾", style)
}

func (s *searchField) show() {
	title := "Choose…"
	if s.value != "" {
		title = s.value + "  ▾"
	}
	s.SetTitle(title)
}

func (s *searchField) open() {
	app := s.App()
	shown := s.options
	search := widgets.NewInput("Type to search")
	list := widgets.NewList(len(shown), func(p *ui.Painter, i int, style ui.Style) { p.Text(1, 0, shown[i], style) })
	list.SetHeight(ui.Cells(12))
	list.SetWidth(ui.Cells(44))
	for i, o := range shown {
		if o == s.value {
			list.SetSelected(i)
		}
	}
	var dialog *widgets.Dialog
	choose := func(i int) {
		if i >= 0 && i < len(shown) {
			s.value = shown[i]
			s.show()
			dialog.Close()
			s.chosen(s.value)
		}
	}
	list.OnActivate(choose)
	search.OnChange(func(text string) {
		shown = nil
		for _, o := range s.options {
			if strings.Contains(strings.ToLower(o), strings.ToLower(strings.TrimSpace(text))) {
				shown = append(shown, o)
			}
		}
		list.SetCount(len(shown))
		list.SetSelected(0)
	})
	search.OnSubmit(func(string) { choose(list.Selected()) })
	column := ui.Column(search, list)
	column.SetGap(1)
	dialog = widgets.ShowDialog(app, "Choose", column)
	// Down and Up move through the list while typing.
	dialog.AddCommand(ui.Command{Name: "search.down", Keys: []string{"down"}, Hidden: true, Run: func() { list.SetSelected(min(list.Selected()+1, len(shown)-1)) }})
	dialog.AddCommand(ui.Command{Name: "search.up", Keys: []string{"up"}, Hidden: true, Run: func() { list.SetSelected(max(list.Selected()-1, 0)) }})
	search.Focus()
}
