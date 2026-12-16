// Package rpc connects interfaces to the settings engines, each in a service behind
// a Unix socket: the machine's, which runs as root, and the one of the user who is
// logged in.
//
// A connection carries one request, a line of JSON, and its replies, lines of
// JSON: any number with Output, then one without. Before a change, a reply may Ask
// for a password, and the interface sends a line with the answer. To a watch there is a reply
// with the area now and after each change, until either side hangs up.
package rpc

import (
	"context"
	"os"
	"path/filepath"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/settings"
)

// Socket is where the machine's settings service listens.
const Socket = "/run/system-config/socket"

// UserSocket is where the service of this process's user listens, or "" without a
// session.
func UserSocket() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Join(dir, "system-config/socket")
}

const maxRequest = 1 << 20

type request struct {
	Op      string            `json:"op"` // areas, read, watch, apply, keep, undo, history
	Area    string            `json:"area,omitempty"`
	Change  *settings.Request `json:"change,omitempty"`
	ID      int               `json:"id,omitempty"`
	Replace bool              `json:"replace,omitempty"`
}

type reply struct {
	// Ask is a question for a password before a change; the interface answers with
	// one line, an answer.
	Ask     string          `json:"ask,omitempty"`
	Output  string          `json:"output,omitempty"`
	Error   *settings.Error `json:"error,omitempty"`
	Areas   []settings.Area `json:"areas,omitempty"`
	History []engine.Entry  `json:"history,omitempty"`
	Pending *engine.Pending `json:"pending,omitempty"`
}

// answer is the interface's reply to a question: the password, or that the person
// gave up.
type answer struct {
	Answer []byte `json:"answer,omitempty"`
	Cancel bool   `json:"cancel,omitempty"`
}

// Service is what an interface needs to show and change settings.
type Service interface {
	// Areas lists the areas, without their sections.
	Areas(ctx context.Context) ([]settings.Area, error)
	Read(ctx context.Context, area string) (settings.Area, error)
	// Watch calls show with the area as it is now, and again whenever it looks
	// different, until ctx ends or the service stops.
	Watch(ctx context.Context, area string, show func(settings.Area)) error
	// Apply makes a change. progress, which may be nil, gets the output of long
	// actions. A pending result must be kept in time or it is reversed.
	Apply(ctx context.Context, change settings.Request, progress func(string)) (*engine.Pending, error)
	Keep(ctx context.Context) error
	// Undo reverses the change with this ID, or the newest one for 0.
	Undo(ctx context.Context, id int, replace bool) error
	// History returns the changes, the newest first, and the one waiting to be
	// kept, if any.
	History(ctx context.Context) ([]engine.Entry, *engine.Pending, error)
}
