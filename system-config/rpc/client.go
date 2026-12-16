package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os/user"
	"slices"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/settings"
)

// Remote is a settings service: the machine's or the user's.
type Remote struct {
	Path string
	// Ask puts the service's question for a password to the person; ok is false when
	// they give up. Without it, changes that need a password are refused.
	Ask func(ctx context.Context, question string) (answer []byte, ok bool)
}

// stream sends a request and gives each reply to heard until that is satisfied.
func (r Remote) stream(ctx context.Context, q request, heard func(reply) bool) error {
	var dialer net.Dialer
	c, err := dialer.DialContext(ctx, "unix", r.Path)
	if err != nil {
		return errors.New("the settings service is not running (system-configd): " + err.Error())
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if err = json.NewEncoder(c).Encode(q); err != nil {
		return err
	}
	in := json.NewDecoder(c)
	for {
		var a reply
		if err = in.Decode(&a); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("the settings service stopped answering")
		}
		if a.Error != nil {
			return a.Error
		}
		if a.Ask != "" {
			var back answer
			if r.Ask == nil {
				back.Cancel = true
			} else if password, ok := r.Ask(ctx, a.Ask); ok {
				back.Answer = password
			} else {
				back.Cancel = true
			}
			err = json.NewEncoder(c).Encode(back)
			clear(back.Answer)
			if err != nil {
				return err
			}
			continue
		}
		if heard(a) {
			return nil
		}
	}
}

func (r Remote) call(ctx context.Context, q request, progress func(string)) (last reply, err error) {
	err = r.stream(ctx, q, func(a reply) bool {
		if a.Output == "" {
			last = a
			return true
		}
		if progress != nil {
			progress(a.Output)
		}
		return false
	})
	return last, err
}

func (r Remote) change(ctx context.Context, q request, progress func(string)) (reply, error) {
	return r.call(ctx, q, progress)
}

func (r Remote) Areas(ctx context.Context) ([]settings.Area, error) {
	a, err := r.call(ctx, request{Op: "areas"}, nil)
	return a.Areas, err
}

func (r Remote) Read(ctx context.Context, area string) (settings.Area, error) {
	a, err := r.call(ctx, request{Op: "read", Area: area}, nil)
	if err != nil {
		return settings.Area{}, err
	}
	if len(a.Areas) != 1 {
		return settings.Area{}, errors.New("the settings service sent no area")
	}
	return a.Areas[0], nil
}

func (r Remote) Watch(ctx context.Context, area string, show func(settings.Area)) error {
	return r.stream(ctx, request{Op: "watch", Area: area}, func(a reply) bool {
		if len(a.Areas) == 1 {
			show(a.Areas[0])
		}
		return false
	})
}

func (r Remote) Apply(ctx context.Context, change settings.Request, progress func(string)) (*engine.Pending, error) {
	a, err := r.change(ctx, request{Op: "apply", Change: &change}, progress)
	return a.Pending, err
}

func (r Remote) Keep(ctx context.Context) error {
	_, err := r.change(ctx, request{Op: "keep"}, nil)
	return err
}

func (r Remote) Undo(ctx context.Context, id int, replace bool) error {
	_, err := r.change(ctx, request{Op: "undo", ID: id, Replace: replace}, nil)
	return err
}

func (r Remote) History(ctx context.Context) ([]engine.Entry, *engine.Pending, error) {
	a, err := r.call(ctx, request{Op: "history"}, nil)
	return a.History, a.Pending, err
}

// Local is an engine in this process, for what belongs to the user: sound, apps.
type Local struct{ Engine *engine.Engine }

func (l Local) Areas(context.Context) ([]settings.Area, error) { return l.Engine.Areas(), nil }
func (l Local) Read(ctx context.Context, area string) (settings.Area, error) {
	return l.Engine.Read(ctx, area)
}
func (l Local) Watch(ctx context.Context, area string, show func(settings.Area)) error {
	return l.Engine.Watch(ctx, area, show)
}
func (l Local) Apply(ctx context.Context, change settings.Request, progress func(string)) (*engine.Pending, error) {
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	return l.Engine.Apply(ctx, name, change, writer(progress))
}
func (l Local) Keep(context.Context) error { return l.Engine.Keep() }
func (l Local) Undo(ctx context.Context, id int, replace bool) error {
	return l.Engine.Undo(ctx, id, replace)
}
func (l Local) History(context.Context) ([]engine.Entry, *engine.Pending, error) {
	return l.Engine.History(), l.Engine.Pending(), nil
}

