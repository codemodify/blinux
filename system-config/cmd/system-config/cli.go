package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/rpc"
	"github.com/codemodify/baselinelinux/system-config/settings"
	"goframework.io/terminal"
	"goframework.io/terminal/cells"
)

type cli struct {
	ctx      context.Context
	service  rpc.Service
	flags    globalFlags
	in       *bufio.Reader
	out      io.Writer
	terminal bool // somebody can answer questions
	secret   func(prompt string) ([]byte, error)
}

func newCLI(flags globalFlags) *cli {
	ctx, _ := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	c := &cli{ctx: ctx, flags: flags, in: bufio.NewReader(os.Stdin), out: os.Stdout, terminal: terminal.IsTerminal(os.Stdin)}
	c.secret = func(prompt string) ([]byte, error) {
		input, output, err := terminal.Open()
		if err != nil {
			return nil, errors.New("a password is needed, and there is no terminal to ask for it")
		}
		defer input.Close()
		defer output.Close()
		fmt.Fprint(output, printable(prompt), ": ")
		defer fmt.Fprintln(output)
		return terminal.ReadPassword(input)
	}
	return c
}

// password answers the policy service.
func (c *cli) password(_ context.Context, question string) ([]byte, bool) {
	answer, err := c.secret(question)
	return answer, err == nil
}

// printable replaces what could act on the terminal. Network and device names
// come from strangers.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && !unicode.IsPrint(r) {
			return '�'
		}
		return r
	}, s)
}

func (c *cli) printf(format string, args ...any) {
	fmt.Fprint(c.out, printable(fmt.Sprintf(format, args...)))
}

