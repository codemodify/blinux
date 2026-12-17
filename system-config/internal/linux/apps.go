package linux

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// apps is the front of baseline-sandbox: each user's own sandboxes.
type apps struct{ h *Host }

func (apps) About() Area {
	return Area{ID: "apps", Title: "Apps", Help: "Each app runs in a place of its own, and reaches only what you allow"}
}

// addApp begins the action that installs an app with a ready-made profile.
const addApp = "add-"

// access that a new sandbox may have, in the tool's words, and whether it starts on: as
// the tool's default (the owner, 2026-12-17). Each can be turned on or off.
var access = []struct{ word, title, start string }{
	{"screen", "May use the screen", On}, {"graphics", "May use graphics acceleration", On},
	{"internet", "May use the internet", On}, {"local", "May use the local network", On},
	{"sound", "May play sound", On}, {"microphone", "May use the microphone", On},
	{"notifications", "May show notifications", ""},
	{"downloads", "May use the Downloads folder", On}, {"documents", "May use the Documents folder", ""},
	{"pictures", "May use the Pictures folder", ""}, {"music", "May use the Music folder", ""}, {"videos", "May use the Videos folder", ""},
}

// accessFields are the switches for a new sandbox's access.
func accessFields() []Field {
	var out []Field
	for _, a := range access {
		out = append(out, Field{ID: a.word, Title: a.title, Kind: Switch, Default: a.start})
	}
	return out
}

// accessArgs gives the tool the access that was chosen: nothing when it was not
// spoken of, so the tool's default holds.
func accessArgs(values Values) []string {
	said, words := false, []string{}
	for _, a := range access {
		value, ok := values[a.word]
		said = said || ok
		if value == On {
			words = append(words, a.word)
		}
	}
	if !said {
		return nil
	}
	if len(words) == 0 {
		return []string{"--access", "none"}
	}
	return []string{"--access", strings.Join(words, ",")}
}

const sandboxTool = "baseline-sandbox"

// grants by field, as the tool names them.
var grants = []struct{ field, name, title, help string }{
	{"screen", "wayland", "Screen", ""},
	{"sound", "audio", "Sound", "Playing sound"},
	{"microphone", "microphone", "Microphone", "Recording, of the microphone and of what other apps play"},
	{"graphics", "gpu", "Graphics acceleration", ""},
	{"notifications", "notifications", "Notifications", ""},
}

func (p apps) Read(ctx context.Context) ([]Section, error) {
	out, err := p.h.Run(ctx, "", sandboxTool, "list")
	if err != nil {
		return nil, err
	}
	packages := Field{ID: "packages", Title: "Packages", Help: "Arch package names. Separate several with spaces", Kind: Text, Required: true}
	s := Section{ID: "sandboxes", Title: "Installed apps", List: true, Fields: []Field{
		{ID: "running", Title: "Running", Kind: Switch, ReadOnly: true},
		{ID: "system", Title: "Part of the system", Help: "Installed and updated with the system", Kind: Switch, ReadOnly: true},
		{ID: "network", Title: "Network", Kind: Choice, Required: true, Options: Titled("offline", "None", "internet", "Internet",
			"internet,local", "Internet and the local network", "internet,local,host", "Everything, this machine included")}},
		Actions: []Action{{ID: "new", Title: "Create an empty sandbox", Long: true,
			Fields: append([]Field{{ID: "name", Title: "Name", Kind: Text, Required: true}}, accessFields()...)}}}
	// The access an app needs is shown and approved once, here.
	ready, err := p.h.Run(ctx, "", sandboxTool, "apps")
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		name, _, _ := strings.Cut(line, " ")
		present[name] = true
	}
	var offers []Action
	for _, line := range strings.Split(ready, "\n") {
		f := strings.Split(line, "\t")
		switch {
		case len(f) < 3 || present[f[0]]:
		case len(f) == 4 && f[3] == "system":
			offers = append(offers, Action{ID: addApp + f[0], Title: "Give " + f[1] + " a sandbox", Long: true,
				Confirm: f[1] + " is part of the system. It may use: " + f[2] + ". You can change this later."})
		default:
			offers = append(offers, Action{ID: addApp + f[0], Title: "Install " + f[1], Long: true,
				Confirm: "Install " + f[1] + " from Arch? It may use: " + f[2] + ". You can change this later."})
		}
	}
	other := Action{ID: "add", Title: "Install another app", Long: true, Fields: []Field{
		{ID: "name", Title: "Arch package", Kind: Text, Required: true}}}
	other.Fields = append(other.Fields, accessFields()...)
	s.Actions = append(append(offers, other), s.Actions...)
	for _, g := range grants {
		s.Fields = append(s.Fields, Field{ID: g.field, Title: g.title, Help: g.help, Kind: Switch})
	}
	s.Fields = append(s.Fields, Field{ID: "folders", Title: "Folders", Kind: Text, ReadOnly: true})
	for _, line := range strings.Split(out, "\n") {
		name, _, _ := strings.Cut(line, " ")
		if name == "" {
			continue
		}
		r, err := p.sandbox(ctx, name)
		if err != nil {
			r = Record{Values: Values{"folders": "unreadable: " + err.Error()}}
		}
		if r.Key = name; r.Title == "" {
			r.Title = name
		}
		r.Actions = nil
		if r.Values["system"] != On { // a system app's software comes and goes with the system
			r.Actions = []Action{
				{ID: "install", Title: "Install apps", Long: true, Fields: []Field{packages}},
				{ID: "uninstall", Title: "Remove apps", Long: true, Fields: []Field{packages}},
				{ID: "update", Title: "Update its apps", Long: true},
			}
		}
		r.Actions = append(r.Actions, []Action{
			{ID: "share", Title: "Share a folder", Fields: []Field{
				{ID: "folder", Title: "Folder", Help: "Appears in the sandbox under /mnt", Kind: Text, Required: true},
				{ID: "write", Title: "Apps may change it", Kind: Switch}}},
			{ID: "unshare", Title: "Stop sharing a folder", Fields: []Field{{ID: "folder", Title: "Folder", Kind: Text, Required: true}}},
		}...)
		if r.Values["running"] == On {
			r.Actions = append(r.Actions, Action{ID: "stop", Title: "Stop its apps"})
		}
		r.Actions = append(r.Actions, Action{ID: "delete", Title: "Delete", Long: true,
			Confirm: "Delete the sandbox " + name + " with its apps and all data inside? This can not be undone."})
		s.Records = append(s.Records, r)
	}
	if len(s.Records) > 1 {
		s.Actions = append(s.Actions, Action{ID: "update", Title: "Update all", Long: true})
	}
	return []Section{s}, nil
}

