// Package settings is the description every interface draws from: areas of
// settings, their fields and actions, and the current values. It knows no
// operating system, file or program.
package settings

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type Kind string

const (
	Text   Kind = "text"
	Secret Kind = "secret" // never shown, recorded or exported
	Number Kind = "number"
	Switch Kind = "switch" // On or Off
	Choice Kind = "choice"
)

const (
	On  = "on"
	Off = "off"
)

// SwitchValue writes a boolean as a Switch value.
func SwitchValue(on bool) string {
	if on {
		return On
	}
	return Off
}

type Option struct {
	Value string `json:"value"`
	Title string `json:"title,omitempty"`
}

func (o Option) Label() string {
	if o.Title != "" {
		return o.Title
	}
	return o.Value
}

// Options makes choices whose titles are their values.
func Options(values ...string) []Option {
	out := make([]Option, len(values))
	for i, v := range values {
		out[i].Value = v
	}
	return out
}

// Titled makes choices from pairs of a value and its title.
func Titled(pairs ...string) []Option {
	var out []Option
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, Option{Value: pairs[i], Title: pairs[i+1]})
	}
	return out
}

type Field struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Help     string   `json:"help,omitempty"`
	Kind     Kind     `json:"kind"`
	ReadOnly bool     `json:"read_only,omitempty"`
	Required bool     `json:"required,omitempty"`
	Options  []Option `json:"options,omitempty"`
	Min      int64    `json:"min,omitempty"`
	Max      int64    `json:"max,omitempty"`
	// Default is what a form begins with where there is no value yet, as in an
	// action's. It is only a proposal: a request without the field stays without.
	Default string `json:"default,omitempty"`
}

// Start is the value a form shows first.
func (f Field) Start(values Values) string {
	if v, ok := values[f.ID]; ok {
		return v
	}
	return f.Default
}

// FindOption finds a choice by its value.
func FindOption(options []Option, value string) (Option, bool) {
	for _, o := range options {
		if o.Value == value {
			return o, true
		}
	}
	return Option{}, false
}

// Show is a value as a person reads it.
func (f Field) Show(value string) string {
	if o, ok := FindOption(f.Options, value); ok {
		return o.Label()
	}
	return value
}

type Values map[string]string

// Action is something to do that is not a value to set, such as joining a network.
type Action struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Help   string  `json:"help,omitempty"`
	Fields []Field `json:"fields,omitempty"`
	// Confirm is the question to ask first, for what cannot be undone.
	Confirm string `json:"confirm,omitempty"`
	// Long actions take minutes and tell their progress.
	Long bool `json:"long,omitempty"`
}

type Record struct {
	Key     string   `json:"key,omitempty"`
	Title   string   `json:"title,omitempty"`
	Values  Values   `json:"values"`
	Actions []Action `json:"actions,omitempty"`
}

// Section holds one record, or a list of records with the same fields.
type Section struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Help    string   `json:"help,omitempty"`
	List    bool     `json:"list,omitempty"`
	Fields  []Field  `json:"fields"`
	Actions []Action `json:"actions,omitempty"`
	Records []Record `json:"records"`
	// KeepWithin is the number of seconds in which a change must be confirmed
	// before it is reversed, for changes that can cut off access. 0 for none.
	KeepWithin int `json:"keep_within,omitempty"`
	// Export includes the section in a saved setup. For a list, Add names the
	// action that creates a record and KeyField the action's field for its key.
	Export   bool   `json:"export,omitempty"`
	Add      string `json:"add,omitempty"`
	KeyField string `json:"key_field,omitempty"`
}

type Area struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Help     string    `json:"help,omitempty"`
	Sections []Section `json:"sections,omitempty"`
}

// Request changes the values of a record, or runs an action when Action is set.
type Request struct {
	Area    string `json:"area"`
	Section string `json:"section"`
	Key     string `json:"key,omitempty"`
	Action  string `json:"action,omitempty"`
	Values  Values `json:"values,omitempty"`
	// Replace overwrites what someone changed by hand outside this tool.
	Replace bool `json:"replace,omitempty"`
}

