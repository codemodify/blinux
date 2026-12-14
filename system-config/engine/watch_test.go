package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

func TestWatch(t *testing.T) {
	f := newFake()
	e := open(t, t.TempDir(), f)
	e.look = time.Hour // only what the engine does itself is noticed
	if err := e.Watch(ctx, "nothing", nil); err == nil {
		t.Fatal("watched an area that is not there")
	}
	type watcher struct {
		seen chan string
		stop context.CancelFunc
		done chan error
	}
	start := func() watcher {
		c, stop := context.WithCancel(ctx)
		w := watcher{make(chan string, 9), stop, make(chan error, 1)}
		go func() {
			w.done <- e.Watch(c, "net", func(a Area) { w.seen <- a.Sections[0].Records[0].Values["address"] })
		}()
		return w
	}
	next := func(w watcher, want string) {
		t.Helper()
		select {
		case got := <-w.seen:
			if got != want {
				t.Fatalf("saw %q, not %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("never saw %q", want)
		}
	}
	a := start()
	next(a, "")
	b := start()
	next(b, "")
	if _, err := e.Apply(ctx, "ann", manual("10.0.0.2"), nil); err != nil {
		t.Fatal(err)
	}
	next(a, "10.0.0.2")
	next(b, "10.0.0.2")
	b.stop()
	if err := <-b.done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := e.Undo(ctx, 0, false); err != nil {
		t.Fatal(err)
	}
	next(a, "")
	select {
	case again := <-a.seen:
		t.Fatalf("told %q though nothing changed", again)
	case <-time.After(50 * time.Millisecond):
	}
	a.stop()
	<-a.done
	e.watching.Lock()
	if len(e.watched) != 0 {
		t.Fatal("nobody watches, yet it goes on")
	}
	e.watching.Unlock()

	e = open(t, t.TempDir(), f)
	e.look = time.Millisecond // and now a change from outside
	c := start()
	next(c, "")
	f.mu.Lock()
	f.link["address"] = "10.0.0.3"
	f.mu.Unlock()
	next(c, "10.0.0.3")
	c.stop()
	<-c.done
}
