package linux

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// updates is the front of baseline-update. Machines without it have no such area.
type updates struct{ h *Host }

const extraFile = "etc/baseline/extra-packages.txt"

func (updates) About() Area {
	return Area{ID: "updates", Title: "System updates", Help: "New versions, going back, and extra system software"}
}

type systemInfo struct {
	Kernel  string    `json:"kernel"`
	Created time.Time `json:"created"`
}

func (s *systemInfo) String() string {
	if s == nil {
		return ""
	}
	return "from " + s.Created.Local().Format("2 January 2006 15:04") + ", kernel " + s.Kernel
}

func (p updates) Read(ctx context.Context) ([]Section, error) {
	out, err := p.h.Run(ctx, "", "baseline-update", "status", "--json")
	if err != nil {
		return nil, err
	}
	var status struct {
		Running, Next, Previous *systemInfo
		Phase, Error            string
		Working                 bool
	}
	if err = json.Unmarshal([]byte(out), &status); err != nil {
		return nil, err
	}
	state := "no update is waiting"
	switch {
	case status.Error != "":
		state = "the last attempt stopped: " + status.Error
	case status.Next != nil:
		state = "a new system is ready; restart to use it"
	case status.Working:
		state = "working: " + status.Phase
	}
	s := Section{ID: "system", Title: "System", Fields: []Field{
		{ID: "state", Title: "Updates", Kind: Text, ReadOnly: true},
		{ID: "running", Title: "Running", Kind: Text, ReadOnly: true},
		{ID: "next", Title: "After the next restart", Kind: Text, ReadOnly: true},
		{ID: "previous", Title: "Previous system", Kind: Text, ReadOnly: true},
	}, Records: single(Values{"state": state, "running": status.Running.String(), "next": status.Next.String(), "previous": status.Previous.String()})}
	if status.Next == nil {
		s.Actions = []Action{{ID: "update", Title: "Prepare an update", Long: true,
			Help:    "Takes some minutes. The running system is not touched; the new one is used from the next restart",
			Confirm: "Download the latest packages and prepare a new system?"}}
		if status.Previous != nil {
			s.Actions = append(s.Actions, Action{ID: "back", Title: "Go back", Long: true,
				Confirm: "Use the previous system (" + status.Previous.String() + ") from the next restart? Homes, apps and settings stay. What system services stored since the update is not carried back."})
		}
	}
	extra := Section{ID: "extra", Title: "Extra system software", List: true, Export: true, Add: "add", KeyField: "name",
		Help:    "Arch packages that can not run in a sandbox, such as drivers and VPNs. Changes are part of the next update",
		Actions: []Action{{ID: "add", Title: "Add a package", Fields: []Field{{ID: "name", Title: "Package", Kind: Text, Required: true}}}}}
	for _, line := range strings.Split(p.h.read(extraFile), "\n") {
		if name := extraName(line); name != "" {
			extra.Records = append(extra.Records, Record{Key: name, Title: name, Values: Values{}, Actions: []Action{{ID: "remove", Title: "Remove"}}})
		}
	}
	return []Section{s, extra}, nil
}

func extraName(line string) string {
	name, _, _ := strings.Cut(line, "#")
	return strings.TrimSpace(name)
}

var validPackage = regexp.MustCompile(`^[a-z0-9@_+][a-z0-9@._+-]*$`)

func (p updates) Apply(ctx context.Context, c Change) (*Request, error) {
	text := p.h.read(extraFile)
	switch c.Section + "/" + c.Action {
	case "system/update":
		return nil, p.h.Stream(ctx, c.Output, "baseline-update", "--yes")
	case "system/back":
		return nil, p.h.Stream(ctx, c.Output, "baseline-update", "back", "--yes")
	case "extra/add":
		name := c.Values["name"]
		if !validPackage.MatchString(name) {
			return nil, Errorf("name", "%q is not a package name", name)
		}
		for _, line := range strings.Split(text, "\n") {
			if extraName(line) == name {
				return nil, Errorf("name", "%s is already there", name)
			}
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		return &Request{Area: "updates", Section: "extra", Key: name, Action: "remove"}, p.h.write(extraFile, text+name+"\n", 0o644)
	case "extra/remove":
		var kept []string
		for _, line := range strings.Split(text, "\n") {
			if extraName(line) != c.Key {
				kept = append(kept, line)
			}
		}
		return &Request{Area: "updates", Section: "extra", Action: "add", Values: Values{"name": c.Key}}, p.h.write(extraFile, strings.Join(kept, "\n"), 0o644)
	}
	return nil, wrongRequest(c)
}
