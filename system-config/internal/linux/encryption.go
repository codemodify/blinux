package linux

import (
	"context"
	"encoding/json"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// diskTool changes how Baseline keeps its data: encryption and room for hibernation.
const diskTool = "baseline-update"

type diskState struct {
	Encrypted   bool  `json:"encrypted"`
	Hibernation bool  `json:"hibernation"`
	Needs       int64 `json:"hibernation_bytes"`
}

func (h *Host) diskState(ctx context.Context) (diskState, error) {
	var s diskState
	out, err := h.Run(ctx, "", diskTool, "disk", "status", "--json")
	if err == nil {
		err = json.Unmarshal([]byte(out), &s)
	}
	return s, err
}

// encryption is the lock on files and settings, which is chosen at installation.
type encryption struct{ h *Host }

func (encryption) About() Area {
	return Area{ID: "encryption", Title: "Disk encryption", Help: "Protects your files if the machine is lost"}
}

func (p encryption) Read(ctx context.Context) ([]Section, error) {
	state, err := p.h.diskState(ctx)
	if err != nil {
		return nil, err
	}
	s := Section{ID: "disk", Title: "Files and settings", Fields: []Field{
		{ID: "encrypted", Title: "Encrypted", Help: "Chosen when the machine was installed", Kind: Switch, ReadOnly: true}},
		Records: single(Values{"encrypted": SwitchValue(state.Encrypted)})}
	if state.Encrypted {
		s.Actions = []Action{{ID: "password", Title: "Change the disk password",
			Help: "It is asked at each start, and is separate from the passwords of users",
			Fields: []Field{{ID: "old", Title: "Disk password now", Kind: Secret, Required: true},
				{ID: "new", Title: "New disk password", Help: "Without it nobody can read this disk, and it can not be recovered", Kind: Secret, Required: true},
				{ID: "again", Title: "New disk password again", Kind: Secret, Required: true}}}}
	}
	return []Section{s}, nil
}

func (p encryption) Apply(ctx context.Context, c Change) (*Request, error) {
	if c.Action != "password" {
		return nil, wrongRequest(c)
	}
	if c.Values["new"] != c.Values["again"] {
		return nil, Errorf("again", "the passwords differ")
	}
	_, err := p.h.Run(ctx, c.Values["old"]+"\n"+c.Values["new"]+"\n", diskTool, "disk", "password")
	if err != nil && strings.Contains(err.Error(), "old password is wrong") {
		return nil, Errorf("old", "this is not the disk password")
	}
	return nil, err
}
