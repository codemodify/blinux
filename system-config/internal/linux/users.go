package linux

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// users are the people who can log in. Administrators are in the group wheel.
type users struct{ h *Host }

func (users) About() Area {
	return Area{ID: "users", Title: "Users", Help: "Who can log in, and who may change the machine"}
}

var validUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}$`)

var passwordField = Field{ID: "password", Title: "Password", Kind: Secret,
	Help: "Without one, the user can not log in until an administrator sets it"}

func (p users) Read(context.Context) ([]Section, error) {
	var administrators []string
	for _, line := range strings.Split(p.h.read("etc/group"), "\n") {
		if f := strings.Split(line, ":"); len(f) == 4 && f[0] == "wheel" {
			administrators = strings.Split(f[3], ",")
		}
	}
	ready := map[string]bool{}
	for _, line := range strings.Split(p.h.read("etc/shadow"), "\n") {
		if f := strings.Split(line, ":"); len(f) > 1 {
			ready[f[0]] = strings.HasPrefix(f[1], "$")
		}
	}
	s := Section{ID: "users", Title: "Users", List: true, Export: true, Add: "add", KeyField: "name", Fields: []Field{
		{ID: "full_name", Title: "Full name", Kind: Text},
		{ID: "admin", Title: "Administrator", Help: "May change the machine's settings and use sudo, from the next login", Kind: Switch},
		{ID: "login", Title: "Can log in", Kind: Switch, ReadOnly: true},
		{ID: "shell", Title: "Shell", Help: "What a terminal starts with, from the next login", Kind: Choice, Required: true, Options: p.shells()},
	}, Actions: []Action{{ID: "add", Title: "Add a user", Fields: []Field{
		{ID: "name", Title: "User name", Help: "Lowercase letters, digits, _ and -", Kind: Text, Required: true},
		{ID: "full_name", Title: "Full name", Kind: Text},
		{ID: "admin", Title: "Administrator", Kind: Switch}, passwordField}}}}
	for _, line := range strings.Split(p.h.read("etc/passwd"), "\n") {
		f := strings.Split(line, ":")
		if len(f) != 7 {
			continue
		}
		if uid, err := strconv.Atoi(f[2]); err != nil || uid < 1000 || uid >= 60000 {
			continue
		}
		full, _, _ := strings.Cut(f[4], ",")
		shell := f[6]
		if path.Dir(shell) == "/bin" || path.Dir(shell) == "/usr/bin" {
			shell = path.Base(shell)
		}
		addOption(&s.Fields[3].Options, shell, "")
		password := passwordField
		password.Required, password.Help = true, ""
		s.Records = append(s.Records, Record{Key: f[0], Title: f[0],
			Values: Values{"full_name": full, "admin": SwitchValue(slices.Contains(administrators, f[0])), "login": SwitchValue(ready[f[0]]), "shell": shell},
			Actions: []Action{
				{ID: "password", Title: "Set the password", Fields: []Field{password}},
				{ID: "remove", Title: "Remove", Confirm: "Remove the user " + f[0] + "? This can not be undone.", Fields: []Field{
					{ID: "files", Title: "Delete the user's files too", Kind: Switch}}}}})
	}
	return []Section{s}, nil
}

// shells are the installed ones a person would choose, by name.
func (p users) shells() []Option {
	var out []Option
	for _, line := range strings.Fields(p.h.read("etc/shells")) {
		name := path.Base(line)
		// The first two are for programs, the others for accounts with little access.
		odd := slices.Contains([]string{"sh", "systemd-home-fallback-shell", "git-shell", "rbash"}, name)
		if path.IsAbs(line) && !odd && p.h.exists("usr/bin/"+name) {
			addOption(&out, name, "")
		}
	}
	return out
}

func (p users) lastAdministrator(ctx context.Context, name string) (bool, error) {
	sections, err := p.Read(ctx)
	if err != nil {
		return false, err
	}
	for _, r := range sections[0].Records {
		if r.Key != name && r.Values["admin"] == On && r.Values["login"] == On {
			return false, nil
		}
	}
	return true, nil
}

// loggedOut refuses a user who is logged in. After a logout the user's background
// services run on for a while and would block the removal, so they are stopped.
func (p users) loggedOut(ctx context.Context, name string) error {
	// It fails for a user with nothing running.
	out, err := p.h.Run(ctx, "", "loginctl", "show-user", name, "--property=UID", "--property=State", "--value")
	f := strings.Fields(out)
	if err != nil || len(f) != 2 {
		return nil
	}
	if f[1] != "closing" {
		return Errorf("", "%s is logged in, or has programs running. Log that user out first", name)
	}
	_, err = p.h.Run(ctx, "", "systemctl", "stop", "user@"+f[0]+".service")
	return err
}

func (p users) Apply(ctx context.Context, c Change) (*Request, error) {
	run := func(name string, args ...string) error {
		_, err := p.h.Run(ctx, "", name, args...)
		return err
	}
	password := func(user string) error {
		_, err := p.h.Run(ctx, user+":"+c.Values["password"]+"\n", "chpasswd")
		return err
	}
	if c.Action != "add" && c.Before["admin"] == On && (c.Action == "remove" || c.Action == "" && c.Values["admin"] == Off) {
		last, err := p.lastAdministrator(ctx, c.Key)
		if err != nil {
			return nil, err
		}
		if last {
			return nil, Errorf("admin", "%s is the only administrator who can log in", c.Key)
		}
	}
	if strings.ContainsAny(c.Values["full_name"], ":,=") {
		return nil, Errorf("full_name", "a full name has no colon, comma or equals sign")
	}
	switch c.Action {
	case "add":
		name := c.Values["name"]
		if !validUser.MatchString(name) {
			return nil, Errorf("name", "a user name starts with a lowercase letter and has lowercase letters, digits, _ and -")
		}
		args := []string{"--create-home", "--shell", "/bin/bash", "--comment", c.Values["full_name"]}
		if c.Values["admin"] == On {
			args = append(args, "--groups", "wheel")
		}
		if err := run("useradd", append(args, name)...); err != nil {
			return nil, err
		}
		undo := &Request{Area: "users", Section: "users", Key: name, Action: "remove"}
		if c.Values["password"] != "" {
			if err := password(name); err != nil {
				_ = run("userdel", "--remove", name)
				return nil, err
			}
		}
		return undo, nil
	case "password":
		return nil, password(c.Key)
	case "remove":
		if err := p.loggedOut(ctx, c.Key); err != nil {
			return nil, err
		}
		if c.Values["files"] == On {
			return nil, run("userdel", "--remove", c.Key)
		}
		return nil, run("userdel", c.Key)
	}
	if c.Changed("full_name") {
		if err := run("usermod", "--comment", c.Values["full_name"], c.Key); err != nil {
			return nil, err
		}
	}
	if c.Changed("shell") {
		shell := c.Values["shell"]
		if !path.IsAbs(shell) {
			shell = "/usr/bin/" + shell
		}
		if err := run("usermod", "--shell", shell, c.Key); err != nil {
			return nil, err
		}
	}
	if c.Changed("admin") {
		change := "--delete"
		if c.Values["admin"] == On {
			change = "--add"
		}
		return nil, run("gpasswd", change, c.Key, "wheel")
	}
	return nil, nil
}
