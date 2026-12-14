package linux

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// screens are the monitors of the person who is logged in.
type screens struct {
	h *Host
	d desktop
}

func (screens) About() Area {
	return Area{ID: "screens", Title: "Screens", Help: "Resolution, size of text, and how screens stand together"}
}

var rotations = Titled("0", "Upright", "1", "Turned left", "2", "Upside down", "3", "Turned right")

// A screen that shows nothing can not be answered on, so it returns by itself.
const screenKeepWithin = 20

func (p screens) Read(ctx context.Context) ([]Section, error) {
	all, err := p.d.screens(ctx)
	if err != nil {
		return nil, err
	}
	s := Section{ID: "screens", Title: "Screens", List: true, KeepWithin: screenKeepWithin, Fields: []Field{
		{ID: "on", Title: "On", Kind: Switch},
		{ID: "mode", Title: "Resolution", Kind: Choice, Required: true},
		{ID: "scale", Title: "Size of text and windows", Kind: Choice, Required: true},
		{ID: "rotation", Title: "Rotation", Kind: Choice, Required: true, Options: rotations},
	}}
	modes, sizes, places := &s.Fields[1], &s.Fields[2], []Option{{Value: "", Title: "By itself"}}
	for _, one := range all {
		for _, m := range one.Modes {
			addOption(&modes.Options, m, modeTitle(m))
		}
		addOption(&modes.Options, one.Mode, modeTitle(one.Mode))
		for _, n := range scales(one.Mode) {
			addOption(&sizes.Options, percent(n), percent(n)+"%")
		}
		addOption(&sizes.Options, percent(steps(one.Scale)), percent(steps(one.Scale))+"%")
		for _, side := range sides {
			places = append(places, Option{Value: side.id + ":" + one.Name, Title: side.title + " " + one.Name})
		}
	}
	slices.SortFunc(sizes.Options, func(a, b Option) int {
		x, _ := strconv.Atoi(a.Value)
		y, _ := strconv.Atoi(b.Value)
		return cmp.Compare(x, y)
	})
	if len(all) > 1 {
		s.Fields = append(s.Fields, Field{ID: "place", Title: "Place", Kind: Choice, Options: places})
	}
	for _, one := range all {
		title := one.Name
		if one.Model != "" {
			title = one.Model + " (" + one.Name + ")"
		}
		v := Values{"on": SwitchValue(one.On), "mode": one.Mode, "scale": percent(steps(one.Scale)), "rotation": strconv.Itoa(one.Rotation)}
		if len(all) > 1 {
			v["place"] = place(one, all)
		}
		s.Records = append(s.Records, Record{Key: one.Name, Title: title, Values: v})
	}
	lock, err := p.idle()
	return []Section{s, lock}, err
}

func addOption(all *[]Option, value, title string) {
	if _, known := FindOption(*all, value); !known && value != "" {
		*all = append(*all, Option{Value: value, Title: title})
	}
}

var sides = []struct{ id, title string }{{"right", "Right of"}, {"left", "Left of"}, {"above", "Above"}, {"below", "Below"}}

// beside is where a screen of this size goes on a side of another.
func beside(side string, s, other screenSetup) (int, int) {
	width, height := s.size()
	w, h := other.size()
	switch side {
	case "left":
		return other.X - width, other.Y
	case "above":
		return other.X, other.Y - height
	case "below":
		return other.X, other.Y + h
	}
	return other.X + w, other.Y
}

// place says where a screen stands, when that is exactly beside another one.
func place(s screen, all []screen) string {
	for _, other := range all {
		if other.Name == s.Name || !other.On || !s.On {
			continue
		}
		for _, side := range sides {
			if x, y := beside(side.id, s.screenSetup, other.screenSetup); x == s.X && y == s.Y {
				return side.id + ":" + other.Name
			}
		}
	}
	return ""
}

// idle is the section about locking, and what happens when nobody is there.
func (p screens) idle() (Section, error) {
	s := Section{ID: "lock", Title: "Lock", Actions: []Action{{ID: "lock", Title: "Lock now"}}}
	if !p.d.idles() {
		return s, nil
	}
	now := usualIdle
	saved, err := p.h.wanted()
	if saved.Idle != nil {
		now = *saved.Idle
	}
	s.Export = true
	s.Fields = []Field{
		{ID: "lock_after", Title: "Lock when nobody is there", Help: "A film that plays counts as somebody. The screen always locks before the machine sleeps", Kind: Choice, Required: true, Options: afterMinutes(now.Lock)},
		{ID: "dark_after", Title: "Turn the screen off", Kind: Choice, Required: true, Options: afterMinutes(now.Dark)}}
	s.Records = single(Values{"lock_after": strconv.Itoa(now.Lock), "dark_after": strconv.Itoa(now.Dark)})
	return s, err
}

func afterMinutes(now int) []Option {
	all := []Option{{Value: "0", Title: "Never"}, {Value: "1", Title: "After a minute"}}
	for _, n := range []int{2, 5, 10, 15, 30, 60, now} {
		addOption(&all, strconv.Itoa(n), fmt.Sprintf("After %d minutes", n))
	}
	return all
}

