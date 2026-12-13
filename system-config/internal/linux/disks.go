package linux

import (
	"context"
	"encoding/json"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// disks lists storage, and opens and ejects removable volumes as the user.
type disks struct{ h *Host }

func (disks) About() Area {
	return Area{ID: "disks", Title: "Disks", Help: "Space, and USB drives"}
}

type blockDevice struct {
	Path        string        `json:"path"`
	Type        string        `json:"type"`
	Size        int64         `json:"size"`
	Used        *int64        `json:"fsused"`
	Free        *int64        `json:"fsavail"`
	Format      *string       `json:"fstype"`
	Label       *string       `json:"label"`
	Model       *string       `json:"model"`
	Removable   bool          `json:"rm"`
	Hotplug     bool          `json:"hotplug"`
	Mountpoints []*string     `json:"mountpoints"`
	Children    []blockDevice `json:"children"`
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func (p disks) Read(ctx context.Context) ([]Section, error) {
	out, err := p.h.Run(ctx, "", "lsblk", "--json", "--bytes", "--output",
		"PATH,TYPE,SIZE,FSUSED,FSAVAIL,FSTYPE,LABEL,MODEL,RM,HOTPLUG,MOUNTPOINTS")
	if err != nil {
		return nil, err
	}
	var list struct {
		Devices []blockDevice `json:"blockdevices"`
	}
	if err = json.Unmarshal([]byte(out), &list); err != nil {
		return nil, err
	}
	drives := Section{ID: "drives", Title: "Drives", List: true, Fields: []Field{
		{ID: "model", Title: "Model", Kind: Text, ReadOnly: true}, {ID: "size", Title: "Size", Kind: Text, ReadOnly: true}}}
	volumes := Section{ID: "volumes", Title: "Volumes", List: true, Fields: []Field{
		{ID: "size", Title: "Size", Kind: Text, ReadOnly: true}, {ID: "free", Title: "Free", Kind: Text, ReadOnly: true},
		{ID: "format", Title: "Format", Kind: Text, ReadOnly: true}, {ID: "place", Title: "Open at", Kind: Text, ReadOnly: true}}}
	var visit func(d blockDevice, drive string, removable bool)
	visit = func(d blockDevice, drive string, removable bool) {
		if format := text(d.Format); format != "" && format != "crypto_LUKS" && format != "swap" {
			r := Record{Key: d.Path, Title: d.Path, Values: Values{"size": size(d.Size), "format": format}}
			if label := text(d.Label); label != "" {
				r.Title = label + " (" + d.Path + ")"
			}
			for _, m := range d.Mountpoints {
				// One of several places is enough; the shortest says most.
				if place := text(m); place != "" && (r.Values["place"] == "" || len(place) < len(r.Values["place"])) {
					r.Values["place"] = place
				}
			}
			if d.Free != nil {
				r.Values["free"] = size(*d.Free)
			}
			if removable {
				if r.Values["place"] == "" {
					r.Actions = []Action{{ID: "open", Title: "Open"}}
				} else {
					r.Actions = []Action{{ID: "close", Title: "Make safe to remove"}}
				}
			}
			volumes.Records = append(volumes.Records, r)
		}
		for _, child := range d.Children {
			visit(child, drive, removable)
		}
	}
	for _, d := range list.Devices {
		if d.Type != "disk" && d.Type != "rom" || d.Size == 0 {
			continue
		}
		if d.Type == "disk" {
			drives.Records = append(drives.Records, Record{Key: d.Path, Title: d.Path, Values: Values{"model": text(d.Model), "size": size(d.Size)}})
		}
		visit(d, d.Path, d.Removable || d.Hotplug)
	}
	return []Section{drives, volumes}, nil
}

func (p disks) Apply(ctx context.Context, c Change) (*Request, error) {
	opposite, command := "close", "mount"
	if c.Action == "close" {
		opposite, command = "open", "unmount"
	}
	_, err := p.h.Run(ctx, "", "udisksctl", command, "--no-user-interaction", "--block-device", c.Key)
	return &Request{Area: "disks", Section: "volumes", Key: c.Key, Action: opposite}, err
}
