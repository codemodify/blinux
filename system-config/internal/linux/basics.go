package linux

import (
	"context"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// machine is the computer's name and what it runs.
type machine struct{ h *Host }

func (machine) About() Area {
	return Area{ID: "machine", Title: "This machine", Help: "Its name, and what it runs"}
}

const hostname1, hostnamePath = "org.freedesktop.hostname1", "/org/freedesktop/hostname1"

var validHostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func (p machine) Read(ctx context.Context) ([]Section, error) {
	var name string
	if err := p.h.property(ctx, hostname1, hostnamePath, hostname1+".StaticHostname", &name); err != nil {
		return nil, err
	}
	system := ""
	for _, line := range strings.Split(p.h.read("etc/os-release"), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			system = strings.Trim(v, `"`)
		}
	}
	return []Section{{ID: "name", Title: "This machine", Fields: []Field{
		{ID: "name", Title: "Name", Help: "How the machine appears on the network: letters, digits and hyphens", Kind: Text, Required: true},
		{ID: "system", Title: "System", Kind: Text, ReadOnly: true},
		{ID: "kernel", Title: "Kernel", Kind: Text, ReadOnly: true},
		{ID: "processors", Title: "Processors", Kind: Text, ReadOnly: true},
		{ID: "memory", Title: "Memory", Kind: Text, ReadOnly: true},
	}, Records: single(Values{"name": name, "system": system, "kernel": strings.TrimSpace(p.h.read("proc/sys/kernel/osrelease")),
		"processors": strconv.Itoa(runtime.NumCPU()), "memory": p.h.memory()})}}, nil
}

func (p machine) Apply(ctx context.Context, c Change) (*Request, error) {
	if !validHostname.MatchString(c.Values["name"]) {
		return nil, Errorf("name", "a name has 1 to 63 letters, digits and hyphens, and no hyphen at an end")
	}
	return nil, p.h.call(ctx, hostname1, hostnamePath, hostname1+".SetStaticHostname", []any{c.Values["name"], false})
}

func size(bytes int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	n, i := float64(bytes), 0
	for n >= 1024 && i < len(units)-1 {
		n, i = n/1024, i+1
	}
	if i == 0 || n >= 100 {
		return strconv.FormatFloat(n, 'f', 0, 64) + " " + units[i]
	}
	return strconv.FormatFloat(n, 'f', 1, 64) + " " + units[i]
}

// clock is the time zone and the clock.
type clock struct{ h *Host }

func (clock) About() Area {
	return Area{ID: "time", Title: "Date and time", Help: "Time zone and clock"}
}

const timedate1, timedatePath = "org.freedesktop.timedate1", "/org/freedesktop/timedate1"
const clockFormat = "2006-01-02 15:04"

func (p clock) Read(ctx context.Context) ([]Section, error) {
	var zone string
	var automatic, synchronized bool
	var zones []string
	for name, result := range map[string]any{"Timezone": &zone, "NTP": &automatic, "NTPSynchronized": &synchronized} {
		if err := p.h.property(ctx, timedate1, timedatePath, timedate1+"."+name, result); err != nil {
			return nil, err
		}
	}
	if err := p.h.call(ctx, timedate1, timedatePath, timedate1+".ListTimezones", nil, &zones); err != nil {
		return nil, err
	}
	if !slices.Contains(zones, zone) {
		zones = append([]string{zone}, zones...)
	}
	now := time.Now()
	if location, err := time.LoadLocation(zone); err == nil {
		now = now.In(location)
	}
	state := "set by hand"
	if automatic {
		state = "waiting for an internet time server"
		if synchronized {
			state = "correct, from an internet time server"
		}
	}
	s := Section{ID: "clock", Title: "Date and time", Export: true, Fields: []Field{
		{ID: "now", Title: "Now", Kind: Text, ReadOnly: true},
		{ID: "state", Title: "Clock", Kind: Text, ReadOnly: true},
		{ID: "zone", Title: "Time zone", Kind: Choice, Required: true, Options: Options(zones...)},
		{ID: "automatic", Title: "Set the clock from the internet", Kind: Switch},
	}, Records: single(Values{"now": now.Format(clockFormat), "state": state, "zone": zone, "automatic": SwitchValue(automatic)})}
	if !automatic {
		s.Actions = []Action{{ID: "set", Title: "Set the clock", Fields: []Field{
			{ID: "time", Title: "Date and time", Help: "For example " + clockFormat, Kind: Text, Required: true}}}}
	}
	return []Section{s}, nil
}

