package rpc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codemodify/baselinelinux/system-config/engine"
	. "github.com/codemodify/baselinelinux/system-config/settings"
	"goframework.io/networking-connections/peer"
)

type lamp struct{ id, on string }

func (l *lamp) About() Area { return Area{ID: l.id, Title: "Lamp"} }
func (l *lamp) Read(context.Context) ([]Section, error) {
	return []Section{{ID: "lamp", Title: "Lamp", Fields: []Field{{ID: "on", Title: "Light", Kind: Switch}},
		Actions: []Action{{ID: "blink", Title: "Blink", Long: true}}, Records: []Record{{Values: Values{"on": l.on}}}}}, nil
}
func (l *lamp) Apply(_ context.Context, c Change) (*Request, error) {
	if c.Action == "blink" {
		fmt.Fprint(c.Output, "one ")
		fmt.Fprint(c.Output, "two")
		return nil, nil
	}
	l.on = c.Values["on"]
	return nil, nil
}

func TestBothServices(t *testing.T) {
	ctx := context.Background()
	machine, own := &lamp{"hall", Off}, &lamp{"desk", Off}
	e, err := engine.New(t.TempDir(), machine)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := engine.New(t.TempDir(), own)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	allowed := true
	go Serve(l, e, func(_ context.Context, who peer.Peer) error {
		if !allowed || who.UID == "" {
			return errors.New("not approved")
		}
		return nil
	})
	s := Both{Remote{Path: path}, Local{mine}}
	if areas, err := s.Areas(ctx); err != nil || len(areas) != 2 {
		t.Fatal(areas, err)
	}
	for _, area := range []string{"hall", "desk"} {
		if _, err := s.Apply(ctx, Request{Area: area, Section: "lamp", Values: Values{"on": On}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if machine.on != On || own.on != On {
		t.Fatal(machine, own)
	}
	var out strings.Builder
	if _, err = s.Apply(ctx, Request{Area: "hall", Section: "lamp", Action: "blink"}, func(x string) { out.WriteString(x) }); err != nil || out.String() != "one two" {
		t.Fatal(out.String(), err)
	}
	if err = s.Undo(ctx, 0, false); err != nil || own.on != Off || machine.on != On {
		t.Fatal("the newest change was not undone", err, own, machine)
	}
	allowed = false
	var known *Error
	if _, err = s.Apply(ctx, Request{Area: "hall", Section: "lamp", Values: Values{"on": Off}}, nil); !errors.As(err, &known) || known.Code != Denied || machine.on != On {
		t.Fatal("an unapproved change was made", err)
	}
	if err = (Remote{Path: path}).Undo(ctx, 1, false); err == nil || machine.on != On {
		t.Fatal("an unapproved undo was made")
	}
	if a, err := s.Read(ctx, "hall"); err != nil || a.Sections[0].Records[0].Values["on"] != On {
		t.Fatal("reading needs no approval", err)
	}
}
