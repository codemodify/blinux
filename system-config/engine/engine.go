// Package engine applies changes to settings: it checks them, records how to
// undo them, and reverses a risky one that nobody confirms.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/codemodify/baselinelinux/system-config/settings"
)

// Entry is a change that was made.
type Entry struct {
	ID    int       `json:"id"`
	Time  time.Time `json:"time"`
	User  string    `json:"user"`
	Title string    `json:"title"`
	// Undo reverses the change; nil when that is not possible.
	Undo *settings.Request `json:"undo,omitempty"`
	// After holds the values the change set, to notice later changes to them.
	After  settings.Values `json:"after,omitempty"`
	Undone bool            `json:"undone,omitempty"`
}

// Pending is a change that is reversed at Until unless somebody keeps it.
type Pending struct {
	ID    int       `json:"id"`
	Title string    `json:"title"`
	Until time.Time `json:"until"`
}

type state struct {
	Next    int      `json:"next"`
	History []Entry  `json:"history"`
	Pending *Pending `json:"pending,omitempty"`
}

const historyLength = 200

type Engine struct {
	parts []settings.Part
	path  string
	now   func() time.Time

	// One change at a time per area: a system update must not hold up others.
	areas map[string]*sync.Mutex

	mu    sync.Mutex // guards what follows
	state state
	timer *time.Timer

	watching sync.Mutex // guards watched
	watched  map[string]*watch
	look     time.Duration
}

// New opens the engine's record in dir. A change that was waiting to be kept
// when the engine last stopped is reversed at its time, or now if that passed.
func New(dir string, parts ...settings.Part) (*Engine, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	e := &Engine{parts: parts, path: filepath.Join(dir, "history.json"), now: time.Now, areas: map[string]*sync.Mutex{}, watched: map[string]*watch{}, look: lookEvery}
	for _, p := range parts {
		e.areas[p.About().ID] = &sync.Mutex{}
	}
	e.state.Next = 1
	text, err := os.ReadFile(e.path)
	if err == nil {
		err = json.Unmarshal(text, &e.state)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reading the record of changes: %w", err)
	}
	if e.state.Pending != nil {
		e.mu.Lock() // its time may have passed, and then it starts at once
		defer e.mu.Unlock()
		e.schedule()
	}
	return e, nil
}

func (e *Engine) part(area string) (settings.Part, error) {
	for _, p := range e.parts {
		if p.About().ID == area {
			return p, nil
		}
	}
	return nil, settings.Errorf("", "there are no %q settings on this machine", area)
}

// Areas lists the areas, without their sections.
func (e *Engine) Areas() []settings.Area {
	out := make([]settings.Area, len(e.parts))
	for i, p := range e.parts {
		out[i] = p.About()
	}
	return out
}

// Read returns an area with its current values.
func (e *Engine) Read(ctx context.Context, area string) (settings.Area, error) {
	p, err := e.part(area)
	if err != nil {
		return settings.Area{}, err
	}
	a := p.About()
	a.Sections, err = p.Read(ctx)
	return a, err
}

// Apply makes a change for user. Progress goes to output, which may be nil. It
// returns the pending confirmation when the change needs one.
func (e *Engine) Apply(ctx context.Context, user string, request settings.Request, output io.Writer) (*Pending, error) {
	p, err := e.part(request.Area)
	if err != nil {
		return nil, err
	}
	lock := e.areas[request.Area]
	if !lock.TryLock() {
		return nil, &settings.Error{Code: settings.Waiting, Message: "another change to " + p.About().Title + " is still running"}
	}
	defer e.changed()
	defer lock.Unlock()
	_, pending, err := e.apply(ctx, p, user, request, output, true)
	return pending, err
}

