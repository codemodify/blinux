package engine

import (
	"context"
	"reflect"
	"time"

	"github.com/codemodify/baselinelinux/system-config/settings"
)

// A watched area is read again this often, to notice what changed outside this
// engine: a device that was plugged in, a key that turned the sound down. One that
// is slow to read is read less often, so that watching costs little.
const (
	lookEvery = 2 * time.Second
	lookShare = 20 // at most 1/20 of the time goes into reading
)

// watch is an area somebody looks at. However many do, it is read once.
type watch struct {
	stop     context.CancelFunc
	wake     chan struct{}
	watchers map[*watcher]bool // whether it has been told anything
}

type watcher struct{ news chan news }

type news struct {
	area settings.Area
	err  error
}

func (w *watch) poke() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Watch calls show with the area as it is now, and again whenever it looks
// different, until ctx ends. A slow show misses steps between, never the last.
func (e *Engine) Watch(ctx context.Context, area string, show func(settings.Area)) error {
	p, err := e.part(area)
	if err != nil {
		return err
	}
	me := &watcher{news: make(chan news, 1)}
	e.watching.Lock()
	w := e.watched[area]
	if w == nil {
		run, stop := context.WithCancel(context.Background())
		w = &watch{stop: stop, wake: make(chan struct{}, 1), watchers: map[*watcher]bool{}}
		e.watched[area] = w
		go e.keepLooking(run, p, w)
	}
	w.watchers[me] = false
	e.watching.Unlock()
	w.poke()
	defer func() {
		e.watching.Lock()
		defer e.watching.Unlock()
		delete(w.watchers, me)
		if len(w.watchers) == 0 {
			w.stop()
			delete(e.watched, area)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case n := <-me.news:
			if n.err != nil {
				return n.err
			}
			show(n.area)
		}
	}
}

func (e *Engine) keepLooking(ctx context.Context, p settings.Part, w *watch) {
	var last settings.Area
	for {
		// Who came while the area was being read gets the next reading: this one
		// may be older than a change they made.
		var fresh []*watcher
		e.watching.Lock()
		for each, told := range w.watchers {
			if !told {
				fresh = append(fresh, each)
			}
		}
		e.watching.Unlock()
		begin := time.Now()
		now, err := e.Read(ctx, p.About().ID)
		took := time.Since(begin)
		if ctx.Err() != nil {
			return
		}
		e.watching.Lock()
		if err == nil && !reflect.DeepEqual(now, last) {
			last = now
			for each, told := range w.watchers {
				if told {
					each.tell(news{area: now})
				}
			}
		}
		for _, each := range fresh {
			if _, here := w.watchers[each]; here {
				each.tell(news{now, err})
				w.watchers[each] = true
			}
		}
		e.watching.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-time.After(max(e.look, lookShare*took)):
		}
	}
}

// tell replaces news that was not read yet. Only keepLooking calls it.
func (w *watcher) tell(n news) {
	select {
	case <-w.news:
	default:
	}
	w.news <- n
}

// changed has the watched areas read at once; a change to one may show in others.
func (e *Engine) changed() {
	e.watching.Lock()
	defer e.watching.Unlock()
	for _, w := range e.watched {
		w.poke()
	}
}