// lock asks the desktop of this user to lock. It is told through logind, as before a
// sleep, so that whatever locks here is the same each time.
func (p screens) lock(ctx context.Context) error {
	out, err := p.h.Run(ctx, "", "loginctl", "show-user", strconv.Itoa(os.Getuid()), "--property=Display", "--value")
	if err != nil {
		return err
	}
	session := strings.TrimSpace(out)
	if session == "" {
		return Errorf("", "you have no desktop running here")
	}
	_, err = p.h.Run(ctx, "", "loginctl", "lock-session", session)
	return err
}

func (p screens) Apply(ctx context.Context, c Change) (*Request, error) {
	if c.Section == "lock" && c.Action == "lock" {
		return nil, p.lock(ctx)
	}
	if c.Section == "lock" && c.Action == "" {
		lock, err := strconv.Atoi(c.Values["lock_after"])
		dark, err2 := strconv.Atoi(c.Values["dark_after"])
		if err != nil || err2 != nil {
			return nil, wrongRequest(c)
		}
		return nil, p.h.want(ctx, p.d, c.Replace, wanted{Idle: &idle{Lock: lock, Dark: dark}})
	}
	all, err := p.d.screens(ctx)
	if err != nil {
		return nil, err
	}
	before := slices.Clone(all)
	var s *screen
	on := 0
	for i := range all {
		if all[i].Name == c.Key {
			s = &all[i]
		} else if all[i].On {
			on++
		}
	}
	if s == nil || c.Action != "" {
		return nil, wrongRequest(c)
	}
	if c.Values["on"] == Off && on == 0 {
		return nil, Errorf("on", "this is the only screen that is on")
	}
	if c.Changed("mode") && !slices.Contains(s.Modes, c.Values["mode"]) {
		return nil, Errorf("mode", "%s can not show %s", s.Name, modeTitle(c.Values["mode"]))
	}
	asked, err := strconv.ParseFloat(c.Values["scale"], 64)
	if err != nil {
		return nil, wrongRequest(c)
	}
	scale := steps(s.Scale)
	s.On, s.Mode = c.Values["on"] == On, c.Values["mode"]
	if fits := scales(s.Mode); c.Changed("mode") || c.Changed("scale") {
		n := nearest(fits, asked/100)
		if c.Changed("scale") && percent(n) != c.Values["scale"] {
			return nil, Errorf("scale", "%s%% does not fit this resolution. The nearest that does is %s%%", c.Values["scale"], percent(n))
		}
		scale = n
	}
	s.Scale = float64(scale) / scaleStep
	s.Rotation, _ = strconv.Atoi(c.Values["rotation"])
	if side, name, ok := strings.Cut(c.Values["place"], ":"); ok {
		if name == s.Name {
			return nil, Errorf("place", "a screen can not stand beside itself")
		}
		for _, other := range all {
			if other.Name == name {
				s.X, s.Y = beside(side, s.screenSetup, other.screenSetup)
			}
		}
	}
	if !c.Changed("place") {
		follow(before, all, s.Name)
	}
	for _, other := range all {
		if other.Name == s.Name || !s.On || !other.On || !overlap(s.screenSetup, other.screenSetup) {
			continue
		}
		if c.Changed("place") {
			return nil, Errorf("place", "%s is already there", other.Name)
		}
		// Turned on where another stands: after the last one.
		for _, o := range all {
			if width, _ := o.size(); o.On && o.Name != s.Name {
				s.X, s.Y = max(s.X, o.X+width), o.Y
			}
		}
	}
	now := wanted{Screens: map[string]screenSetup{}}
	for _, one := range all {
		// The others too: without a saved place they would move with this one.
		now.Screens[one.key()] = one.screenSetup
	}
	return nil, p.h.want(ctx, p.d, c.Replace, now)
}

// follow moves the screens that stood beside a changed one, and those beside them.
func follow(before, all []screen, changed string) {
	done := map[string]bool{changed: true}
	for again := true; again; {
		again = false
		for i := range all {
			if done[all[i].Name] || !all[i].On {
				continue
			}
			for j := range all {
				if !done[all[j].Name] || !before[j].On || !all[j].On || done[all[i].Name] {
					continue
				}
				for _, side := range sides {
					if x, y := beside(side.id, before[i].screenSetup, before[j].screenSetup); x == before[i].X && y == before[i].Y {
						all[i].X, all[i].Y = beside(side.id, all[i].screenSetup, all[j].screenSetup)
						done[all[i].Name], again = true, true
						break
					}
				}
			}
		}
	}
}

func overlap(a, b screenSetup) bool {
	aw, ah := a.size()
	bw, bh := b.size()
	return a.X < b.X+bw && b.X < a.X+aw && a.Y < b.Y+bh && b.Y < a.Y+ah
}

// pointer is the mouse, the touchpad and the keyboard's feel.
type pointer struct {
	h *Host
	d desktop
}

