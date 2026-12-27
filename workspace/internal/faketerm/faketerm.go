// Package faketerm is a terminald for tests: sessions opened and closed,
// each one's output its banner then what is written to it (as a terminal's
// echo), no program run.
package faketerm

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/codemodify/terminal/termapi"
)

// Terminald is the fake.
type Terminald struct {
	lock     sync.Mutex
	next     int
	sessions []termapi.Session
	streams  map[string][]chan []byte // each stream's output, written in order
	written  map[string][]byte
	busy     map[string]bool
	sizes    map[string]termapi.Size // each session's last size
	// Changed is told the list after each change, off the lock.
	Changed func([]termapi.Session)
}

// New makes the fake.
func New() *Terminald {
	return &Terminald{streams: map[string][]chan []byte{}, written: map[string][]byte{}, busy: map[string]bool{}, sizes: map[string]termapi.Size{}}
}

func (thisRef *Terminald) changed() {
	thisRef.lock.Lock()
	list := slices.Clone(thisRef.sessions)
	changed := thisRef.Changed
	thisRef.lock.Unlock()
	if changed != nil {
		changed(list)
	}
}

// Written is what was written to a session.
func (thisRef *Terminald) Written(id string) string {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	return string(thisRef.written[id])
}

// SetBusy makes a session busy (a program running in it) or not.
func (thisRef *Terminald) SetBusy(id string, busy bool) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.busy[id] = busy
}

// Report changes a session as terminald would tell it (Writing, Bell).
func (thisRef *Terminald) Report(id string, change func(*termapi.Session)) {
	thisRef.lock.Lock()
	for i := range thisRef.sessions {
		if thisRef.sessions[i].ID == id {
			change(&thisRef.sessions[i])
		}
	}
	thisRef.lock.Unlock()
	thisRef.changed()
}

// End ends a session as exit typed would.
func (thisRef *Terminald) End(id string) {
	thisRef.Close(context.Background(), id)
}

func (thisRef *Terminald) List(context.Context) ([]termapi.Session, error) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	return slices.Clone(thisRef.sessions), nil
}

func (thisRef *Terminald) Open(_ context.Context, request termapi.OpenRequest) (termapi.Session, error) {
	thisRef.lock.Lock()
	thisRef.next++
	session := termapi.Session{ID: fmt.Sprint("t", thisRef.next), Name: request.Name, Title: "sh",
		Command: request.Command, Folder: request.Folder, Running: true, Columns: request.Columns, Rows: request.Rows}
	thisRef.sessions = append(thisRef.sessions, session)
	thisRef.lock.Unlock()
	thisRef.changed()
	return session, nil
}

func (thisRef *Terminald) Attach(_ context.Context, id string) (io.ReadCloser, error) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if !slices.ContainsFunc(thisRef.sessions, func(s termapi.Session) bool { return s.ID == id }) {
		return nil, termapi.ErrNoSession
	}
	reader, writer := io.Pipe()
	out := make(chan []byte, 1024)
	out <- []byte("session " + id + "\r\n" + string(thisRef.written[id]))
	thisRef.streams[id] = append(thisRef.streams[id], out)
	go func() {
		for data := range out {
			if _, err := writer.Write(data); err != nil {
				break
			}
		}
		writer.Close()
	}()
	return reader, nil
}

func (thisRef *Terminald) Write(_ context.Context, input termapi.Input) error {
	thisRef.lock.Lock()
	thisRef.written[input.Session] = append(thisRef.written[input.Session], input.Data...)
	defer thisRef.lock.Unlock() // a stream is closed under the lock too
	for _, stream := range thisRef.streams[input.Session] {
		select {
		case stream <- slices.Clone(input.Data):
		default: // a reader far behind: dropped, as terminald cuts it off
		}
	}
	return nil
}

func (thisRef *Terminald) Resize(_ context.Context, size termapi.Size) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.sizes[size.Session] = size
	return nil
}

// Size is a session's last size.
func (thisRef *Terminald) Size(id string) termapi.Size {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	return thisRef.sizes[id]
}

func (thisRef *Terminald) Rename(_ context.Context, rename termapi.Rename) error {
	thisRef.lock.Lock()
	for i := range thisRef.sessions {
		if thisRef.sessions[i].ID == rename.Session {
			thisRef.sessions[i].Name = rename.Name
		}
	}
	thisRef.lock.Unlock()
	thisRef.changed()
	return nil
}

func (*Terminald) Move(context.Context, termapi.Move) error { return nil }

func (thisRef *Terminald) Busy(_ context.Context, id string) (termapi.Busy, error) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if thisRef.busy[id] {
		return termapi.Busy{Busy: true, Program: "sleep"}, nil
	}
	return termapi.Busy{}, nil
}

func (thisRef *Terminald) Close(_ context.Context, id string) error {
	thisRef.lock.Lock()
	at := slices.IndexFunc(thisRef.sessions, func(s termapi.Session) bool { return s.ID == id })
	if at < 0 {
		thisRef.lock.Unlock()
		return termapi.ErrNoSession
	}
	thisRef.sessions = slices.Delete(thisRef.sessions, at, at+1)
	for _, stream := range thisRef.streams[id] {
		close(stream)
	}
	delete(thisRef.streams, id)
	thisRef.lock.Unlock()
	thisRef.changed()
	return nil
}
