package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/rpc"
	. "github.com/codemodify/baselinelinux/system-config/settings"
	ui "goframework.io/terminal-ui"
	"goframework.io/terminal-ui/uitest"
)

// machine has a clock, and Wi-Fi networks.
type machine struct {
	mu     sync.Mutex
	clock  Values
	joined string
	guard  int
}

func (m *machine) About() Area { return Area{ID: "time", Title: "Date and time"} }
func (m *machine) Read(context.Context) ([]Section, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	zones := []string{"UTC"}
	for i := range 40 {
		zones = append(zones, fmt.Sprintf("Europe/City%02d", i))
	}
	zones = append(zones, "Europe/Paris")
	wifi := Section{ID: "wifi", Title: "Wi-Fi networks", List: true, Fields: []Field{{ID: "state", Title: "State", Kind: Text, ReadOnly: true}}}
	for _, n := range []string{"Home", "Evil\x1b[2J"} {
		state := ""
		if m.joined == n {
			state = "connected"
		}
		wifi.Records = append(wifi.Records, Record{Key: n, Title: n, Values: Values{"state": state}, Actions: []Action{
			{ID: "join", Title: "Connect", Fields: []Field{{ID: "password", Title: "Password", Kind: Secret, Required: true}}}}})
	}
	return []Section{{ID: "clock", Title: "Clock", KeepWithin: m.guard, Fields: []Field{{ID: "now", Title: "Now", Kind: Text, ReadOnly: true},
		{ID: "zone", Title: "Time zone", Kind: Choice, Required: true, Options: Options(zones...)}, {ID: "automatic", Title: "Automatic", Kind: Switch}},
		Records: []Record{{Values: maps.Clone(m.clock)}},
		Actions: []Action{{ID: "update", Title: "Update", Confirm: "Really update?", Long: true}}}, wifi}, nil
}
func (m *machine) Apply(_ context.Context, c Change) (*Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch c.Action {
	case "":
		maps.Copy(m.clock, c.Values)
	case "join":
		if c.Values["password"] != "right one" {
			return nil, Errorf("password", "could not connect")
		}
		m.joined = c.Key
	case "update":
		fmt.Fprintln(c.Output, "downloading things")
	}
	return nil, nil
}
func (m *machine) zone() string { m.mu.Lock(); defer m.mu.Unlock(); return m.clock["zone"] }

func start(t *testing.T, guard int) (*machine, *window, *uitest.Driver) {
	m := &machine{clock: Values{"now": "noon", "zone": "UTC", "automatic": On}, guard: guard}
	e, err := engine.New(t.TempDir(), m)
	if err != nil {
		t.Fatal(err)
	}
	w := newWindow()
	w.service = rpc.Local{Engine: e}
	d := uitest.NewDriver(t, uitest.Size(100, 32), uitest.WithOptions(ui.Options{}))
	w.app = d.App
	w.start()
	d.Start(w.root)
	see(t, d, "Time zone", "UTC")
	return m, w, d
}

func see(t *testing.T, d *uitest.Driver, texts ...string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		d.Settle()
		screen := d.Screen()
		if !slices.ContainsFunc(texts, func(s string) bool { return !strings.Contains(screen, s) }) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the screen does not show %q:\n%s", texts, screen)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func gone(t *testing.T, d *uitest.Driver, text string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); strings.Contains(d.Screen(), text); d.Settle() {
		if time.Now().After(deadline) {
			t.Fatalf("the screen still shows %q:\n%s", text, d.Screen())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestChangeASettingByKeyboard(t *testing.T) {
	m, _, d := start(t, 0)
	d.Press("enter") // into the page: "Change…"
	d.Press("enter")
	see(t, d, "Apply", "Cancel")
	d.Press("enter") // the time zone's list
	see(t, d, "Type to search")
	d.Type("paris")
	gone(t, d, "City01")
	t.Log("\n" + d.Screen())
	d.Press("enter")
	see(t, d, "│  Europe/Paris")
	d.Press("ctrl+s")
	gone(t, d, "Apply")
	if m.zone() != "Europe/Paris" {
		t.Fatal(m.zone())
	}
	t.Log("\n" + d.Screen())
	d.Press("f2")
	see(t, d, "Changes: Enter undoes one", "Time zone → Europe/Paris")
	d.Press("enter")
	see(t, d, "Undo this change?")
	d.Press("enter")
	gone(t, d, "Undo this change?")
	see(t, d, "Undone")
	if m.zone() != "UTC" {
		t.Fatal(m.zone())
	}
}

func TestRiskyChange(t *testing.T) {
	m, w, d := start(t, 30)
	change := func() {
		w.apply(Request{Area: "time", Section: "clock", Values: Values{"zone": "Europe/Paris"}}, "Clock", false, nil)
		see(t, d, "Keep this change?", "reversed in")
	}
	change()
	t.Log("\n" + d.Screen())
	d.Press("escape")
	gone(t, d, "Keep this change?")
	see(t, d, "UTC")
	if m.zone() != "UTC" {
		t.Fatal(m.zone())
	}
	change()
	d.Press("enter") // Keep is the main answer
	gone(t, d, "Keep this change?")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		d.Settle()
		_, pending, _ := w.service.History(context.Background())
		if pending == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not kept", pending)
		}
	}
	if m.zone() != "Europe/Paris" {
		t.Fatal(m.zone())
	}
}

func TestWrongPasswordStaysInTheForm(t *testing.T) {
	m, w, d := start(t, 0)
	if strings.Contains(d.Screen(), "\x1b") {
		t.Fatal("a network's name acts on the terminal")
	}
	ui.NodeOf(w.app.Find("rows/wifi")).Focus()
	d.Press("enter")
	see(t, d, "Connect")
	d.Press("enter")
	see(t, d, "Password")
	d.Type("wrong")
	d.Press("enter")
	see(t, d, "Could not connect")
	t.Log("\n" + d.Screen())
	d.Press("ctrl+u")
	d.Type("right one")
	d.Press("enter")
	gone(t, d, "Could not connect")
	see(t, d, "connected")
	if m.joined != "Home" {
		t.Fatal(m.joined)
	}
}

func TestLongActionShowsItsOutput(t *testing.T) {
	_, w, d := start(t, 0)
	ui.NodeOf(w.app.Find("action/clock/update")).Focus()
	d.Press("enter")
	see(t, d, "Really update?")
	d.Press("tab", "enter")
	see(t, d, "downloading things", "Update: done")
	t.Log("\n" + d.Screen())
}

func TestAskingForThePassword(t *testing.T) {
	_, w, d := start(t, 0)
	got := make(chan string, 1)
	ask := func() {
		go func() {
			b, ok := w.askPassword(context.Background(), "Password for ann")
			got <- fmt.Sprintf("%s %t", b, ok)
		}()
		see(t, d, "Password for ann")
	}
	ask()
	d.Type("pw")
	if strings.Contains(d.Screen(), "pw") {
		t.Fatal("the password shows")
	}
	d.Press("enter")
	if s := <-got; s != "pw true" {
		t.Fatal(s)
	}
	gone(t, d, "Password for ann")
	ask()
	d.Press("escape")
	if s := <-got; s != " false" {
		t.Fatal(s)
	}
}

func TestChangesFromOutside(t *testing.T) {
	m, _, d := start(t, 0)
	m.mu.Lock()
	m.clock["now"] = "midnight"
	m.mu.Unlock()
	see(t, d, "midnight")
}
