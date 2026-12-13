package linux

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// sound belongs to the user who is logged in, so it runs as that user.
type sound struct{ h *Host }

func (sound) About() Area {
	return Area{ID: "sound", Title: "Sound", Help: "Speakers, microphone and volume"}
}

type soundDevice struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Mute        bool   `json:"mute"`
	Volume      map[string]struct {
		Percent string `json:"value_percent"`
	} `json:"volume"`
}

func (d soundDevice) volume() string {
	loudest := 0
	for _, v := range d.Volume {
		n, _ := strconv.Atoi(strings.TrimSuffix(v.Percent, "%"))
		loudest = max(loudest, n)
	}
	return strconv.Itoa(loudest)
}

func (p sound) ask(ctx context.Context, result any, args ...string) error {
	out, err := p.h.Run(ctx, "", "pactl", append([]string{"--format=json"}, args...)...)
	if err != nil {
		return Errorf("", "sound is not available in this session: %s", strings.TrimPrefix(err.Error(), "pactl: "))
	}
	return json.Unmarshal([]byte(out), result)
}

func (p sound) Read(ctx context.Context) ([]Section, error) {
	var info struct {
		Sink   string `json:"default_sink_name"`
		Source string `json:"default_source_name"`
	}
	if err := p.ask(ctx, &info, "info"); err != nil {
		return nil, err
	}
	var out []Section
	for _, kind := range []struct{ id, title, list, device, current string }{
		{"output", "Output", "sinks", "Speakers", info.Sink}, {"input", "Input", "sources", "Microphone", info.Source}} {
		var all []soundDevice
		if err := p.ask(ctx, &all, "list", kind.list); err != nil {
			return nil, err
		}
		var options []Option
		var chosen *soundDevice
		for i, d := range all {
			// A monitor is a recording of an output, not a microphone.
			if strings.HasSuffix(d.Name, ".monitor") {
				continue
			}
			options = append(options, Option{Value: d.Name, Title: d.Description})
			if d.Name == kind.current {
				chosen = &all[i]
			}
		}
		if chosen == nil {
			continue
		}
		out = append(out, Section{ID: kind.id, Title: kind.title, Fields: []Field{
			{ID: "device", Title: kind.device, Kind: Choice, Required: true, Options: options},
			{ID: "volume", Title: "Volume", Help: "Percent", Kind: Number, Max: 150},
			{ID: "mute", Title: "Muted", Kind: Switch},
		}, Records: single(Values{"device": chosen.Name, "volume": chosen.volume(), "mute": SwitchValue(chosen.Mute)})})
	}
	return out, nil
}

func (p sound) Apply(ctx context.Context, c Change) (*Request, error) {
	kind := map[string]string{"output": "sink", "input": "source"}[c.Section]
	set := func(args ...string) error { _, err := p.h.Run(ctx, "", "pactl", args...); return err }
	if c.Changed("device") {
		if err := set("set-default-"+kind, c.Values["device"]); err != nil {
			return nil, err
		}
	}
	if c.Changed("volume") {
		if err := set("set-"+kind+"-volume", c.Values["device"], c.Values["volume"]+"%"); err != nil {
			return nil, err
		}
	}
	if c.Changed("mute") {
		return nil, set("set-"+kind+"-mute", c.Values["device"], map[string]string{On: "1", Off: "0"}[c.Values["mute"]])
	}
	return nil, nil
}