type writer func(string)

func (w writer) Write(b []byte) (int, error) {
	if w != nil {
		w(string(b))
	}
	return len(b), nil
}

// Both shows the machine's settings and the user's as one. The user's changes
// have negative IDs.
type Both struct{ Machine, User Service }

func (b Both) Areas(ctx context.Context) ([]settings.Area, error) {
	machine, err := b.Machine.Areas(ctx)
	if err != nil {
		return nil, err
	}
	own, err := b.User.Areas(ctx)
	return append(machine, own...), err
}

// of is the service an area belongs to, and whether that is the user's.
func (b Both) of(ctx context.Context, area string) (Service, bool) {
	own, _ := b.User.Areas(ctx)
	if slices.ContainsFunc(own, func(a settings.Area) bool { return a.ID == area }) {
		return b.User, true
	}
	return b.Machine, false
}

func (b Both) Read(ctx context.Context, area string) (settings.Area, error) {
	service, _ := b.of(ctx, area)
	return service.Read(ctx, area)
}

func (b Both) Watch(ctx context.Context, area string, show func(settings.Area)) error {
	service, _ := b.of(ctx, area)
	return service.Watch(ctx, area, show)
}

func (b Both) Apply(ctx context.Context, change settings.Request, progress func(string)) (*engine.Pending, error) {
	// Only one change waits at a time, so that the question is always about it.
	_, waiting, err := b.History(ctx)
	if err != nil {
		return nil, err
	}
	if waiting != nil {
		return nil, &settings.Error{Code: settings.Waiting, Message: "first keep or undo the last change: " + waiting.Title}
	}
	service, users := b.of(ctx, change.Area)
	pending, err := service.Apply(ctx, change, progress)
	if users {
		pending = own(pending)
	}
	return pending, err
}

// own gives the user's waiting change its negative ID.
func own(p *engine.Pending) *engine.Pending {
	if p == nil {
		return nil
	}
	mine := *p
	mine.ID = -p.ID
	return &mine
}

func (b Both) Keep(ctx context.Context) error {
	if _, waiting, err := b.User.History(ctx); err == nil && waiting != nil {
		return b.User.Keep(ctx)
	}
	return b.Machine.Keep(ctx)
}

func (b Both) Undo(ctx context.Context, id int, replace bool) error {
	if id == 0 {
		history, _, err := b.History(ctx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(history, func(e engine.Entry) bool { return e.Undo != nil && !e.Undone })
		if i < 0 {
			return settings.Errorf("", "there is no change to undo")
		}
		id = history[i].ID
	}
	if id < 0 {
		return b.User.Undo(ctx, -id, replace)
	}
	return b.Machine.Undo(ctx, id, replace)
}

func (b Both) History(ctx context.Context) ([]engine.Entry, *engine.Pending, error) {
	machine, pending, err := b.Machine.History(ctx)
	if err != nil {
		return nil, nil, err
	}
	mine, waiting, err := b.User.History(ctx)
	for i := range mine {
		mine[i].ID = -mine[i].ID
	}
	if waiting != nil {
		pending = own(waiting)
	}
	return merge(machine, mine), pending, err
}

// merge joins two histories, newest first. Each keeps its own order, as the
// clock may have been set back between two changes; time only interleaves them.
func merge(a, b []engine.Entry) []engine.Entry {
	var all []engine.Entry
	for len(a) > 0 && len(b) > 0 {
		if b[0].Time.After(a[0].Time) {
			all, b = append(all, b[0]), b[1:]
		} else {
			all, a = append(all, a[0]), a[1:]
		}
	}
	return append(append(all, a...), b...)
}
