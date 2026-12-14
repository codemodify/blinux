package linux

import (
	"context"
	"encoding/json"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// services are the background programs that can be switched on and off.
type services struct{ h *Host }

func (services) About() Area {
	return Area{ID: "services", Title: "Services", Help: "Background programs that start with the machine"}
}

// essential services keep the machine running, reachable and recoverable. Those
// with settings of their own are changed there.
func essential(name string) bool {
	for _, prefix := range []string{"systemd-", "dbus", "polkit", "system-config", "baseline-", "getty", "autovt", "serial-getty",
		"console-getty", "container-getty", "sshd", "avahi-daemon", "iwd", "bluetooth", "nftables", "iptables", "ip6tables", "emergency", "rescue", "user@", "debug-shell"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return strings.Contains(name, "@")
}

func (p services) Read(ctx context.Context) ([]Section, error) {
	var files []struct {
		Name  string `json:"unit_file"`
		State string `json:"state"`
	}
	var loaded []struct {
		Name        string `json:"unit"`
		Active      string `json:"active"`
		Description string `json:"description"`
	}
	for command, result := range map[string]any{"list-unit-files": &files, "list-units": &loaded} {
		args := []string{command, "--type=service", "--output=json"}
		if command == "list-units" {
			args = append(args, "--all")
		}
		out, err := p.h.Run(ctx, "", "systemctl", args...)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(out), result); err != nil {
			return nil, err
		}
	}
	state, about := map[string]string{}, map[string]string{}
	for _, u := range loaded {
		state[u.Name], about[u.Name] = u.Active, u.Description
	}
	s := Section{ID: "services", Title: "Services", List: true, Fields: []Field{
		{ID: "about", Title: "What it is", Kind: Text, ReadOnly: true},
		{ID: "state", Title: "Now", Kind: Text, ReadOnly: true},
		{ID: "start", Title: "Start with the machine", Kind: Switch}}}
	for _, f := range files {
		if essential(f.Name) || f.State != "enabled" && f.State != "disabled" {
			continue
		}
		r := Record{Key: f.Name, Title: strings.TrimSuffix(f.Name, ".service"),
			Values: Values{"about": about[f.Name], "start": SwitchValue(f.State == "enabled")}}
		switch state[f.Name] {
		case "active", "activating", "reloading":
			r.Values["state"] = "running"
			r.Actions = []Action{{ID: "stop", Title: "Stop"}, {ID: "restart", Title: "Restart"}}
		case "failed":
			r.Values["state"] = "failed"
			r.Actions = []Action{{ID: "start", Title: "Start"}}
		default:
			r.Values["state"] = "not running"
			r.Actions = []Action{{ID: "start", Title: "Start"}}
		}
		s.Records = append(s.Records, r)
	}
	return []Section{s}, nil
}

func (p services) Apply(ctx context.Context, c Change) (*Request, error) {
	command, undo := c.Action, (*Request)(nil)
	switch c.Action {
	case "":
		command = "disable"
		if c.Values["start"] == On {
			command = "enable"
		}
	case "start", "stop":
		opposite := map[string]string{"start": "stop", "stop": "start"}[c.Action]
		undo = &Request{Area: "services", Section: "services", Key: c.Key, Action: opposite}
	}
	_, err := p.h.Run(ctx, "", "systemctl", command, "--", c.Key)
	return undo, err
}
