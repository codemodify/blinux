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

// Remote is the machine's settings service.
type Remote struct {
	Path string
	// Prepare runs before each request that needs an administrator's approval.
	Prepare func(ctx context.Context) error
}

func (r Remote) call(ctx context.Context, q request, progress func(string)) (reply, error) {
	var dialer net.Dialer
	c, err := dialer.DialContext(ctx, "unix", r.Path)
	if err != nil {
		return reply{}, errors.New("the settings service is not running (system-configd): " + err.Error())
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if err = json.NewEncoder(c).Encode(q); err != nil {
		return reply{}, err
	}
	in := json.NewDecoder(c)
	for {
		var a reply
		if err = in.Decode(&a); err != nil {
			if ctx.Err() != nil {
				return reply{}, ctx.Err()
			}
			return reply{}, errors.New("the settings service stopped answering")
		}
		if a.Output != "" {
			if progress != nil {
				progress(a.Output)
			}
			continue
		}
		if a.Error != nil {
			return reply{}, a.Error
		}
		return a, nil
	}
}

func (r Remote) change(ctx context.Context, q request, progress func(string)) (reply, error) {
	if r.Prepare != nil {
		if err := r.Prepare(ctx); err != nil {
			return reply{}, err
		}
	}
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

func (b Both) of(ctx context.Context, area string) Service {
	own, _ := b.User.Areas(ctx)
	if slices.ContainsFunc(own, func(a settings.Area) bool { return a.ID == area }) {
		return b.User
	}
	return b.Machine
}

func (b Both) Read(ctx context.Context, area string) (settings.Area, error) {
	return b.of(ctx, area).Read(ctx, area)
}

func (b Both) Apply(ctx context.Context, change settings.Request, progress func(string)) (*engine.Pending, error) {
	return b.of(ctx, change.Area).Apply(ctx, change, progress)
}

// Keep is for the machine: the user's own settings never cut off access.
func (b Both) Keep(ctx context.Context) error { return b.Machine.Keep(ctx) }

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
	own, _, err := b.User.History(ctx)
	for i := range own {
		own[i].ID = -own[i].ID
	}
	return merge(machine, own), pending, err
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