// Change is a checked request handed to a part.
type Change struct {
	Request
	// Before holds the record's values now. For a change of values, Values
	// holds all of the record's settable values, the unchanged ones included.
	Before Values
	// Output takes the progress of long actions.
	Output io.Writer
}

func (c Change) Changed(field string) bool { return c.Values[field] != c.Before[field] }

// Part provides the settings of one area on one operating system or desktop.
type Part interface {
	// About describes the area without its sections.
	About() Area
	Read(ctx context.Context) ([]Section, error)
	// Apply makes a change. For an action it may return the request that
	// reverses it; a change of values is reversed from Before.
	Apply(ctx context.Context, change Change) (undo *Request, err error)
}

// Error codes that interfaces act on.
const (
	ByHand  = "changed-by-hand" // ask, then repeat with Replace
	Waiting = "waiting"         // another change waits to be kept
	Denied  = "denied"
)

type Error struct {
	Code    string `json:"code,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Errorf returns an error about a field, or about the whole request for "".
func Errorf(field, format string, args ...any) error {
	return &Error{Field: field, Message: fmt.Sprintf(format, args...)}
}

func (a Area) Section(id string) (Section, bool) {
	i := slices.IndexFunc(a.Sections, func(s Section) bool { return s.ID == id })
	if i < 0 {
		return Section{}, false
	}
	return a.Sections[i], true
}

func (s Section) Record(key string) (Record, bool) {
	i := slices.IndexFunc(s.Records, func(r Record) bool { return r.Key == key })
	if i < 0 {
		return Record{}, false
	}
	return s.Records[i], true
}

func (s Section) Field(id string) (Field, bool) { return FindField(s.Fields, id) }

// Settable tells whether anything in the section can be changed.
func (s Section) Settable() bool {
	return slices.ContainsFunc(s.Fields, func(f Field) bool { return !f.ReadOnly })
}

func FindField(fields []Field, id string) (Field, bool) {
	i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == id })
	if i < 0 {
		return Field{}, false
	}
	return fields[i], true
}

// Action finds an action of the section (key "") or of one of its records. A
// single section's actions are found either way.
func (s Section) Action(key, id string) (Action, bool) {
	match := func(a Action) bool { return a.ID == id }
	if key == "" {
		if i := slices.IndexFunc(s.Actions, match); i >= 0 {
			return s.Actions[i], true
		}
	}
	if r, ok := s.Record(key); ok {
		if i := slices.IndexFunc(r.Actions, match); i >= 0 {
			return r.Actions[i], true
		}
	}
	return Action{}, false
}

// Check rejects a value its field does not allow. Control characters are never
// allowed, so a value can not add lines to a file it ends up in.
func (f Field) Check(value string) error {
	if strings.ContainsFunc(value, unicode.IsControl) || !validText(value) {
		return Errorf(f.ID, "%s must not contain line breaks or control characters", f.Title)
	}
	if value == "" {
		if f.Required {
			return Errorf(f.ID, "%s is required", f.Title)
		}
		if f.Kind == Text || f.Kind == Secret {
			return nil
		}
	}
	switch f.Kind {
	case Switch:
		if value != On && value != Off {
			return Errorf(f.ID, "%s must be on or off", f.Title)
		}
	case Number:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < f.Min || (f.Max != 0 && n > f.Max) {
			return Errorf(f.ID, "%s must be a number from %d to %d", f.Title, f.Min, f.Max)
		}
	case Choice:
		if !slices.ContainsFunc(f.Options, func(o Option) bool { return o.Value == value }) {
			return Errorf(f.ID, "%q is not one of the choices for %s", value, f.Title)
		}
	}
	return nil
}

func validText(s string) bool { return strings.ToValidUTF8(s, "") == s }

// Check checks values against fields: each is known, settable and allowed, and
// with complete set, every required field is there.
func Check(fields []Field, values Values, complete bool) error {
	for id := range values {
		f, ok := FindField(fields, id)
		if !ok {
			return Errorf(id, "there is no setting %q here", id)
		}
		if f.ReadOnly {
			return Errorf(id, "%s can not be changed", f.Title)
		}
	}
	for _, f := range fields {
		value, given := values[f.ID]
		if !given && (!complete || !f.Required) {
			continue
		}
		if err := f.Check(value); err != nil {
			return err
		}
	}
	return nil
}