type sandboxStatus struct {
	Permissions map[string]json.RawMessage `json:"permissions"`
	System      bool                       `json:"system"`
	App         struct {
		Title string `json:"title"`
	} `json:"app"`
}

func (p apps) sandbox(ctx context.Context, name string) (Record, error) {
	out, err := p.h.Run(ctx, "", sandboxTool, "status", name)
	if err != nil {
		return Record{}, err
	}
	// The permissions, then the running units, or a sentence that there are none.
	var status sandboxStatus
	in := json.NewDecoder(strings.NewReader(out))
	if err = in.Decode(&status); err != nil {
		return Record{}, err
	}
	rest := out[in.InputOffset():]
	v := Values{"running": SwitchValue(!strings.Contains(rest, "No running")), "system": SwitchValue(status.System)}
	var network string
	_ = json.Unmarshal(status.Permissions["network"], &network)
	v["network"] = network
	for _, g := range grants {
		var on bool
		_ = json.Unmarshal(status.Permissions[g.name], &on)
		v[g.field] = SwitchValue(on)
	}
	var folders []struct {
		Source string `json:"source"`
		Write  bool   `json:"write"`
	}
	_ = json.Unmarshal(status.Permissions["folders"], &folders)
	var names []string
	for _, f := range folders {
		mode := " (read only)"
		if f.Write {
			mode = ""
		}
		names = append(names, f.Source+mode)
	}
	v["folders"] = strings.Join(names, ", ")
	return Record{Title: status.App.Title, Values: v}, nil
}

func (p apps) Apply(ctx context.Context, c Change) (*Request, error) {
	// The questions this tool asks were asked by the interface.
	run := func(args ...string) error {
		return p.h.Stream(ctx, c.Output, sandboxTool, append([]string{"--yes"}, args...)...)
	}
	for _, id := range []string{"name", "packages"} {
		for _, word := range strings.Fields(c.Values[id]) {
			if strings.HasPrefix(word, "-") {
				return nil, Errorf(id, "%q is not a name", word)
			}
		}
	}
	changesAccess := c.Action == "" || c.Action == "share" || c.Action == "unshare"
	if changesAccess && c.Before["running"] == On {
		return nil, Errorf("", "stop the apps in %s first; they keep the access they started with", c.Key)
	}
	if app, ok := strings.CutPrefix(c.Action, addApp); ok {
		return nil, run("add", app)
	}
	packages := strings.Fields(c.Values["packages"])
	folder := filepath.Clean(c.Values["folder"])
	target := "/mnt/" + filepath.Base(folder)
	switch c.Action {
	case "add":
		return nil, run(append([]string{"add", c.Values["name"]}, accessArgs(c.Values)...)...)
	case "new":
		return nil, run(append([]string{"new", c.Values["name"]}, accessArgs(c.Values)...)...)
	case "install":
		return nil, run(append([]string{"install", c.Key}, packages...)...)
	case "uninstall":
		return nil, run(append([]string{"remove", c.Key}, packages...)...)
	case "update":
		if c.Key == "" {
			return nil, run("update", "--all")
		}
		return nil, run("update", c.Key)
	case "stop", "delete":
		return nil, run(map[string]string{"stop": "stop", "delete": "del"}[c.Action], c.Key)
	case "share":
		if !filepath.IsAbs(folder) {
			return nil, Errorf("folder", "write the folder's full path, such as /home/me/Documents")
		}
		args := []string{"grant", c.Key, "folder", folder, target}
		if c.Values["write"] == On {
			args = append(args, "--write")
		}
		return &Request{Area: "apps", Section: "sandboxes", Key: c.Key, Action: "unshare", Values: Values{"folder": folder}}, run(args...)
	case "unshare":
		return nil, run("revoke", c.Key, "folder", folder)
	}
	if c.Changed("network") {
		if err := run("network", c.Key, c.Values["network"]); err != nil {
			return nil, err
		}
	}
	for _, g := range grants {
		if c.Changed(g.field) {
			change := "revoke"
			if c.Values[g.field] == On {
				change = "grant"
			}
			if err := run(change, c.Key, g.name); err != nil {
				return nil, err
			}
		}
	}
	return nil, nil
}
