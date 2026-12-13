package linux

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// power is the battery, the screen's brightness, and when the machine sleeps.
type power struct{ h *Host }

func (power) About() Area {
	return Area{ID: "power", Title: "Power", Help: "Battery, brightness, sleep, restart"}
}

const logindFile = "etc/systemd/logind.conf.d/50-system-config.conf"

// keys of logind.conf by field, with logind's own defaults.
var logindKeys = []struct{ field, key, standard string }{
	{"lid", "HandleLidSwitch", "suspend"},
	{"button", "HandlePowerKey", "poweroff"},
}

func (p power) entries(dir string) []string {
	all, _ := os.ReadDir(p.h.path(dir))
	var out []string
	for _, e := range all {
		out = append(out, dir+"/"+e.Name())
	}
	return out
}

func (p power) number(name string) float64 {
	n, _ := strconv.ParseFloat(strings.TrimSpace(p.h.read(name)), 64)
	return n
}

func (p power) backlight() string {
	if all := p.entries("sys/class/backlight"); len(all) > 0 {
		return all[0]
	}
	return ""
}

func (p power) Read(context.Context) ([]Section, error) {
	does := Titled("suspend", "Sleep", "poweroff", "Turn off", "ignore", "Do nothing")
	s := Section{ID: "power", Title: "Power", Export: true, Actions: []Action{
		{ID: "sleep", Title: "Sleep now"},
		{ID: "restart", Title: "Restart", Confirm: "Restart the machine now?"},
		{ID: "off", Title: "Turn off", Confirm: "Turn the machine off now?"}}}
	v := Values{}
	for _, battery := range p.entries("sys/class/power_supply") {
		if strings.TrimSpace(p.h.read(battery+"/type")) != "Battery" || strings.TrimSpace(p.h.read(battery+"/scope")) == "Device" {
			continue
		}
		s.Fields = append(s.Fields, Field{ID: "battery", Title: "Battery", Kind: Text, ReadOnly: true})
		v["battery"] = strings.TrimSpace(p.h.read(battery+"/capacity")) + "%, " + strings.ToLower(strings.TrimSpace(p.h.read(battery+"/status")))
		break
	}
	saved := map[string]string{}
	for _, line := range strings.Split(p.h.read(logindFile), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			saved[key] = value
		}
	}
	for i, k := range logindKeys {
		titles := []string{"When the lid closes", "When the power button is pressed"}
		s.Fields = append(s.Fields, Field{ID: k.field, Title: titles[i], Kind: Choice, Required: true, Options: does})
		v[k.field] = k.standard
		if saved[k.key] != "" {
			v[k.field] = saved[k.key]
		}
	}
	s.Records = single(v)
	out := []Section{s}
	if light := p.backlight(); light != "" {
		if most := p.number(light + "/max_brightness"); most > 0 {
			percent := math.Round(p.number(light+"/brightness") * 100 / most)
			out = append(out, Section{ID: "screen", Title: "Screen", Fields: []Field{{ID: "brightness", Title: "Brightness", Help: "Percent", Kind: Number, Min: 1, Max: 100}},
				Records: single(Values{"brightness": strconv.Itoa(int(max(percent, 1)))})})
		}
	}
	return out, nil
}

func (p power) Apply(ctx context.Context, c Change) (*Request, error) {
	if c.Action != "" {
		command := map[string]string{"sleep": "suspend", "restart": "reboot", "off": "poweroff"}[c.Action]
		_, err := p.h.Run(ctx, "", "systemctl", command)
		return nil, err
	}
	if c.Section == "screen" {
		light := p.backlight()
		percent, err := strconv.ParseFloat(c.Values["brightness"], 64)
		if err != nil || light == "" {
			return nil, wrongRequest(c)
		}
		raw := max(1, math.Round(percent*p.number(light+"/max_brightness")/100))
		return nil, os.WriteFile(p.h.path(light+"/brightness"), []byte(strconv.Itoa(int(raw))), 0o644)
	}
	text := generated + "[Login]\n"
	for _, k := range logindKeys {
		text += fmt.Sprintf("%s=%s\n", k.key, c.Values[k.field])
	}
	if err := p.h.writeOwned(logindFile, text, c.Replace); err != nil {
		return nil, err
	}
	_, err := p.h.Run(ctx, "", "systemctl", "reload", "systemd-logind.service")
	return nil, err
}