func (c *cli) json(v any) error {
	e := json.NewEncoder(c.out)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func (c *cli) confirm(question string) bool {
	if c.flags.Yes {
		return true
	}
	if !c.terminal {
		return false
	}
	c.printf("%s [y/N] ", question)
	line, err := c.in.ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return err == nil && (answer == "y" || answer == "yes")
}

// address splits area/section/name; only a name may hold more slashes.
func address(what string) (area, section, key string) {
	parts := append(strings.SplitN(what, "/", 3), "", "")
	return parts[0], parts[1], parts[2]
}

func pad(s string, width int) string { return s + strings.Repeat(" ", max(0, width-cells.Width(s))) }

func (c *cli) show(what string) error {
	area, sectionID, key := address(what)
	if area == "" {
		all, err := c.service.Areas(c.ctx)
		if err != nil || c.flags.JSON {
			return errors.Join(err, c.json(all))
		}
		for _, a := range all {
			c.printf("%s  %s\n", pad(a.ID, 10), a.Help)
		}
		c.printf("\nsystem-config show AREA shows its settings; system-config --help shows the rest.\n")
		return nil
	}
	a, err := c.service.Read(c.ctx, area)
	if err == nil {
		a, err = pick(a, sectionID, key)
	}
	if err != nil {
		return err
	}
	if c.flags.JSON {
		return c.json(a)
	}
	c.print(a)
	return nil
}

// pick leaves what was asked for of an area.
func pick(a settings.Area, sectionID, key string) (settings.Area, error) {
	if sectionID != "" {
		s, ok := a.Section(sectionID)
		if !ok {
			return a, fmt.Errorf("%s has no section %q", a.ID, sectionID)
		}
		if key != "" {
			r, ok := s.Record(key)
			if !ok {
				return a, fmt.Errorf("%s/%s has no %q", a.ID, sectionID, key)
			}
			s.Records = []settings.Record{r}
		}
		a.Sections = []settings.Section{s}
	}
	return a, nil
}

func (c *cli) print(a settings.Area) {
	if len(a.Sections) == 0 {
		c.printf("This machine has nothing to set here.\n")
	}
	for i, s := range a.Sections {
		if i > 0 {
			c.printf("\n")
		}
		c.printf("%s  (%s/%s)\n", s.Title, a.ID, s.ID)
		if s.Help != "" {
			c.printf("  %s\n", s.Help)
		}
		if s.List && len(s.Records) == 0 {
			c.printf("  none\n")
		}
		for _, r := range s.Records {
			indent := "  "
			if s.List {
				c.printf("  %s", r.Key)
				if r.Title != r.Key {
					c.printf("  %s", r.Title)
				}
				c.printf("\n")
				indent = "    "
			}
			for _, f := range s.Fields {
				if f.Kind == settings.Secret || f.ReadOnly && r.Values[f.ID] == "" {
					continue
				}
				name := ""
				if !f.ReadOnly {
					name = "  [" + f.ID + "]"
				}
				c.printf("%s%s  %s%s\n", indent, pad(f.Title, 24), f.Show(r.Values[f.ID]), name)
			}
			c.actions(indent, r.Actions)
		}
		c.actions("  ", s.Actions)
	}
}

// watch shows settings, then what changes about them, until it is stopped.
func (c *cli) watch(what string) error {
	area, sectionID, key := address(what)
	var last map[string]string
	var order []string
	err := c.service.Watch(c.ctx, area, func(a settings.Area) {
		a, err := pick(a, sectionID, key)
		if err != nil { // it went away, or is not there yet
			a.Sections = nil
		}
		if c.flags.JSON {
			_ = json.NewEncoder(c.out).Encode(a) // each on a line of its own
			return
		}
		now, lines := facts(a)
		if last == nil {
			c.print(a)
		}
		for _, path := range order {
			if _, here := now[path]; !here && last != nil {
				c.printf("%s  gone\n", path)
			}
		}
		for _, path := range lines {
			if before, known := last[path]; last != nil && (!known || before != now[path]) {
				c.printf("%s  %s\n", path, now[path])
			}
		}
		last, order = now, lines
	})
	if c.ctx.Err() != nil {
		return nil
	}
	return err
}

// facts are the values of an area by their address, and the order they come in.
func facts(a settings.Area) (map[string]string, []string) {
	values, order := map[string]string{}, []string{}
	for _, s := range a.Sections {
		for _, r := range s.Records {
			at := a.ID + "/" + s.ID
			if s.List {
				at += "/" + r.Key
				values[at], order = r.Title, append(order, at)
			}
			for _, f := range s.Fields {
				if f.Kind != settings.Secret {
					path := at + " " + f.ID
					values[path], order = f.Show(r.Values[f.ID]), append(order, path)
				}
			}
		}
	}
	return values, order
}

func (c *cli) actions(indent string, actions []settings.Action) {
	for _, a := range actions {
		c.printf("%sdo %s: %s", indent, a.ID, a.Title)
		for _, f := range a.Fields {
			c.printf(" %s=…", f.ID)
		}
		c.printf("\n")
	}
}

// find reads the section a request is for. Where it is not named, it is the one
// that fits.
func (c *cli) find(what string, fits func(settings.Section, string) bool) (settings.Area, settings.Section, string, error) {
	area, sectionID, key := address(what)
	a, err := c.service.Read(c.ctx, area)
	if err != nil {
		return a, settings.Section{}, "", err
	}
	if sectionID != "" {
		s, ok := a.Section(sectionID)
		if !ok {
			return a, s, "", fmt.Errorf("%s has no section %q", area, sectionID)
		}
		return a, s, key, nil
	}
	var found []settings.Section
	for _, s := range a.Sections {
		if fits(s, "") {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return a, settings.Section{}, "", fmt.Errorf("say where, as 'system-config show %s' names it: %s/section or %s/section/name", area, area, area)
	}
	return a, found[0], "", nil
}

func (c *cli) choices(what, field string) error {
	_, s, _, err := c.find(what, func(s settings.Section, _ string) bool { _, ok := s.Field(field); return ok })
	if err != nil {
		return err
	}
	f, ok := s.Field(field)
	if !ok || len(f.Options) == 0 {
		return fmt.Errorf("%q has no list of choices here", field)
	}
	if c.flags.JSON {
		return c.json(f.Options)
	}
	for _, o := range f.Options {
		if o.Title != "" {
			c.printf("%s  %s\n", o.Value, o.Title)
		} else {
			c.printf("%s\n", o.Value)
		}
	}
	return nil
}

func (c *cli) change(what, action string, words []string) error {
	given := settings.Values{}
	for _, w := range words {
		id, v, ok := strings.Cut(w, "=")
		if !ok {
			return fmt.Errorf("write %q as setting=value", w)
		}
		given[id] = v
	}
	a, s, key, err := c.find(what, func(s settings.Section, key string) bool {
		if action != "" {
			_, ok := s.Action(key, action)
			return ok
		}
		for id := range given {
			if _, ok := s.Field(id); !ok || s.List {
				return false
			}
		}
		return true
	})
	if err != nil {
		return err
	}
	r := settings.Request{Area: a.ID, Section: s.ID, Key: key, Action: action, Values: given, Replace: c.flags.Replace}
	fields := s.Fields
	if action != "" {
		act, ok := s.Action(key, action)
		if !ok {
			return fmt.Errorf("%q is not possible here now; see 'system-config show %s'", action, what)
		}
		fields = act.Fields
		if act.Confirm != "" && !c.confirm(act.Confirm) {
			return errors.New("nothing was changed; use --yes to confirm without being asked")
		}
	}
	if err = c.secrets(fields, given, action != ""); err != nil {
		return err
	}
	return c.apply(r)
}

// secrets fills in passwords. They are never taken from the command line, which
// other users can see.
func (c *cli) secrets(fields []settings.Field, given settings.Values, ask bool) error {
	for _, f := range fields {
		if f.Kind != settings.Secret {
			continue
		}
		v, ok := given[f.ID]
		switch {
		case ok && v != "-":
			return fmt.Errorf("leave out %s to be asked for it, or write %s=- and send it on standard input; others could see it on the command line", f.ID, f.ID)
		case ok:
			line, err := c.in.ReadString('\n')
			if err != nil && line == "" {
				return fmt.Errorf("no %s on standard input", f.ID)
			}
			given[f.ID] = strings.TrimSuffix(line, "\n")
		case ask && c.terminal:
			prompt := f.Title
			if !f.Required {
				prompt += " (empty for none)"
			}
			b, err := c.secret(prompt)
			if err != nil {
				return err
			}
			given[f.ID] = string(b)
			clear(b)
		}
	}
	return nil
}

func (c *cli) apply(r settings.Request) error {
	pending, err := c.service.Apply(c.ctx, r, func(s string) { c.printf("%s", s) })
	var known *settings.Error
	if errors.As(err, &known) && known.Code == settings.ByHand {
		if r.Replace || !c.terminal || !c.confirm(known.Message+". Replace it?") {
			return fmt.Errorf("%w; --replace overwrites it", err)
		}
		r.Replace = true
		pending, err = c.service.Apply(c.ctx, r, func(s string) { c.printf("%s", s) })
	}
	if err != nil || pending == nil {
		return err
	}
	return c.settle(pending)
}

// settle has a risky change kept, or reversed.
func (c *cli) settle(pending *engine.Pending) error {
	if c.flags.Yes {
		return c.service.Keep(c.ctx)
	}
	seconds := int(time.Until(pending.Until).Round(time.Second).Seconds())
	if !c.terminal {
		c.printf("Changed for %d seconds. Run 'system-config keep' in that time, or it is reversed.\n", seconds)
		return nil
	}
	if c.confirm(fmt.Sprintf("Changed. Without an answer it is reversed in %d seconds. Keep it?", seconds)) {
		return c.service.Keep(c.ctx)
	}
	if _, now, err := c.service.History(c.ctx); err == nil && (now == nil || now.ID != pending.ID) {
		c.printf("Reversed.\n")
		return nil
	}
	if err := c.service.Undo(c.ctx, pending.ID, true); err != nil {
		return err
	}
	c.printf("Reversed.\n")
	return nil
}

// number writes a change's ID; the user's own changes, which are negative, start
// with u.
func number(id int) string {
	if id < 0 {
		return "u" + strconv.Itoa(-id)
	}
	return strconv.Itoa(id)
}

func (c *cli) undo(name string) error {
	id := 0
	if name != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(name, "u"))
		if err != nil || n <= 0 {
			return fmt.Errorf("%q is not a number from 'system-config history'", name)
		}
		id = n
		if strings.HasPrefix(name, "u") {
			id = -n
		}
	}
	err := c.service.Undo(c.ctx, id, c.flags.Replace)
	var known *settings.Error
	if errors.As(err, &known) && known.Code == settings.ByHand && !c.flags.Replace {
		if !c.terminal || !c.confirm(known.Message+". Undo it anyway?") {
			return fmt.Errorf("%w; --replace undoes it anyway", err)
		}
		err = c.service.Undo(c.ctx, id, true)
	}
	return err
}

