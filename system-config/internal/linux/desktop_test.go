package linux

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// fakeDesktop shows whatever is asked.
type fakeDesktop struct {
	all   []screen
	in    input
	saved wanted
	shown []wanted
	fail  error
}

func (d *fakeDesktop) screens(context.Context) ([]screen, error) { return slices.Clone(d.all), nil }
func (d *fakeDesktop) input(context.Context) (input, error)      { return d.in, nil }
func (d *fakeDesktop) idles() bool                               { return true }
func (d *fakeDesktop) animates() bool                            { return true }
func (d *fakeDesktop) show(_ context.Context, all, now wanted, _ bool) error {
	d.saved, d.shown = all, append(d.shown, now)
	if d.fail != nil && (now.Input != nil || now.Screens != nil) {
		return d.fail
	}
	for i, s := range d.all {
		if setup, ok := now.Screens[s.key()]; ok {
			d.all[i].screenSetup = setup
		}
	}
	if now.Input != nil {
		d.in = *now.Input
	}
	return nil
}

func desk(t *testing.T) (*fakeDesktop, screens) {
	h, _ := host(t, nil, nil)
	modes := []string{"1920x1080@60.00", "3840x2160@60.00", "1366x768@59.94"}
	d := &fakeDesktop{all: []screen{
		{Name: "eDP-1", Model: "Laptop", Modes: modes, screenSetup: screenSetup{On: true, Mode: modes[0], Scale: 1}},
		{Name: "DP-1", Model: "Desk", Modes: modes, screenSetup: screenSetup{On: true, Mode: modes[0], Scale: 1, X: 1920}},
		{Name: "DP-2", Model: "Far", Modes: modes, screenSetup: screenSetup{On: true, Mode: modes[0], Scale: 1, X: 3840}},
	}}
	return d, screens{h, d}
}

func (d *fakeDesktop) at(t *testing.T, want ...[2]int) {
	t.Helper()
	for i, s := range d.all {
		if [2]int{s.X, s.Y} != want[i] {
			t.Fatalf("%s is at %d,%d, not %v", s.Name, s.X, s.Y, want[i])
		}
	}
}

func TestScreensKeepTogether(t *testing.T) {
	d, p := desk(t)
	set := func(key string, v Values) {
		t.Helper()
		if err := apply(t, p, Request{Section: "screens", Key: key, Values: v}); err != nil {
			t.Fatal(err)
		}
	}
	sections, _ := p.Read(ctx)
	if v := sections[0].Records[1].Values; v["place"] != "left:DP-2" && v["place"] != "right:eDP-1" {
		t.Fatal(v)
	}
	// A bigger first screen pushes both others.
	set("eDP-1", Values{"mode": "3840x2160@60.00"})
	if d.all[1].X-d.all[0].X != 3840 || d.all[2].X-d.all[1].X != 1920 {
		t.Fatal(d.all)
	}
	set("eDP-1", Values{"scale": "200"})
	if d.all[1].X-d.all[0].X != 1920 {
		t.Fatal(d.all)
	}
	set("DP-2", Values{"place": "below:eDP-1", "rotation": "1"})
	if d.all[2].Y != d.all[0].Y+1080 || d.all[2].X != d.all[0].X {
		t.Fatal(d.all)
	}
	// Off and on again: it returns to its place.
	x := d.all[1].X
	set("DP-1", Values{"on": Off})
	set("DP-1", Values{"on": On})
	if d.all[1].X != x || len(d.saved.Screens) != 3 {
		t.Fatal(d.all, d.saved)
	}
}

func TestScreenRefusals(t *testing.T) {
	d, p := desk(t)
	for name, v := range map[string]Values{"place": {"place": "right:eDP-1"}, "scale": {"scale": "150", "mode": "1366x768@59.94"}} {
		err := apply(t, p, Request{Section: "screens", Key: "DP-2", Values: v})
		if err == nil || !strings.Contains(err.Error(), map[string]string{"place": "already there", "scale": "nearest"}[name]) {
			t.Fatal(name, err)
		}
	}
	d.all = d.all[:1]
	if err := apply(t, p, Request{Section: "screens", Key: "eDP-1", Values: Values{"on": Off}}); err == nil {
		t.Fatal("the only screen was turned off")
	}
	if len(d.shown) != 0 {
		t.Fatal("a refused change reached the desktop")
	}
}

func TestScales(t *testing.T) {
	var titles []string
	for _, s := range scales("1920x1080@60.00") {
		titles = append(titles, percent(s))
	}
	if got := strings.Join(titles, " "); got != "100 120 125 133 150 160 167 188 200" {
		t.Fatal(got)
	}
	if modeTitle("1920x1080@59.94") != "1920 × 1080, 59.94 Hz" || modeTitle("2560x1440@60.00") != "2560 × 1440, 60 Hz" {
		t.Fatal(modeTitle("1920x1080@59.94"), modeTitle("2560x1440@60.00"))
	}
}

