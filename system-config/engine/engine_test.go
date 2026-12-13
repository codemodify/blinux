package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// fake is a machine with a network link, and users.
type fake struct {
	mu    sync.Mutex
	link  Values
	users map[string]Values
	fail  error
}

func newFake() *fake {
	return &fake{link: Values{"method": "automatic", "address": "", "state": "up"}, users: map[string]Values{"ann": {"admin": On}}}
}
func (f *fake) About() Area { return Area{ID: "net", Title: "Network"} }
func (f *fake) Read(context.Context) ([]Section, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	users := Section{ID: "users", Title: "Users", List: true, Export: true, Add: "add", KeyField: "name",
		Fields:  []Field{{ID: "admin", Title: "Administrator", Kind: Switch}, {ID: "pin", Title: "PIN", Kind: Secret}},
		Actions: []Action{{ID: "add", Title: "Add", Fields: []Field{{ID: "name", Title: "Name", Kind: Text, Required: true}, {ID: "admin", Title: "Administrator", Kind: Switch}}}}}
	for name, v := range f.users {
		users.Records = append(users.Records, Record{Key: name, Title: name, Values: maps.Clone(v), Actions: []Action{{ID: "remove", Title: "Remove"}}})
	}
	return []Section{{ID: "link", Title: "Link", KeepWithin: 60, Fields: []Field{
		{ID: "method", Title: "Method", Kind: Choice, Options: Options("automatic", "manual")},
		{ID: "address", Title: "Address", Kind: Text}, {ID: "state", Title: "State", Kind: Text, ReadOnly: true}},
		Records: []Record{{Values: maps.Clone(f.link)}}}, users}, nil
}
func (f *fake) Apply(_ context.Context, c Change) (*Request, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.Section == "link" {
		maps.Copy(f.link, c.Values)
		err := f.fail
		f.fail = nil
		return nil, err
	}
	switch c.Action {
	case "add":
		f.users[c.Values["name"]] = Values{"admin": c.Values["admin"]}
		return &Request{Area: "net", Section: "users", Key: c.Values["name"], Action: "remove"}, nil
	case "remove":
		delete(f.users, c.Key)
		fmt.Fprintln(c.Output, "removed")
		return nil, nil
	}
	f.users[c.Key] = Values{"admin": c.Values["admin"]}
	return nil, nil
}
func (f *fake) get(id string) string { f.mu.Lock(); defer f.mu.Unlock(); return f.link[id] }

func open(t *testing.T, dir string, f *fake) *Engine {
	t.Helper()
	e, err := New(dir, f)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

var ctx = context.Background()

func manual(address string) Request {
	return Request{Area: "net", Section: "link", Values: Values{"method": "manual", "address": address}}
}

func TestUnkeptChangeIsReversed(t *testing.T) {
	f := newFake()
	e := open(t, t.TempDir(), f)
	p, err := e.Apply(ctx, "ann", manual("192.0.2.1/24"), nil)
	if err != nil || p == nil || f.get("method") != "manual" {
		t.Fatal(p, err, f.link)
	}
	if _, err = e.Apply(ctx, "ann", manual("192.0.2.2/24"), nil); code(err) != Waiting {
		t.Fatalf("a second change was accepted before the first was kept: %v", err)
	}
	e.expire(p.ID)
	if f.get("method") != "automatic" || f.get("address") != "" || e.Pending() != nil || !e.History()[0].Undone {
		t.Fatal(f.link, e.Pending(), e.History())
	}
}

func TestKeptChangeStaysAndUndoReversesIt(t *testing.T) {
	f := newFake()
	e := open(t, t.TempDir(), f)
	p, _ := e.Apply(ctx, "ann", manual("192.0.2.1/24"), nil)
	if err := e.Keep(); err != nil {
		t.Fatal(err)
	}
	e.expire(p.ID)
	if f.get("method") != "manual" {
		t.Fatal("a kept change was reversed")
	}
	f.link["address"] = "192.0.2.9/24" // changed elsewhere
	if err := e.Undo(ctx, 0, false); code(err) != ByHand {
		t.Fatalf("undo did not notice a later change: %v", err)
	}
	if err := e.Undo(ctx, 0, true); err != nil || f.get("method") != "automatic" {
		t.Fatal(err, f.link)
	}
}

func TestCrashWhileWaitingIsReversedAtStart(t *testing.T) {
	f, dir := newFake(), t.TempDir()
	e := open(t, dir, f)
	e.now = func() time.Time { return time.Now().Add(-time.Hour) }
	if _, err := e.Apply(ctx, "ann", manual("192.0.2.1/24"), nil); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.timer.Stop() // the process is gone
	e.mu.Unlock()
	e = open(t, dir, f)
	for deadline := time.Now().Add(5 * time.Second); e.Pending() != nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not reversed after a restart")
		}
	}
	if f.get("method") != "automatic" {
		t.Fatal(f.link)
	}
}