func (c *cli) history() error {
	all, pending, err := c.service.History(c.ctx)
	if err != nil || c.flags.JSON {
		return errors.Join(err, c.json(map[string]any{"history": all, "pending": pending}))
	}
	for _, e := range all {
		note := ""
		switch {
		case e.Undone:
			note = "  (undone)"
		case pending != nil && pending.ID == e.ID:
			note = "  (waiting to be kept)"
		case e.Undo == nil:
			note = "  (can not be undone)"
		}
		c.printf("%5s  %s  %s  %s%s\n", number(e.ID), e.Time.Local().Format("2006-01-02 15:04"), pad(e.User, 8), e.Title, note)
	}
	return nil
}

// everything reads all areas. One that can not be read, such as sound in a
// remote session, is told and left out.
func (c *cli) everything() ([]settings.Area, error) {
	all, err := c.service.Areas(c.ctx)
	if err != nil {
		return nil, err
	}
	var out []settings.Area
	for _, a := range all {
		full, err := c.service.Read(c.ctx, a.ID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s is left out: %s\n", a.Title, printable(err.Error()))
			continue
		}
		out = append(out, full)
	}
	return out, nil
}

func (c *cli) export(file string) error {
	all, err := c.everything()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(settings.Export(all), "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if file == "-" {
		_, err = c.out.Write(b)
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Close())
}

