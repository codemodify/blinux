package linux

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// look is how programs draw themselves: dark or light. It is kept in GTK's own settings
// files, which GTK programs read and the desktop's portal hands on to every other
// program, sandboxed ones too, so that open programs follow at once; no settings
// service (dconf) is needed. The effects of a desktop that has them are here too; d is
// nil where no desktop is known.
type look struct {
	h      *Host
	d      desktop
	style  bool   // there is a desktop to draw dark or light
	config string // the user's settings folder, XDG_CONFIG_HOME
}

// gtkFile is where the person's choice is kept, for a version of GTK.
func (p look) gtkFile(version string) string {
	return filepath.Join(p.config, "gtk-"+version, "settings.ini")
}

// systemGTK is the system's default, which a desktop may give.
const systemGTK = "/etc/xdg/gtk-3.0/settings.ini"

// iniValue is a key's value in the [Settings] part of a GTK settings file, or "".
func iniValue(text, key string) string {
	in := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			in = line == "[Settings]"
			continue
		}
		if k, v, ok := strings.Cut(line, "="); in && ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// withValues sets keys in the [Settings] part of a GTK settings file, keeping the rest.
func withValues(text string, values [][2]string) string {
	var lines []string
	if text != "" {
		lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
	}
	settings := slices.Index(lines, "[Settings]")
	if settings < 0 {
		lines = append(lines, "[Settings]")
		settings = len(lines) - 1
	}
	for _, kv := range values {
		at := -1
		for i := settings + 1; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "["); i++ {
			if k, _, ok := strings.Cut(lines[i], "="); ok && strings.TrimSpace(k) == kv[0] {
				at = i
			}
		}
		line := kv[0] + "=" + kv[1]
		if at >= 0 {
			lines[at] = line
		} else {
			lines = slices.Insert(lines, settings+1, line)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// dark is whether programs are asked to be dark: the person's choice, or the system's.
func (p look) dark() bool {
	for _, file := range []string{p.gtkFile("3.0"), systemGTK} {
		switch iniValue(p.h.read(file), "gtk-application-prefer-dark-theme") {
		case "1", "true":
			return true
		case "0", "false":
			return false
		}
	}
	return false
}

func (look) About() Area {
	return Area{ID: "look", Title: "Look", Help: "Dark or light windows, and effects"}
}

func (p look) Read(ctx context.Context) ([]Section, error) {
	var all []Section
	if p.style {
		style := "light"
		if p.dark() {
			style = "dark"
		}
		all = append(all, Section{ID: "style", Title: "Style", Export: true,
			Fields: []Field{{ID: "style", Title: "Windows", Help: "Programs with a look of their own may not follow",
				Kind: Choice, Required: true, Options: Titled("dark", "Dark", "light", "Light")}},
			Records: []Record{{Values: Values{"style": style}}}})
	}
	if p.d != nil && p.d.animates() {
		s, err := p.effects()
		if err != nil {
			return nil, err
		}
		all = append(all, s)
	}
	return all, nil
}

var turns = Titled("slide", "Slides sideways", "cube", "Turns as a cube, sideways", "cube-up", "Turns as a cube, up and down", "none", "At once")

// effects is the section about how windows come and go.
func (p look) effects() (Section, error) {
	now := usualEffects
	saved, err := p.h.wanted()
	if saved.Effects != nil {
		now = *saved.Effects
	}
	turn := "none"
	switch {
	case now.Cube && now.Vertical:
		turn = "cube-up"
	case now.Cube:
		turn = "cube"
	case now.Slide:
		turn = "slide"
	}
	return Section{ID: "effects", Title: "Effects", Export: true, Fields: []Field{
		{ID: "fade", Title: "Windows fade in", Kind: Switch},
		{ID: "turn", Title: "Going to another workspace", Kind: Choice, Required: true, Options: turns},
		{ID: "wobbly", Title: "Windows wobble as they are dragged", Kind: Switch},
	}, Records: single(Values{"fade": SwitchValue(now.Fade), "turn": turn, "wobbly": SwitchValue(now.Wobbly)})}, err
}

func (p look) Apply(ctx context.Context, c Change) (*Request, error) {
	if c.Section == "effects" {
		turn := c.Values["turn"]
		if p.d == nil || !p.d.animates() {
			return nil, Errorf("", "this desktop has no effects to set")
		}
		if _, known := FindOption(turns, turn); !known {
			return nil, wrongRequest(c)
		}
		e := effects{Fade: c.Values["fade"] == On, Slide: turn == "slide", Cube: turn == "cube" || turn == "cube-up", Vertical: turn == "cube-up", Wobbly: c.Values["wobbly"] == On}
		return nil, p.h.want(ctx, p.d, c.Replace, wanted{Effects: &e})
	}
	if c.Values["style"] != "dark" && c.Values["style"] != "light" {
		return nil, wrongRequest(c)
	}
	dark, theme := "0", "Adwaita"
	if c.Values["style"] == "dark" {
		dark, theme = "1", "Adwaita-dark"
	}
	three := p.h.read(p.gtkFile("3.0"))
	values := [][2]string{{"gtk-application-prefer-dark-theme", dark}}
	// GTK 3 only knows themes by name. One that a person chose stays.
	if now := iniValue(three, "gtk-theme-name"); now == "" || now == "Adwaita" || now == "Adwaita-dark" {
		values = append(values, [2]string{"gtk-theme-name", theme})
	}
	if err := p.h.write(p.gtkFile("3.0"), withValues(three, values), 0o644); err != nil {
		return nil, err
	}
	four := p.h.read(p.gtkFile("4.0"))
	return nil, p.h.write(p.gtkFile("4.0"), withValues(four, values[:1]), 0o644)
}
