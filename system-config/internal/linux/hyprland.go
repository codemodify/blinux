package linux

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// hyprland is the desktop on the Hyprland window manager. It is told what to do
// while it runs, and the same lines are kept in a file its own settings load with
//
//	pcall(dofile, (os.getenv("XDG_CONFIG_HOME") or os.getenv("HOME") .. "/.config") .. "/system-config/hyprland.lua")
type hyprland struct{ h *Host }

func (p hyprland) ctl(ctx context.Context, args ...string) (string, error) {
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		// From another terminal or over SSH: the one that runs.
		args = append([]string{"--instance", "0"}, args...)
	}
	out, err := p.h.Run(ctx, "", "hyprctl", args...)
	if err != nil {
		return "", err
	}
	return out, nil
}

func (p hyprland) ask(ctx context.Context, result any, args ...string) error {
	out, err := p.ctl(ctx, append([]string{"-j"}, args...)...)
	if err == nil {
		err = json.Unmarshal([]byte(out), result)
	}
	if err != nil {
		return Errorf("", "these settings are only there while the desktop runs")
	}
	return nil
}

func (p hyprland) screens(ctx context.Context) ([]screen, error) {
	var all []struct {
		Name, Description  string
		Width, Height      int
		RefreshRate, Scale float64
		X, Y, Transform    int
		Disabled           bool
		AvailableModes     []string
	}
	if err := p.ask(ctx, &all, "monitors", "all"); err != nil {
		return nil, err
	}
	saved, err := p.h.wanted()
	if err != nil {
		return nil, err
	}
	models := map[string]int{}
	for _, m := range all {
		models[m.Description]++
	}
	var out []screen
	for _, m := range all {
		s := screen{Name: m.Name, Model: m.Description}
		if models[m.Description] > 1 {
			s.Model = "" // two of the same: only the socket tells them apart
		}
		for _, mode := range m.AvailableModes {
			if mode = strings.TrimSuffix(mode, "Hz"); !slices.Contains(s.Modes, mode) {
				s.Modes = append(s.Modes, mode)
			}
		}
		s.screenSetup = screenSetup{On: !m.Disabled, Scale: m.Scale, X: m.X, Y: m.Y, Rotation: m.Transform % 4,
			Mode: closest(s.Modes, m.Width, m.Height, m.RefreshRate)}
		if m.Disabled {
			// It has no resolution now: the one it had, else its own first choice.
			s.screenSetup = screenSetup{Scale: 1}
			if old, ok := saved.Screens[s.key()]; ok {
				s.screenSetup = old
				s.On = false
			} else if len(s.Modes) > 0 {
				s.Mode = s.Modes[0]
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// closest is the listed mode that is shown. The rate is told with more digits.
func closest(modes []string, width, height int, rate float64) string {
	size, best, off := fmt.Sprintf("%dx%d@", width, height), "", math.Inf(1)
	for _, m := range modes {
		if text, ok := strings.CutPrefix(m, size); ok {
			r, _ := strconv.ParseFloat(text, 64)
			if d := math.Abs(r - rate); d < off {
				best, off = m, d
			}
		}
	}
	if best == "" {
		best = fmt.Sprintf("%s%.2f", size, rate)
	}
	return best
}

func (p hyprland) input(ctx context.Context) (input, error) {
	var failed error
	get := func(name string) (o struct {
		Float float64
		Str   string
		Bool  bool
		Int   int
	}) {
		if failed == nil {
			failed = p.ask(ctx, &o, "getoption", "input:"+name)
		}
		return o
	}
	i := input{Speed: get("sensitivity").Float, Flat: get("accel_profile").Str == "flat", LeftHanded: get("left_handed").Bool,
		Natural: get("natural_scroll").Bool, PadTap: get("touchpad:tap_to_click").Bool, PadNatural: get("touchpad:natural_scroll").Bool,
		PadQuiet: get("touchpad:disable_while_typing").Bool, RepeatRate: get("repeat_rate").Int, RepeatDelay: get("repeat_delay").Int,
		NumLock: get("numlock_by_default").Bool}
	var devices struct{ Mice []struct{ Name string } }
	if failed == nil {
		failed = p.ask(ctx, &devices, "devices")
	}
	for _, m := range devices.Mice {
		name := strings.ToLower(m.Name)
		i.touchpad = i.touchpad || strings.Contains(name, "touchpad") || strings.Contains(name, "trackpad")
	}
	return i, failed
}

// lua is a text in Lua. Screens choose their own names, so nothing in one may end it.
func lua(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(s) {
		if c < ' ' || c == '"' || c == '\\' || c == 0x7f {
			fmt.Fprintf(&b, "\\%03d", c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func hyprlandLines(w wanted) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(w.Screens)) {
		s := w.Screens[name]
		if !s.On {
			out = append(out, fmt.Sprintf("hl.monitor({ output = %s, disabled = true })", lua(name)))
			continue
		}
		out = append(out, fmt.Sprintf("hl.monitor({ output = %s, disabled = false, mode = %s, position = %s, scale = %s, transform = %d })",
			lua(name), lua(s.Mode), lua(fmt.Sprintf("%dx%d", s.X, s.Y)), strconv.FormatFloat(s.Scale, 'f', 6, 64), s.Rotation))
	}
	if i := w.Input; i != nil {
		profile := "adaptive"
		if i.Flat {
			profile = "flat"
		}
		out = append(out, fmt.Sprintf("hl.config({ input = { sensitivity = %.2f, accel_profile = %s, left_handed = %t, natural_scroll = %t, "+
			"repeat_rate = %d, repeat_delay = %d, numlock_by_default = %t, "+
			"touchpad = { tap_to_click = %t, natural_scroll = %t, disable_while_typing = %t } } })",
			i.Speed, lua(profile), i.LeftHanded, i.Natural, i.RepeatRate, i.RepeatDelay, i.NumLock, i.PadTap, i.PadNatural, i.PadQuiet))
	}
	return out
}

func (hyprland) file(name string) (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "system-config", name), nil
}

const idleService = "hypridle.service"

func (p hyprland) idles() bool { return p.h.exists("usr/bin/hypridle") }

// idleLines are rules for hypridle. The distribution runs it as hypridle.service with
// its own settings followed by these, or by idleDefaults where there are none.
func idleLines(i idle) string {
	var b strings.Builder
	rule := func(minutes int, do, undo string) {
		if minutes > 0 {
			fmt.Fprintf(&b, "\nlistener {\n    timeout = %d\n    on-timeout = %s\n", minutes*60, do)
			if undo != "" {
				fmt.Fprintf(&b, "    on-resume = %s\n", undo)
			}
			b.WriteString("}\n")
		}
	}
	rule(i.Lock, "loginctl lock-session", "")
	rule(i.Dark, `hyprctl dispatch 'hl.dsp.dpms({action = "off"})'`, `hyprctl dispatch 'hl.dsp.dpms({action = "on"})'`)
	return b.String()
}

func (p hyprland) showIdle(ctx context.Context, i *idle, replace bool) error {
	if !p.idles() {
		return nil
	}
	name, err := p.file("hypridle.conf")
	if err != nil {
		return err
	}
	if i == nil {
		if !p.h.exists(name) {
			return nil
		}
		i = &usualIdle
	}
	if err = p.h.writeOwned(name, generated+idleLines(*i), replace); err != nil {
		return err
	}
	_, err = p.h.Run(ctx, "", "systemctl", "--user", "restart", idleService)
	return err
}

func (p hyprland) show(ctx context.Context, all, now wanted, replace bool) error {
	if now.Idle != nil || now.Input == nil && len(now.Screens) == 0 {
		if err := p.showIdle(ctx, all.Idle, replace); err != nil || now.Idle != nil {
			return err
		}
	}
	name, err := p.file("hyprland.lua")
	if err != nil {
		return err
	}
	text := strings.Replace(generated, "#", "--", 1) + strings.Join(hyprlandLines(all), "\n") + "\n"
	if err = p.h.writeOwned(name, text, replace); err != nil {
		return err
	}
	lines := hyprlandLines(now)
	if len(lines) == 0 {
		return nil
	}
	if out, err := p.ctl(ctx, "eval", strings.Join(lines, " ")); err != nil {
		return err
	} else if out = strings.TrimSpace(out); out != "ok" {
		return Errorf("", "the desktop refused this: %s", out)
	}
	return p.settled(ctx, now)
}

// settled waits until the screens show what was asked. A screen that can not do
// it is left as it was, without an error from the desktop.
func (p hyprland) settled(ctx context.Context, w wanted) error {
	for try := 0; ; try++ {
		all, err := p.screens(ctx)
		if err != nil {
			return err
		}
		wrong := ""
		for _, s := range all {
			if asked, ok := w.Screens[s.key()]; ok && (asked.On != s.On || asked.On && (asked.Mode != s.Mode || math.Abs(asked.Scale-s.Scale) > 0.01)) {
				wrong = s.Name
			}
		}
		if wrong == "" {
			return nil
		}
		if try == settleTries {
			return Errorf("", "%s did not accept this", wrong)
		}
		time.Sleep(settleWait)
	}
}

const settleTries = 20

var settleWait = 150 * time.Millisecond