func TestMouse(t *testing.T) {
	d, s := desk(t)
	p := pointer{s.h, d}
	d.in = input{RepeatRate: 25, RepeatDelay: 600}
	if sections, _ := p.Read(ctx); len(sections) != 2 {
		t.Fatal("a touchpad without one", sections)
	}
	d.in.touchpad = true
	if err := apply(t, p, Request{Section: "mouse", Values: Values{"speed": "-40", "natural": On}}); err != nil {
		t.Fatal(err)
	}
	if d.in.Speed != -0.4 || !d.in.Natural || d.in.RepeatRate != 25 || d.shown[0].Screens != nil {
		t.Fatal(d.in, d.shown)
	}
	d.fail = os.ErrInvalid
	if err := apply(t, p, Request{Section: "touchpad", Values: Values{"tap": On}}); err == nil {
		t.Fatal("no error")
	}
	if d.saved.Input.PadTap || d.saved.Input.Speed != -0.4 {
		t.Fatal("what was refused is kept", d.saved.Input)
	}
}

const hyprMonitors = `[{"name":"Virtual-1","description":"Red \"Hat\" Monitor","width":1920,"height":1080,"refreshRate":59.99900,"x":0,"y":0,"scale":1.00,
	"transform":0,"disabled":false,"availableModes":["1920x1080@60.00Hz","1920x1080@50.00Hz","1280x800@74.99Hz","1280x800@74.99Hz"]}]`

func TestHyprland(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/config")
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "one")
	settleWait = 0
	answers := map[string]string{"hyprctl -j monitors all": hyprMonitors}
	h, calls := host(t, nil, answers)
	p := hyprland{h}
	all, err := p.screens(ctx)
	if err != nil || all[0].Mode != "1920x1080@60.00" || len(all[0].Modes) != 3 {
		t.Fatal(all, err)
	}
	line := `hl.monitor({ output = "desc:Red \034Hat\034 Monitor", disabled = false, mode = "1280x800@74.99", position = "0x0", scale = 1.000000, transform = 0 })`
	answers["hyprctl eval "+line] = "ok\n"
	area := screens{h, p}
	change := Request{Section: "screens", Key: "Virtual-1", Values: Values{"mode": "1280x800@74.99"}}
	if err = apply(t, area, change); err == nil || !strings.Contains(err.Error(), "did not accept") {
		t.Fatal(err)
	}
	file := filepath.Join(h.Root, "config/system-config/hyprland.lua")
	if text, _ := os.ReadFile(file); strings.Contains(string(text), "hl.monitor") {
		t.Fatal("a refused screen would be tried at the next start")
	}
	h.Run = func(_ context.Context, _, name string, args ...string) (string, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		if strings.HasPrefix(line, "hyprctl eval") {
			answers["hyprctl -j monitors all"] = strings.NewReplacer(`"width":1920,"height":1080,"refreshRate":59.99900`, `"width":1280,"height":800,"refreshRate":74.99400`).Replace(hyprMonitors)
		}
		return answers[line], nil
	}
	if err = apply(t, area, change); err != nil {
		t.Fatal(err, *calls)
	}
	text, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(text), "-- Written by system-config") || !strings.Contains(string(text), line) {
		t.Fatal(string(text))
	}
	if err = os.WriteFile(file, append(text, "-- mine\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err = apply(t, area, Request{Section: "screens", Key: "Virtual-1", Values: Values{"mode": "1920x1080@50.00"}}); err == nil || !strings.Contains(err.Error(), "outside this tool") {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(file); !strings.HasSuffix(string(now), "-- mine\n") {
		t.Fatal("a hand edit was lost")
	}
}

func TestIdle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/config")
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "one")
	shipped, err := os.ReadFile("../../share/hypridle.conf")
	if err != nil || !strings.HasSuffix(string(shipped), idleLines(usualIdle)) {
		t.Fatal("the shipped rules are not what is shown as set", err)
	}
	h, calls := host(t, map[string]string{"usr/bin/hypridle": ""}, map[string]string{"hyprctl -j monitors all": hyprMonitors})
	p := screens{h, hyprland{h}}
	if err = apply(t, p, Request{Section: "lock", Values: Values{"lock_after": "0", "dark_after": "2"}}); err != nil {
		t.Fatal(err)
	}
	text := h.read("config/system-config/hypridle.conf")
	if strings.Contains(text, "lock-session") || !strings.Contains(text, "timeout = 120\n") || !slices.Contains(*calls, "systemctl --user restart hypridle.service") {
		t.Fatal(text, *calls)
	}
	if h.exists("config/system-config/hyprland.lua") {
		t.Fatal("the screens were touched")
	}
	sections, err := p.Read(ctx)
	if v := sections[1].Records[0].Values; err != nil || v["lock_after"] != "0" || v["dark_after"] != "2" {
		t.Fatal(v, err)
	}
	// A restart that fails puts the old rules back.
	run := h.Run
	h.Run = func(ctx context.Context, input, name string, args ...string) (string, error) {
		if name == "systemctl" {
			return "", os.ErrInvalid
		}
		return run(ctx, input, name, args...)
	}
	if err = apply(t, p, Request{Section: "lock", Values: Values{"lock_after": "5"}}); err == nil || h.read("config/system-config/hypridle.conf") != text {
		t.Fatal("refused rules stay", err)
	}
}
