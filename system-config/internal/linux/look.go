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
type look struct{ h *Host }

const lookSchema = "org.gnome.desktop.interface"

func hasLook() bool {
	_, err := os.Stat("/usr/share/glib-2.0/schemas/" + lookSchema + ".gschema.xml")
	if err == nil {
		_, err = exec.LookPath("gsettings")
	}
	return err == nil
}

func (look) About() Area {
	return Area{ID: "look", Title: "Look", Help: "Dark or light windows"}
}

func (p look) get(ctx context.Context, key string) (string, error) {
	out, err := p.h.Run(ctx, "", "gsettings", "get", lookSchema, key)
	return strings.Trim(strings.TrimSpace(out), "'"), err
}

func (p look) Read(ctx context.Context) ([]Section, error) {
	scheme, err := p.get(ctx, "color-scheme")
	if err != nil {
		return nil, err
	}
	style := "light"
	if scheme == "prefer-dark" {
		style = "dark"
	}
	return []Section{{ID: "style", Title: "Style", Export: true,
		Fields: []Field{{ID: "style", Title: "Windows", Help: "Programs with a look of their own may not follow",
			Kind: Choice, Required: true, Options: Titled("dark", "Dark", "light", "Light")}},
		Records: []Record{{Values: Values{"style": style}}}}}, nil
}

func (p look) Apply(ctx context.Context, c Change) (*Request, error) {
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
