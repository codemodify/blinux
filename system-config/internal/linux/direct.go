package linux

import (
	"bufio"
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"time"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// direct is a desktop that takes settings itself and keeps them, through the socket
// desktop-settings in the session's folder. A request and its answer are a line of JSON:
//
//	{"ask": true}                            {"screens": [...], "input": {...}, "touchpad": true,
//	                                          "languages": [{"id": "ru", "name": "Russian"}]}
//	{"set": {"screens": {}, "input": {}, "idle": {}, "effects": {}}}    {} or {"error": "why not"}
//
// Set is everything that was ever set, in the form of wanted; nothing else holds any more.
type direct struct{}

func directSocket() string { return filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "desktop-settings") }

type directAnswer struct {
	Error   string
	Screens []struct {
		Name, Model string
		Modes       []string
		screenSetup
	}
	Input     input
	Touchpad  bool
	Languages []typed
}

func (direct) talk(ctx context.Context, request any) (a directAnswer, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", directSocket())
	if err != nil {
		return a, Errorf("", "these settings are only there while the desktop runs")
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	if err = json.NewEncoder(c).Encode(request); err == nil {
		err = json.NewDecoder(bufio.NewReader(c)).Decode(&a)
	}
	if err != nil {
		return a, Errorf("", "the desktop does not answer: %v", err)
	}
	if a.Error != "" {
		return a, Errorf("", "the desktop refused this: %s", a.Error)
	}
	return a, nil
}

func (d direct) screens(ctx context.Context) ([]screen, error) {
	a, err := d.talk(ctx, map[string]bool{"ask": true})
	if err != nil {
		return nil, err
	}
	models := map[string]int{}
	for _, s := range a.Screens {
		models[s.Model]++
	}
	var out []screen
	for _, s := range a.Screens {
		if models[s.Model] > 1 {
			s.Model = "" // two of the same: only the socket tells them apart
		}
		out = append(out, screen{Name: s.Name, Model: s.Model, Modes: s.Modes, screenSetup: s.screenSetup})
	}
	return out, nil
}

func (d direct) input(ctx context.Context) (input, error) {
	a, err := d.talk(ctx, map[string]bool{"ask": true})
	a.Input.touchpad, a.Input.known = a.Touchpad, a.Languages
	return a.Input, err
}

// Locking and darkening are among its settings.
func (direct) idles() bool { return true }

// Its effects are among its settings too.
func (direct) animates() bool { return true }

func (d direct) show(ctx context.Context, all, now wanted, _ bool) error {
	if _, err := d.talk(ctx, map[string]wanted{"set": all}); err != nil {
		return err
	}
	return settled(ctx, d, now)
}

// running is the desktop that runs now.
type running struct{ h *Host }

func (r running) now() desktop {
	if s, err := os.Stat(directSocket()); err == nil && s.Mode()&fs.ModeSocket != 0 {
		return direct{}
	}
	return hyprland{r.h}
}

func (r running) screens(ctx context.Context) ([]screen, error) { return r.now().screens(ctx) }
func (r running) input(ctx context.Context) (input, error)      { return r.now().input(ctx) }
func (r running) idles() bool                                   { return r.now().idles() }
func (r running) animates() bool                                { return r.now().animates() }
func (r running) show(ctx context.Context, all, now wanted, replace bool) error {
	return r.now().show(ctx, all, now, replace)
}