func (c *cli) load(file string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var setup settings.Setup
	if err = json.Unmarshal(b, &setup); err != nil {
		return fmt.Errorf("%s is not a saved setup: %w", file, err)
	}
	all, err := c.everything()
	if err != nil {
		return err
	}
	requests, notes, err := settings.Import(setup, all)
	if err != nil {
		return err
	}
	for _, n := range notes {
		c.printf("Skipped: %s\n", n)
	}
	if len(requests) == 0 {
		c.printf("This machine already has this setup.\n")
		return nil
	}
	for _, r := range requests {
		c.printf("  %s\n", summary(r))
	}
	if !c.confirm("Make these changes?") {
		return errors.New("nothing was changed; use --yes to confirm without being asked")
	}
	failed := 0
	for _, r := range requests {
		r.Replace = c.flags.Replace
		if err = c.apply(r); err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "%s: %s\n", printable(summary(r)), printable(err.Error()))
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d changes were not made", failed, len(requests))
	}
	return nil
}

func summary(r settings.Request) string {
	s := r.Area + "/" + r.Section
	if r.Key != "" {
		s += "/" + r.Key
	}
	if r.Action != "" {
		s += " " + r.Action
	}
	var values []string
	for id, v := range r.Values {
		values = append(values, id+"="+v)
	}
	slices.Sort(values)
	return strings.TrimSpace(s + " " + strings.Join(values, " "))
}