// apply runs with the area locked. record is false for an undo.
func (e *Engine) apply(ctx context.Context, p settings.Part, user string, request settings.Request, output io.Writer, record bool) (*Entry, *Pending, error) {
	if output == nil {
		output = io.Discard
	}
	about := p.About()
	sections, err := p.Read(ctx)
	if err != nil {
		return nil, nil, err
	}
	about.Sections = sections
	section, ok := about.Section(request.Section)
	if !ok {
		return nil, nil, settings.Errorf("", "%s has no section %q", about.Title, request.Section)
	}
	current, found := section.Record(request.Key)
	if !found && (request.Key != "" || request.Action == "") {
		return nil, nil, settings.Errorf("", "%s has no %q", section.Title, request.Key)
	}
	change := settings.Change{Request: request, Before: current.Values, Output: output}
	entry := Entry{User: user}
	if request.Action == "" {
		given := maps.Clone(request.Values)
		maps.DeleteFunc(given, func(id, v string) bool { return current.Values[id] == v })
		if len(given) == 0 {
			return nil, nil, nil
		}
		if err = settings.Check(section.Fields, given, false); err != nil {
			return nil, nil, err
		}
		change.Values = settings.Values{}
		before := settings.Values{}
		for _, f := range section.Fields {
			v, ok := given[f.ID]
			if !ok {
				v = current.Values[f.ID]
			} else if f.Kind != settings.Secret {
				before[f.ID] = current.Values[f.ID]
			}
			if !f.ReadOnly {
				change.Values[f.ID] = v
			}
		}
		entry.Title = describe(about, section, current, given)
		entry.Undo = &settings.Request{Area: request.Area, Section: request.Section, Key: request.Key, Values: before}
		entry.After = settings.Values{}
		for id := range before {
			entry.After[id] = given[id]
		}
	} else {
		action, ok := section.Action(request.Key, request.Action)
		if !ok {
			return nil, nil, settings.Errorf("", "%q is not possible here now", request.Action)
		}
		if err = settings.Check(action.Fields, request.Values, true); err != nil {
			return nil, nil, err
		}
		if change.Values == nil {
			change.Values = settings.Values{}
		}
		entry.Title = about.Title + ": " + action.Title
		if current.Title != "" {
			entry.Title += " (" + current.Title + ")"
		} else if v := request.Values[section.KeyField]; section.KeyField != "" && v != "" {
			entry.Title += " (" + v + ")"
		}
	}

	guarded := record && section.KeepWithin > 0
	if guarded && request.Action == "" {
		// Written first, so that a crash in the middle is reversed as well.
		if err = e.guard(&entry, section.KeepWithin); err != nil {
			return nil, nil, err
		}
	} else if guarded {
		if err = e.free(); err != nil {
			return nil, nil, err
		}
	}
	undo, err := p.Apply(ctx, change)
	if err != nil {
		if entry.ID != 0 {
			err = errors.Join(err, e.withdraw(p, entry))
		}
		return nil, nil, err
	}
	if request.Action != "" {
		entry.Undo = undo
		if guarded && undo != nil {
			if err = e.guard(&entry, section.KeepWithin); err != nil {
				return nil, nil, err
			}
		}
	}
	if !record {
		return &entry, nil, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if entry.ID == 0 {
		e.add(&entry)
		return &entry, nil, e.save()
	}
	return &entry, e.state.Pending, nil
}

func describe(area settings.Area, section settings.Section, record settings.Record, given settings.Values) string {
	title := area.Title
	if section.List {
		title += " (" + record.Title + ")"
	}
	for i, f := range slices.DeleteFunc(slices.Clone(section.Fields), func(f settings.Field) bool { _, ok := given[f.ID]; return !ok }) {
		separator := ", "
		if i == 0 {
			separator = ": "
		}
		title += separator + f.Title
		if f.Kind != settings.Secret {
			title += " → " + f.Show(given[f.ID])
		}
	}
	return title
}

// add records an entry; the caller holds mu and saves.
func (e *Engine) add(entry *Entry) {
	entry.ID, entry.Time = e.state.Next, e.now().UTC()
	e.state.Next++
	e.state.History = append(e.state.History, *entry)
	if extra := len(e.state.History) - historyLength; extra > 0 {
		e.state.History = slices.Delete(e.state.History, 0, extra)
	}
}

func (e *Engine) free() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.freeLocked()
}

func (e *Engine) freeLocked() error {
	if e.state.Pending != nil {
		return &settings.Error{Code: settings.Waiting, Message: "first keep or undo the last change: " + e.state.Pending.Title}
	}
	return nil
}

// guard records an entry that is undone unless it is kept in time.
func (e *Engine) guard(entry *Entry, seconds int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.freeLocked(); err != nil {
		return err
	}
	e.add(entry)
	e.state.Pending = &Pending{ID: entry.ID, Title: entry.Title, Until: e.now().UTC().Add(time.Duration(seconds) * time.Second)}
	e.schedule()
	return e.save()
}

