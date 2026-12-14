package linux

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// hardware tells what the machine is made of. It changes nothing, and leaves out
// serial numbers, as anyone on the machine may read it.
type hardware struct{ h *Host }

func (hardware) About() Area {
	return Area{ID: "hardware", Title: "Hardware", Help: "What this machine is made of, and what is plugged in"}
}

// fact is a text field that is only shown.
func fact(id, title string) Field { return Field{ID: id, Title: title, Kind: Text, ReadOnly: true} }

func (h *Host) line(name string) string { return strings.TrimSpace(h.read(name)) }

func (p hardware) Read(ctx context.Context) ([]Section, error) {
	out := []Section{p.computer()}
	devices, err := p.pci(ctx)
	if err != nil {
		return nil, err
	}
	for _, kind := range []struct{ id, title, classes string }{
		{"graphics", "Graphics", "03"}, {"network", "Network cards", "02"}, {"sound", "Sound cards", "0401 0402 0403"}} {
		list := Section{ID: kind.id, Title: kind.title, List: true, Fields: []Field{fact("driver", "Driver")}}
		for _, d := range devices {
			if slices.ContainsFunc(strings.Fields(kind.classes), func(c string) bool { return strings.HasPrefix(d.class, c) }) {
				list.Records = append(list.Records, Record{Key: d.slot, Title: d.name, Values: Values{"driver": d.driver}})
			}
		}
		if len(list.Records) > 0 {
			out = append(out, list)
		}
	}
	if usb := p.usb(); len(usb.Records) > 0 {
		out = append(out, usb)
	}
	all := Section{ID: "pci", Title: "Everything built in", List: true, Fields: []Field{fact("kind", "Kind"), fact("driver", "Driver")}}
	for _, d := range devices {
		all.Records = append(all.Records, Record{Key: d.slot, Title: d.name, Values: Values{"kind": d.kind, "driver": d.driver}})
	}
	return append(out, all), nil
}

func (hardware) Apply(_ context.Context, c Change) (*Request, error) { return nil, wrongRequest(c) }

func (p hardware) computer() Section {
	s := Section{ID: "computer", Title: "Computer"}
	v := Values{}
	add := func(id, title, value string) {
		if value != "" {
			s.Fields, v[id] = append(s.Fields, fact(id, title)), value
		}
	}
	const dmi = "sys/class/dmi/id/"
	add("maker", "Made by", p.h.line(dmi+"sys_vendor"))
	// Some makers keep the name people know in the version.
	model, version := p.h.line(dmi+"product_name"), p.h.line(dmi+"product_version")
	if version != "" && !strings.Contains(model, version) && len(version) > 3 {
		model += " (" + version + ")"
	}
	add("model", "Model", model)
	firmware := p.h.line(dmi + "bios_version")
	if date := p.h.line(dmi + "bios_date"); firmware != "" && date != "" {
		firmware += ", " + date
	}
	add("firmware", "Firmware", firmware)
	processor, cores := "", map[string]bool{}
	physical := ""
	for _, line := range strings.Split(p.h.read("proc/cpuinfo"), "\n") {
		key, value, _ := strings.Cut(line, ":")
		switch value = strings.TrimSpace(value); strings.TrimSpace(key) {
		case "model name":
			processor = cmp.Or(processor, value)
		case "physical id":
			physical = value
		case "core id":
			cores[physical+"/"+value] = true
		}
	}
	add("processor", "Processor", processor)
	threads := strconv.Itoa(runtime.NumCPU()) + " at once"
	if len(cores) > 0 {
		threads = strconv.Itoa(len(cores)) + ", running " + threads
	}
	add("cores", "Cores", threads)
	add("memory", "Memory", p.h.memory())
	s.Records = single(v)
	return s
}

func (h *Host) memory() string {
	for _, line := range strings.Split(h.read("proc/meminfo"), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "MemTotal:" {
			kib, _ := strconv.ParseInt(f[1], 10, 64)
			return size(kib << 10)
		}
	}
	return ""
}

type pciDevice struct{ slot, class, kind, name, driver string }

func (p hardware) pci(ctx context.Context) ([]pciDevice, error) {
	// Records with an empty line between them, "Key:\tvalue". Names come with their number.
	text, err := p.h.Run(ctx, "", "lspci", "-D", "-vmm", "-k", "-nn")
	if err != nil {
		return nil, err
	}
	var out []pciDevice
	for _, record := range strings.Split(text, "\n\n") {
		v := map[string]string{}
		for _, line := range strings.Split(record, "\n") {
			if key, value, ok := strings.Cut(line, ":"); ok {
				v[key] = strings.TrimSpace(value)
			}
		}
		if v["Slot"] == "" {
			continue
		}
		kind, class := numbered(v["Class"])
		vendor, _ := numbered(v["Vendor"])
		name, _ := numbered(v["Device"])
		out = append(out, pciDevice{slot: v["Slot"], class: class, kind: kind, name: strings.TrimSpace(shortMaker(vendor) + " " + name), driver: cmp.Or(v["Driver"], "none")})
	}
	return out, nil
}

// numbered splits "Audio device [0403]".
func numbered(s string) (string, string) {
	i := strings.LastIndex(s, " [")
	if i < 0 || !strings.HasSuffix(s, "]") {
		return s, ""
	}
	return s[:i], s[i+2 : len(s)-1]
}

func shortMaker(s string) string {
	for _, end := range []string{" Corporation", ", Inc.", " Co., Ltd.", " Inc."} {
		s = strings.TrimSuffix(s, end)
	}
	return s
}

func (p hardware) usb() Section {
	s := Section{ID: "usb", Title: "USB", List: true, Fields: []Field{fact("driver", "Driver")}}
	all, _ := os.ReadDir(p.h.path("sys/bus/usb/devices"))
	for _, e := range all {
		at := "sys/bus/usb/devices/" + e.Name() + "/"
		vendor, class := p.h.line(at+"idVendor"), p.h.line(at+"bDeviceClass")
		if vendor == "" || class == "09" { // a part of a device, or a hub
			continue
		}
		maker, name := shortMaker(p.h.line(at+"manufacturer")), p.h.line(at+"product")
		if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(maker)) {
			name = strings.TrimSpace(maker + " " + name)
		}
		name = cmp.Or(name, vendor+":"+p.h.line(at+"idProduct"))
		var drivers []string
		parts, _ := filepath.Glob(p.h.path(at + e.Name() + ":*/driver"))
		for _, part := range parts {
			if to, err := os.Readlink(part); err == nil && !slices.Contains(drivers, filepath.Base(to)) {
				drivers = append(drivers, filepath.Base(to))
			}
		}
		s.Records = append(s.Records, Record{Key: e.Name(), Title: name, Values: Values{"driver": cmp.Or(strings.Join(drivers, ", "), "none")}})
	}
	return s
}
