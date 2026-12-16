package linux

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// sound belongs to the user who is logged in, so it runs as that user.
type sound struct{ h *Host }

func (sound) About() Area {
	return Area{ID: "sound", Title: "Sound", Help: "Speakers, microphone and volume"}
}

// soundDevice is a speaker or a microphone as PipeWire describes it.
type soundDevice struct {
	ID          int
	Name        string
	Description string
	Output      bool
	Mute        bool
	Volume      string // percent, as people and wpctl count it
}

// pwObject is the part of pw-dump's description of an object that is read here.
type pwObject struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
	Info struct {
		Props  map[string]any `json:"props"`
		Params struct {
			Props []struct {
				Mute           bool      `json:"mute"`
				ChannelVolumes []float64 `json:"channelVolumes"`
			} `json:"Props"`
		} `json:"params"`
	} `json:"info"`
	Props    map[string]any `json:"props"`
	Metadata []struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	} `json:"metadata"`
}

// devices reads PipeWire's speakers and microphones, and the names of the default ones.
func (p sound) devices(ctx context.Context) (all []soundDevice, sink, source string, err error) {
	out, err := p.h.Run(ctx, "", "pw-dump")
	if err != nil {
		return nil, "", "", Errorf("", "sound is not available in this session: %s", strings.TrimPrefix(err.Error(), "pw-dump: "))
	}
	var objects []pwObject
	if err := json.Unmarshal([]byte(out), &objects); err != nil {
		return nil, "", "", err
	}
	text := func(m map[string]any, key string) string { s, _ := m[key].(string); return s }
	for _, o := range objects {
		switch o.Type {
		case "PipeWire:Interface:Node":
			class := text(o.Info.Props, "media.class")
			if class != "Audio/Sink" && class != "Audio/Source" {
				continue
			}
			d := soundDevice{ID: o.ID, Name: text(o.Info.Props, "node.name"), Description: text(o.Info.Props, "node.description"), Output: class == "Audio/Sink"}
			if d.Description == "" {
				d.Description = d.Name
			}
			loudest := 0.0
			for _, props := range o.Info.Params.Props {
				d.Mute = d.Mute || props.Mute
				for _, v := range props.ChannelVolumes {
					loudest = max(loudest, v)
				}
			}
			// PipeWire keeps the cube of what people hear as the volume.
			d.Volume = strconv.Itoa(int(math.Round(math.Cbrt(loudest) * 100)))
			all = append(all, d)
		case "PipeWire:Interface:Metadata":
			if text(o.Props, "metadata.name") != "default" {
				continue
			}
			for _, m := range o.Metadata {
				v, _ := m.Value.(map[string]any)
				switch m.Key {
				case "default.audio.sink":
					sink = text(v, "name")
				case "default.audio.source":
					source = text(v, "name")
				}
			}
		}
	}
	return all, sink, source, nil
}

func (p sound) Read(ctx context.Context) ([]Section, error) {
	all, sink, source, err := p.devices(ctx)
	if err != nil {
		return nil, err
	}
	var out []Section
	for _, kind := range []struct {
		id, title, device, current string
		output                     bool
	}{{"output", "Output", "Speakers", sink, true}, {"input", "Input", "Microphone", source, false}} {
		var options []Option
		var chosen *soundDevice
		for i, d := range all {
			if d.Output != kind.output {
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
		}, Records: single(Values{"device": chosen.Name, "volume": chosen.Volume, "mute": SwitchValue(chosen.Mute)})})
	}
	return out, nil
}

func (p sound) Apply(ctx context.Context, c Change) (*Request, error) {
	all, _, _, err := p.devices(ctx)
	if err != nil {
		return nil, err
	}
	id := ""
	for _, d := range all {
		if d.Name == c.Values["device"] && d.Output == (c.Section == "output") {
			id = strconv.Itoa(d.ID)
		}
	}
	if id == "" {
		return nil, Errorf("device", "there is no such device now")
	}
	set := func(args ...string) error { _, err := p.h.Run(ctx, "", "wpctl", args...); return err }
	if c.Changed("device") {
		if err := set("set-default", id); err != nil {
			return nil, err
		}
	}
	if c.Changed("volume") {
		if err := set("set-volume", id, c.Values["volume"]+"%"); err != nil {
			return nil, err
		}
	}
	if c.Changed("mute") {
		return nil, set("set-mute", id, map[string]string{On: "1", Off: "0"}[c.Values["mute"]])
	}
	return nil, nil
}
