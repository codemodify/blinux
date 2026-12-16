package rpc

import (
	"context"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/settings"
	"goframework.io/networking-connections/peer"
)

// risky has one setting that returns by itself unless it is kept.
type risky struct {
	id     string
	values settings.Values
}

func (r risky) About() settings.Area { return settings.Area{ID: r.id, Title: r.id} }
func (r risky) Read(context.Context) ([]settings.Section, error) {
	return []settings.Section{{ID: "s", Title: r.id, KeepWithin: 60, Fields: []settings.Field{{ID: "v", Title: "V", Kind: settings.Text}},
		Records: []settings.Record{{Values: maps.Clone(r.values)}}}}, nil
}
func (r risky) Apply(_ context.Context, c settings.Change) (*settings.Request, error) {
	maps.Copy(r.values, c.Values)
	return nil, nil
}

// service runs an engine behind a socket, for callers authorize lets through.
func service(t *testing.T, id string, authorize Authorize) (Service, settings.Values) {
	r := risky{id, settings.Values{"v": "old"}}
	e, err := engine.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go Serve(l, e, authorize)
	return Remote{Path: path}, r.values
}

func TestKeepingTheUsersChangeNeedsNoAdministrator(t *testing.T) {
	ctx, me := context.Background(), strconv.Itoa(os.Geteuid())
	allowed := false
	machine, theirs := service(t, "network", func(context.Context, peer.Peer, Intent, func(string) ([]byte, bool)) error {
		if !allowed {
			return errors.New("an administrator is needed")
		}
		return nil
	})
	user, mine := service(t, "screens", func(_ context.Context, who peer.Peer, _ Intent, _ func(string) ([]byte, bool)) error {
		if who.UID != me {
			return errors.New("not yours")
		}
		return nil
	})
	b := Both{Machine: machine, User: user}
	set := func(area, value string) (*engine.Pending, error) {
		return b.Apply(ctx, settings.Request{Area: area, Section: "s", Values: settings.Values{"v": value}}, nil)
	}
	p, err := set("screens", "new")
	if err != nil || p == nil || p.ID >= 0 {
		t.Fatal(p, err)
	}
	if _, shown, _ := b.History(ctx); shown == nil || shown.ID != p.ID {
		t.Fatal(shown)
	}
	var known *settings.Error
	allowed = true
	if _, err = set("network", "new"); !errors.As(err, &known) || known.Code != settings.Waiting {
		t.Fatal("two changes wait at once", err)
	}
	allowed = false
	if err = b.Keep(ctx); err != nil || mine["v"] != "new" {
		t.Fatal(err)
	}
	if p, err = set("screens", "newer"); err != nil {
		t.Fatal(err)
	}
	if err = b.Undo(ctx, p.ID, true); err != nil || mine["v"] != "new" {
		t.Fatal(err, mine)
	}
	if _, err = set("network", "new"); err == nil || theirs["v"] != "old" {
		t.Fatal("changed the machine without approval")
	}
	allowed = true
	if p, err = set("network", "new"); err != nil || p.ID <= 0 {
		t.Fatal(p, err)
	}
	if err = b.Keep(ctx); err != nil || theirs["v"] != "new" {
		t.Fatal(err)
	}
}

// A change that needs a password: the service asks over the connection, and the
// interface's answer reaches it; giving up refuses the change.
func TestAskForAPassword(t *testing.T) {
	ctx := context.Background()
	var got Intent
	machine, theirs := service(t, "network", func(_ context.Context, _ peer.Peer, w Intent, ask func(string) ([]byte, bool)) error {
		got = w
		for range 2 {
			if answer, ok := ask("Password for ann"); !ok {
				return errors.New("gave up")
			} else if string(answer) == "right" {
				return nil
			}
		}
		return errors.New("wrong")
	})
	var asked []string
	tries := []string{"wrong", "right"}
	r := machine.(Remote)
	r.Ask = func(_ context.Context, q string) ([]byte, bool) {
		asked = append(asked, q)
		a := tries[0]
		tries = tries[1:]
		return []byte(a), true
	}
	if _, err := r.Apply(ctx, settings.Request{Area: "network", Section: "s", Values: settings.Values{"v": "x"}}, nil); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[0] != "Password for ann" || got != (Intent{Op: "apply", Area: "network"}) || theirs["v"] != "x" {
		t.Fatalf("asked %q, intent %+v, values %v", asked, got, theirs)
	}
	r.Ask = nil // nobody to ask
	if err := r.Keep(ctx); err == nil || !strings.Contains(err.Error(), "gave up") {
		t.Fatal("without anyone to ask:", err)
	}
}
