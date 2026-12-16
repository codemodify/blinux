package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os/user"
	"sync"
	"time"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/settings"
	"goframework.io/networking-connections/peer"
)

// Authorize decides whether a caller may make a change, and may ask the person for a
// password meanwhile.
type Authorize func(ctx context.Context, who peer.Peer, w Intent, ask func(question string) (answer []byte, ok bool)) error

// Intent is what a request would change.
type Intent struct{ Op, Area, Action string }

// Serve answers connections until the listener closes. Anyone on the machine may
// read; every change asks authorize.
func Serve(listener net.Listener, e *engine.Engine, authorize Authorize) error {
	slots := make(chan struct{}, 32)
	watchers := &watchers{of: map[string]int{}}
	for {
		c, err := listener.Accept()
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer c.Close()
				// Who watches stays long, and must not keep others out.
				leave := sync.OnceFunc(func() { <-slots })
				defer leave()
				handle(c, e, authorize, watchers, leave)
			}()
		default:
			c.Close()
		}
	}
}

// watchers counts the open watches of each user, as anyone may start one.
type watchers struct {
	mu sync.Mutex
	of map[string]int
}

const watchesEach = 16

func (w *watchers) enter(uid string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.of[uid] >= watchesEach {
		return false
	}
	w.of[uid]++
	return true
}

func (w *watchers) leave(uid string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.of[uid]--; w.of[uid] == 0 {
		delete(w.of, uid)
	}
}

// watch sends an area now and after each change, until the interface hangs up.
func watch(c net.Conn, e *engine.Engine, area string, out *progress) error {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() {
		_, _ = c.Read(make([]byte, 1)) // nothing more is said on this side
		stop()
	}()
	err := e.Watch(ctx, area, func(a settings.Area) {
		if out.send(reply{Areas: []settings.Area{a}}) != nil {
			stop()
		}
	})
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func handle(c net.Conn, e *engine.Engine, authorize Authorize, watchers *watchers, leave func()) {
	_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
	in := bufio.NewReader(io.LimitReader(c, maxRequest))
	line, err := in.ReadBytes('\n')
	if err != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	out := &progress{c: c}
	ask := func(question string) ([]byte, bool) {
		if out.send(reply{Ask: question}) != nil {
			return nil, false
		}
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Minute)) // long enough to type a password
		defer c.SetReadDeadline(time.Time{})
		line, err := in.ReadBytes('\n')
		var a answer
		if err != nil || json.Unmarshal(line, &a) != nil || a.Cancel {
			clear(line)
			return nil, false
		}
		clear(line)
		return a.Answer, true
	}
	var r request
	if err = json.Unmarshal(line, &r); err != nil {
		out.send(reply{Error: &settings.Error{Message: "unreadable request"}})
		return
	}
	who, err := peer.Of(c)
	if err != nil {
		return
	}
	var result reply
	if r.Op != "watch" {
		result, err = respond(who, e, authorize, r, out, ask)
	} else if leave(); !watchers.enter(who.UID) {
		err = settings.Errorf("", "too many programs of yours are watching settings")
	} else {
		defer watchers.leave(who.UID)
		if err = watch(c, e, r.Area, out); err == nil {
			return
		}
	}
	if err != nil {
		var known *settings.Error
		if !errors.As(err, &known) || known.Message != err.Error() {
			code, field := "", ""
			if known != nil {
				code, field = known.Code, known.Field
			}
			known = &settings.Error{Code: code, Field: field, Message: err.Error()}
		}
		result = reply{Error: known}
	}
	_ = out.send(result)
}

func respond(who peer.Peer, e *engine.Engine, authorize Authorize, r request, out io.Writer, ask func(string) ([]byte, bool)) (reply, error) {
	// A change that has started is finished even if the interface goes away.
	ctx := context.Background()
	switch r.Op {
	case "areas":
		return reply{Areas: e.Areas()}, nil
	case "read":
		a, err := e.Read(ctx, r.Area)
		return reply{Areas: []settings.Area{a}}, err
	case "history":
		return reply{History: e.History(), Pending: e.Pending()}, nil
	case "apply", "keep", "undo":
	default:
		return reply{}, settings.Errorf("", "unknown operation %q", r.Op)
	}
	w := Intent{Op: r.Op}
	if r.Change != nil {
		w.Area, w.Action = r.Change.Area, r.Change.Action
	}
	if err := authorize(ctx, who, w, ask); err != nil {
		return reply{}, &settings.Error{Code: settings.Denied, Message: err.Error()}
	}
	switch r.Op {
	case "keep":
		return reply{}, e.Keep()
	case "undo":
		return reply{}, e.Undo(ctx, r.ID, r.Replace)
	}
	if r.Change == nil {
		return reply{}, settings.Errorf("", "the request has no change")
	}
	name := who.UID
	if u, err := user.LookupId(who.UID); err == nil {
		name = u.Username
	}
	pending, err := e.Apply(ctx, name, *r.Change, out)
	return reply{Pending: pending}, err
}

// progress sends what is written to it as output replies.
type progress struct {
	mu sync.Mutex
	c  net.Conn
}

func (p *progress) send(r reply) error {
	line, err := json.Marshal(r)
	if err != nil {
		line, _ = json.Marshal(reply{Error: &settings.Error{Message: err.Error()}})
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err = p.c.Write(append(line, '\n'))
	return err
}

// Write never fails, so that a closed interface does not stop a running change.
func (p *progress) Write(b []byte) (int, error) {
	if len(b) > 0 {
		_ = p.send(reply{Output: string(b)})
	}
	return len(b), nil
}