func (p clock) Apply(ctx context.Context, c Change) (*Request, error) {
	if c.Action == "set" {
		zone, err := time.LoadLocation(c.Before["zone"])
		if err != nil {
			return nil, err
		}
		t, err := time.ParseInLocation(clockFormat, c.Values["time"], zone)
		if err != nil {
			return nil, Errorf("time", "write the date and time like %s", clockFormat)
		}
		return nil, p.h.call(ctx, timedate1, timedatePath, timedate1+".SetTime", []any{t.UnixMicro(), false, false})
	}
	if c.Changed("zone") {
		if err := p.h.call(ctx, timedate1, timedatePath, timedate1+".SetTimezone", []any{c.Values["zone"], false}); err != nil {
			return nil, err
		}
	}
	if c.Changed("automatic") {
		return nil, p.h.call(ctx, timedate1, timedatePath, timedate1+".SetNTP", []any{c.Values["automatic"] == On, false})
	}
	return nil, nil
}

// language is the language of programs and the keyboard of the terminal.
type language struct {
	h *Host
	// locks tells that the disk may be encrypted, with a keyboard layout of its own.
	locks bool
}

func (language) About() Area {
	return Area{ID: "language", Title: "Language and keyboard", Help: "Language of programs, and keyboard layout"}
}

const locale1, localePath = "org.freedesktop.locale1", "/org/freedesktop/locale1"

func (p language) Read(ctx context.Context) ([]Section, error) {
	var locale []string
	var keymap string
	if err := p.h.property(ctx, locale1, localePath, locale1+".Locale", &locale); err != nil {
		return nil, err
	}
	if err := p.h.property(ctx, locale1, localePath, locale1+".VConsoleKeymap", &keymap); err != nil {
		return nil, err
	}
	current := "C.UTF-8"
	for _, v := range locale {
		if v, ok := strings.CutPrefix(v, "LANG="); ok {
			current = v
		}
	}
	if keymap == "" {
		keymap = "us"
	}
	locales, err := p.h.list(ctx, "list-locales", current)
	if err != nil {
		return nil, err
	}
	keymaps, err := p.h.list(ctx, "list-keymaps", keymap)
	if err != nil {
		return nil, err
	}
	return []Section{{ID: "language", Title: "Language and keyboard", Export: true, Fields: []Field{
		{ID: "language", Title: "Language", Help: "Used from the next login", Kind: Choice, Required: true, Options: Options(locales...)},
		{ID: "keyboard", Title: "Keyboard", Kind: Choice, Required: true, Options: Options(keymaps...)},
	}, Records: single(Values{"language": current, "keyboard": keymap})}}, nil
}

// list asks localectl for its choices; current is always one of them.
func (h *Host) list(ctx context.Context, what, current string) ([]string, error) {
	out, err := h.Run(ctx, "", "localectl", what)
	if err != nil {
		return nil, err
	}
	all := strings.Fields(out)
	if !slices.Contains(all, current) {
		all = append([]string{current}, all...)
	}
	return all, nil
}

func (p language) Apply(ctx context.Context, c Change) (*Request, error) {
	if c.Changed("language") {
		var locale []string
		if err := p.h.property(ctx, locale1, localePath, locale1+".Locale", &locale); err != nil {
			return nil, err
		}
		locale = slices.DeleteFunc(locale, func(v string) bool { return strings.HasPrefix(v, "LANG=") })
		locale = append(locale, "LANG="+c.Values["language"])
		if err := p.h.call(ctx, locale1, localePath, locale1+".SetLocale", []any{locale, false}); err != nil {
			return nil, err
		}
	}
	if c.Changed("keyboard") {
		if err := p.h.call(ctx, locale1, localePath, locale1+".SetVConsoleKeyboard", []any{c.Values["keyboard"], "", true, false}); err != nil {
			return nil, err
		}
		// The question for the disk password comes before any settings can be read.
		if p.locks {
			_, err := p.h.Run(ctx, "", diskTool, "disk", "keyboard", c.Values["keyboard"])
			return nil, err
		}
	}
	return nil, nil
}