func TestFailedChangeIsPutBack(t *testing.T) {
	f := newFake()
	f.fail = errors.New("no such address")
	e := open(t, t.TempDir(), f)
	if _, err := e.Apply(ctx, "ann", manual("192.0.2.1/24"), nil); err == nil {
		t.Fatal("no error")
	}
	if f.get("method") != "automatic" || e.Pending() != nil || len(e.History()) != 0 {
		t.Fatal(f.link, e.Pending(), e.History())
	}
}

func TestActionsAndSecrets(t *testing.T) {
	f, dir := newFake(), t.TempDir()
	e := open(t, dir, f)
	add := Request{Area: "net", Section: "users", Action: "add", Values: Values{"name": "bob", "admin": Off}}
	if _, err := e.Apply(ctx, "ann", add, nil); err != nil || f.users["bob"] == nil {
		t.Fatal(err)
	}
	if err := e.Undo(ctx, 0, false); err != nil || f.users["bob"] != nil {
		t.Fatal(err, f.users)
	}
	secret := Request{Area: "net", Section: "users", Key: "ann", Values: Values{"pin": "hunter2"}}
	if _, err := e.Apply(ctx, "ann", secret, nil); err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(filepath.Join(dir, "history.json"))
	if strings.Contains(string(text), "hunter2") {
		t.Fatal("a secret was recorded")
	}
}

func TestBadRequestsChangeNothing(t *testing.T) {
	f := newFake()
	e := open(t, t.TempDir(), f)
	for _, r := range []Request{
		{Area: "nope"}, {Area: "net", Section: "nope"}, {Area: "net", Section: "users", Key: "zed", Values: Values{"admin": On}},
		{Area: "net", Section: "link", Values: Values{"method": "magic"}},
		{Area: "net", Section: "link", Values: Values{"address": "a\nDHCP=no"}},
		{Area: "net", Section: "link", Values: Values{"state": "down"}},
		{Area: "net", Section: "link", Values: Values{"other": "x"}},
		{Area: "net", Section: "users", Action: "add", Values: Values{"admin": On}},
		{Area: "net", Section: "users", Action: "remove"},
	} {
		if _, err := e.Apply(ctx, "ann", r, nil); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	if len(e.History()) != 0 || len(f.users) != 1 || e.Pending() != nil {
		t.Fatal(e.History(), f.users)
	}
}

func TestSetupMovesToAnotherMachine(t *testing.T) {
	a, b := newFake(), newFake()
	a.users["bob"] = Values{"admin": Off, "pin": "1234"}
	b.users["ann"]["admin"] = Off
	from, to := open(t, t.TempDir(), a), open(t, t.TempDir(), b)
	area, _ := from.Read(ctx, "net")
	setup := Export([]Area{area})
	if _, ok := setup.Areas["net"]["link"]; ok || setup.Areas["net"]["users"]["bob"]["pin"] != "" {
		t.Fatal("exported what is not for export", setup)
	}
	setup.Areas["other"] = nil
	here, _ := to.Read(ctx, "net")
	requests, notes, err := Import(setup, []Area{here})
	if err != nil || len(requests) != 2 || len(notes) != 1 {
		t.Fatal(requests, notes, err)
	}
	for _, r := range requests {
		if _, err := to.Apply(ctx, "ann", r, nil); err != nil {
			t.Fatal(err)
		}
	}
	if b.users["ann"]["admin"] != On || b.users["bob"]["admin"] != Off {
		t.Fatal(b.users)
	}
}

func code(err error) string {
	var known *Error
	if errors.As(err, &known) {
		return known.Code
	}
	return ""
}
