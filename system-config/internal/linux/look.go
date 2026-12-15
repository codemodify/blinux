package linux

import (
	"context"
	"os"
	"os/exec"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// look is how programs draw themselves. It is kept where GTK programs and the
// desktop's portal read it, so that open programs, sandboxed ones too, follow at once.
// The effects of a desktop that has them are here too; d is nil where no desktop is known.
type look struct {
	h     *Host
	d     desktop
	style bool // GTK's settings are there
}

const lookSchema = "org.gnome.desktop.interface"

func hasLook() bool {
	_, err := os.Stat("/usr/share/glib-2.0/schemas/" + lookSchema + ".gschema.xml")
	if err == nil {
		_, err = exec.LookPath("gsettings")
	}
	return err == nil
}

func (look) About() Area {
	return Area{ID: "look", Title: "Look", Help: "Dark or light windows, and effects"}
}

func (p look) get(ctx context.Context, key string) (string, error) {
	out, err := p.h.Run(ctx, "", "gsettings", "get", lookSchema, key)
	return strings.Trim(strings.TrimSpace(out), "'"), err
}

func (p look) Read(ctx context.Context) ([]Section, error) {
	var all []Section
	if p.style {
		scheme, err := p.get(ctx, "color-scheme")
		if err != nil {
			return nil, err
		}
		style := "light"
		if scheme == "prefer-dark" {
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
	scheme, theme := "prefer-light", "Adwaita"
	if c.Values["style"] == "dark" {
		scheme, theme = "prefer-dark", "Adwaita-dark"
	}
	// GTK 3 only knows themes by name. One that a person chose stays.
	now, err := p.get(ctx, "gtk-theme")
	if err != nil {
		return nil, err
	}
	if now == "Adwaita" || now == "Adwaita-dark" {
		if _, err = p.h.Run(ctx, "", "gsettings", "set", lookSchema, "gtk-theme", theme); err != nil {
			return nil, err
		}
	}
	_, err = p.h.Run(ctx, "", "gsettings", "set", lookSchema, "color-scheme", scheme)
	return nil, err
}