func (pointer) About() Area {
	return Area{ID: "input", Title: "Mouse and keyboard", Help: "Speed, scrolling, touchpad and key repeat"}
}

func (p pointer) Read(ctx context.Context) ([]Section, error) {
	i, err := p.d.input(ctx)
	if err != nil {
		return nil, err
	}
	out := []Section{{ID: "mouse", Title: "Mouse", Export: true, Fields: []Field{
		{ID: "speed", Title: "Speed", Help: "From -100, slow, to 100, fast", Kind: Number, Min: -100, Max: 100, Required: true},
		{ID: "flat", Title: "Same speed for slow and fast moves", Kind: Switch},
		{ID: "natural", Title: "Scroll as on a phone", Help: "The page follows the fingers", Kind: Switch},
		{ID: "left", Title: "Left-handed", Kind: Switch},
	}, Records: single(Values{"speed": fmt.Sprintf("%.0f", i.Speed*100), "flat": SwitchValue(i.Flat), "natural": SwitchValue(i.Natural), "left": SwitchValue(i.LeftHanded)})}}
	if i.touchpad {
		out = append(out, Section{ID: "touchpad", Title: "Touchpad", Export: true, Fields: []Field{
			{ID: "tap", Title: "Tap to click", Kind: Switch},
			{ID: "natural", Title: "Scroll as on a phone", Help: "The page follows the fingers", Kind: Switch},
			{ID: "quiet", Title: "Off while typing", Kind: Switch},
		}, Records: single(Values{"tap": SwitchValue(i.PadTap), "natural": SwitchValue(i.PadNatural), "quiet": SwitchValue(i.PadQuiet)})})
	}
	out = append(out, Section{ID: "keys", Title: "Keyboard", Export: true, Fields: []Field{
		{ID: "delay", Title: "Wait before a held key repeats", Help: "Milliseconds", Kind: Number, Min: 100, Max: 2000, Required: true},
		{ID: "rate", Title: "Repeats in a second", Kind: Number, Min: 1, Max: 100, Required: true},
		{ID: "numlock", Title: "Num Lock at start", Kind: Switch},
	}, Records: single(Values{"delay": strconv.Itoa(i.RepeatDelay), "rate": strconv.Itoa(i.RepeatRate), "numlock": SwitchValue(i.NumLock)})})
	if len(i.known) > 0 {
		out = append(out, i.languages())
	}
	return out, nil
}

// languages are those to type in, besides the machine's keyboard.
func (i input) languages() Section {
	s := Section{ID: "languages", Title: "More languages to type", List: true, Export: true, Add: "add", KeyField: "language",
		Help: "Super+Space goes to the next one. The keyboard chosen under Language and keyboard is always the first"}
	names := map[string]string{}
	var options []Option
	for _, l := range i.known {
		names[l.ID] = l.Name
		if !slices.Contains(i.Languages, l.ID) {
			options = append(options, Option{Value: l.ID, Title: l.Name})
		}
	}
	s.Actions = []Action{{ID: "add", Title: "Add a language", Fields: []Field{{ID: "language", Title: "Language", Kind: Choice, Required: true, Options: options}}}}
	for _, id := range i.Languages {
		s.Records = append(s.Records, Record{Key: id, Title: cmp.Or(names[id], id), Values: Values{}, Actions: []Action{{ID: "remove", Title: "Remove"}}})
	}
	return s
}

func (p pointer) Apply(ctx context.Context, c Change) (*Request, error) {
	i, err := p.d.input(ctx)
	if err != nil {
		return nil, err
	}
	on := func(field string) bool { return c.Values[field] == On }
	number := func(field string) int { n, _ := strconv.Atoi(c.Values[field]); return n }
	if c.Section == "languages" {
		undo := &Request{Area: "input", Section: "languages"}
		switch at := slices.Index(i.Languages, c.Key); {
		case c.Action == "add" && c.Values["language"] != "":
			id := c.Values["language"]
			if slices.Contains(i.Languages, id) {
				return nil, Errorf("language", "this language is already there")
			}
			i.Languages = append(i.Languages, id)
			undo.Key, undo.Action = id, "remove"
		case c.Action == "remove" && at >= 0:
			i.Languages = slices.Delete(i.Languages, at, at+1)
			undo.Action, undo.Values = "add", Values{"language": c.Key}
		default:
			return nil, wrongRequest(c)
		}
		return undo, p.h.want(ctx, p.d, c.Replace, wanted{Input: &i})
	}
	switch c.Section {
	case "mouse":
		i.Speed, i.Flat, i.Natural, i.LeftHanded = float64(number("speed"))/100, on("flat"), on("natural"), on("left")
	case "touchpad":
		i.PadTap, i.PadNatural, i.PadQuiet = on("tap"), on("natural"), on("quiet")
	case "keys":
		i.RepeatDelay, i.RepeatRate, i.NumLock = number("delay"), number("rate"), on("numlock")
	default:
		return nil, wrongRequest(c)
	}
	return nil, p.h.want(ctx, p.d, c.Replace, wanted{Input: &i})
}