// withdraw puts back what a failed change may have altered, and forgets it.
func (e *Engine) withdraw(p settings.Part, entry Entry) error {
	_, _, err := e.apply(context.Background(), p, entry.User, *entry.Undo, nil, false)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.History = slices.DeleteFunc(e.state.History, func(h Entry) bool { return h.ID == entry.ID })
	if e.state.Pending != nil && e.state.Pending.ID == entry.ID {
		e.clearPending()
	}
	return errors.Join(err, e.save())
}

func (e *Engine) clearPending() {
	e.state.Pending = nil
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
}

func (e *Engine) schedule() {
	id := e.state.Pending.ID
	e.timer = time.AfterFunc(e.state.Pending.Until.Sub(e.now()), func() { e.expire(id) })
}

// expire undoes a change nobody kept. The machine may be busy or not ready right
// after a start, so a failure is tried again for some minutes.
func (e *Engine) expire(id int) {
	for try := 1; ; try++ {
		e.mu.Lock()
		waiting := e.state.Pending != nil && e.state.Pending.ID == id
		e.mu.Unlock()
		if !waiting {
			return
		}
		err := e.Undo(context.Background(), id, true)
		if err == nil {
			return
		}
		fmt.Fprintln(os.Stderr, "system-config: reversing an unconfirmed change:", err)
		if try == 30 {
			e.mu.Lock()
			e.clearPending()
			_ = e.save()
			e.mu.Unlock()
			return
		}
		time.Sleep(retryDelay)
	}
}

var retryDelay = 10 * time.Second

// Pending returns the change waiting to be kept, or nil.
func (e *Engine) Pending() *Pending {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state.Pending
}

// Keep accepts the change waiting for it.
func (e *Engine) Keep() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state.Pending == nil {
		return settings.Errorf("", "no change is waiting to be kept")
	}
	e.clearPending()
	return e.save()
}

// History returns the recorded changes, the newest first.
func (e *Engine) History() []Entry {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := slices.Clone(e.state.History)
	slices.Reverse(out)
	return out
}

// Undo reverses a change: the one named, or for 0 the newest that can be
// undone. If its values changed again since, replace is needed.
func (e *Engine) Undo(ctx context.Context, id int, replace bool) error {
	e.mu.Lock()
	i := len(e.state.History) - 1
	for ; i >= 0; i-- {
		h := e.state.History[i]
		if h.ID == id || (id == 0 && h.Undo != nil && !h.Undone) {
			break
		}
	}
	if i < 0 {
		e.mu.Unlock()
		return settings.Errorf("", "there is no such change to undo")
	}
	entry := e.state.History[i]
	e.mu.Unlock()
	if entry.Undone {
		return settings.Errorf("", "this change is already undone")
	}
	if entry.Undo == nil {
		return settings.Errorf("", "this change can not be undone: %s", entry.Title)
	}
	p, err := e.part(entry.Undo.Area)
	if err != nil {
		return err
	}
	lock := e.areas[entry.Undo.Area]
	lock.Lock()
	defer e.changed()
	defer lock.Unlock()
	if !replace && entry.After != nil {
		sections, err := p.Read(ctx)
		if err != nil {
			return err
		}
		section, _ := settings.Area{Sections: sections}.Section(entry.Undo.Section)
		record, _ := section.Record(entry.Undo.Key)
		for id, v := range entry.After {
			if record.Values[id] != v {
				return &settings.Error{Code: settings.ByHand, Message: "this was changed again since: " + entry.Title}
			}
		}
	}
	request := *entry.Undo
	request.Replace = replace
	if _, _, err = e.apply(ctx, p, entry.User, request, nil, false); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.state.History {
		if e.state.History[i].ID == entry.ID {
			e.state.History[i].Undone = true
		}
	}
	if e.state.Pending != nil && e.state.Pending.ID == entry.ID {
		e.clearPending()
	}
	return e.save()
}

func (e *Engine) save() error {
	text, err := json.MarshalIndent(e.state, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(e.path, append(text, '\n'), 0o600)
}

// WriteFile replaces a file in one step, so that a crash leaves the old or the
// new contents, never a part.
func WriteFile(path string, content []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(content)
	err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close())
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
