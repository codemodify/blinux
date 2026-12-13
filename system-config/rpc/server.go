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

// Authorize decides whether a caller may change settings.
type Authorize func(ctx context.Context, who peer.Peer) error

// Serve answers connections until the listener closes. Anyone on the machine may
// read; every change asks authorize.
func Serve(listener net.Listener, e *engine.Engine, authorize Authorize) error {
	slots := make(chan struct{}, 32)
	for {
		c, err := listener.Accept()
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { c.Close(); <-slots }()
				handle(c, e, authorize)
			}()
		default:
			c.Close()
		}
	}
}

func handle(c net.Conn, e *engine.Engine, authorize Authorize) {
	_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(c, maxRequest)).ReadBytes('\n')
	if err != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	out := &progress{c: c}
	var r request
	if err = json.Unmarshal(line, &r); err != nil {
		out.send(reply{Error: &settings.Error{Message: "unreadable request"}})
		return
	}
	who, err := peer.Of(c)
	if err != nil {
		return
	}
	answer, err := answer(who, e, authorize, r, out)
	if err != nil {
		var known *settings.Error
		if !errors.As(err, &known) || known.Message != err.Error() {
			code, field := "", ""
			if known != nil {
				code, field = known.Code, known.Field
			}
			known = &settings.Error{Code: code, Field: field, Message: err.Error()}
		}
		answer = reply{Error: known}
	}
	out.send(answer)
}

func answer(who peer.Peer, e *engine.Engine, authorize Authorize, r request, out io.Writer) (reply, error) {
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
	if err := authorize(ctx, who); err != nil {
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

func (p *progress) send(r reply) {
	line, err := json.Marshal(r)
	if err != nil {
		line, _ = json.Marshal(reply{Error: &settings.Error{Message: err.Error()}})
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, _ = p.c.Write(append(line, '\n'))
}

// Write never fails, so that a closed interface does not stop a running change.
func (p *progress) Write(b []byte) (int, error) {
	if len(b) > 0 {
		p.send(reply{Output: string(b)})
	}
	return len(b), nil
}
