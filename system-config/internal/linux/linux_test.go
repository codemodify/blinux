package linux

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	. "github.com/codemodify/baselinelinux/system-config/settings"
	dbus "goframework.io/system-dbus"
	"goframework.io/system-dbus/dbustest"
)

var ctx = context.Background()

// host is a machine in a folder. Programs are recorded, and answer from answers.
func host(t *testing.T, files map[string]string, answers map[string]string) (*Host, *[]string) {
	h := &Host{Root: t.TempDir(), State: t.TempDir()}
	for name, content := range files {
		if err := h.write(name, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	calls := &[]string{}
	h.Run = func(_ context.Context, input, name string, args ...string) (string, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		*calls = append(*calls, strings.TrimSpace(line+" "+input))
		return answers[line], nil
	}
	h.Stream = func(ctx context.Context, _ io.Writer, name string, args ...string) error {
		_, err := h.Run(ctx, "", name, args...)
		return err
	}
	return h, calls
}

// apply makes a change the way the engine does.
func apply(t *testing.T, p Part, r Request) error {
	t.Helper()
	sections, err := p.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := Area{Sections: sections}.Section(r.Section)
	if !ok {
		t.Fatalf("no section %s", r.Section)
	}
	record, _ := s.Record(r.Key)
	c := Change{Request: r, Before: record.Values, Output: io.Discard}
	if c.Values == nil {
		c.Values = Values{}
	}
	if r.Action == "" {
		c.Values = Values{}
		for _, f := range s.Fields {
			if !f.ReadOnly {
				c.Values[f.ID] = record.Values[f.ID]
			}
		}
		for id, v := range r.Values {
			c.Values[id] = v
		}
	} else if _, ok := s.Action(r.Key, r.Action); !ok {
		t.Fatalf("no action %s", r.Action)
	}
	_, err = p.Apply(ctx, c)
	return err
}

func TestNetworkFile(t *testing.T) {
	const status = "networkctl status eth0 --json=short"
	answers := map[string]string{status: `{"NetworkFile":"/etc/systemd/network/20-installer.network"}`}
	h, calls := host(t, map[string]string{"sys/class/net/eth0/device/x": "", "sys/class/net/br0/x": "",
		"etc/systemd/network/20-installer.network": defaultMark + "\n"}, answers)
	p := network{h}
	h.Connect = func(context.Context) (*dbus.Conn, error) { return nil, errors.New("no bus") }
	manual := Request{Area: "network", Section: "links", Key: "eth0", Values: Values{"method": "manual", "address": "192.0.2.5/24 2001:db8::5/64", "gateway": "192.0.2.1", "dns": "192.0.2.53"}}
	if err := apply(t, p, manual); err != nil {
		t.Fatal(err)
	}
	sections, _ := p.Read(ctx)
	if len(sections) != 1 || len(sections[0].Records) != 1 {
		t.Fatal("a bridge is not a connection", sections)
	}
	for id, v := range manual.Values {
		if got := sections[0].Records[0].Values[id]; got != v {
			t.Errorf("%s reads back as %q, not %q", id, got, v)
		}
	}
	if !slices.Contains(*calls, "networkctl reconfigure eth0") {
		t.Error(*calls)
	}
	// An edit by hand is noticed, and replaced only on request.
	file := filepath.Join(h.Root, networkFile("eth0"))
	if err := os.WriteFile(file, []byte("[Match]\nName=eth0\n[Network]\nDHCP=yes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var known *Error
	if err := apply(t, p, manual); !errors.As(err, &known) || known.Code != ByHand {
		t.Fatal("an edit by hand was overwritten", err)
	}
	manual.Replace = true
	if err := apply(t, p, manual); err != nil {
		t.Fatal(err)
	}
	automatic := Request{Area: "network", Section: "links", Key: "eth0", Values: Values{"method": "automatic"}}
	if err := apply(t, p, automatic); err != nil || strings.Contains(h.read(networkFile("eth0")), "Address=") {
		t.Fatal(err, h.read(networkFile("eth0")))
	}
	// So is somebody's own file for the connection.
	answers[status] = `{"NetworkFile":"/etc/systemd/network/10-mine.network"}`
	if err := apply(t, p, Request{Area: "network", Section: "links", Key: "eth0", Values: Values{"dns": "192.0.2.7"}}); !errors.As(err, &known) || known.Code != ByHand {
		t.Fatal("somebody's own file was overridden", err)
	}
	for _, bad := range []Values{{"method": "manual", "address": ""}, {"method": "manual", "address": "192.0.2.5"}, {"method": "manual", "address": "192.0.2.5/24", "gateway": "router"}, {"method": "automatic", "dns": "x"}} {
		if _, err := writeNetwork("eth0", bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestUsers(t *testing.T) {
	h, calls := host(t, map[string]string{
		"etc/passwd": "root:x:0:0::/root:/bin/bash\nann:x:1000:1000:Ann A,,,:/home/ann:/bin/bash\nbob:x:1001:1001::/home/bob:/bin/bash\nnobody:x:65534:65534::/:/bin/false\n",
		"etc/group":  "wheel:x:998:ann\n", "etc/shadow": "ann:$y$abc:1::::::\nbob:!:1::::::\n"}, nil)
	p := users{h}
	sections, _ := p.Read(ctx)
	if r := sections[0].Records; len(r) != 2 || r[0].Values["full_name"] != "Ann A" || r[0].Values["admin"] != On || r[1].Values["login"] != Off {
		t.Fatal(r)
	}
	for _, r := range []Request{{Section: "users", Key: "ann", Values: Values{"admin": Off}}, {Section: "users", Key: "ann", Action: "remove"},
		{Section: "users", Action: "add", Values: Values{"name": "-x"}}, {Section: "users", Action: "add", Values: Values{"name": "Root"}},
		{Section: "users", Action: "add", Values: Values{"name": "eve", "full_name": "x:0:0"}}} {
		if err := apply(t, p, r); err == nil {
			t.Errorf("allowed %+v", r)
		}
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
	if err := apply(t, p, Request{Section: "users", Action: "add", Values: Values{"name": "eve", "admin": On, "password": "pw"}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"useradd --create-home --shell /bin/bash --comment  --groups wheel eve", "chpasswd eve:pw"}; !slices.Equal(*calls, want) {
		t.Errorf("%q", *calls)
	}
}

func TestFirewall(t *testing.T) {
	h, calls := host(t, nil, map[string]string{"systemctl show sshd.service --property=UnitFileState,ActiveState": "UnitFileState=disabled\nActiveState=inactive\n"})
	p := firewall{h}
	sections, _ := p.Read(ctx)
	if sections[0].Records[0].Values["enabled"] != On {
		t.Fatal("a new machine is not protected")
	}
	if err := apply(t, p, Request{Section: "allowed", Action: "add", Values: Values{"name": "web", "ports": "8000-8010", "protocol": "both"}}); err != nil {
		t.Fatal(err)
	}
	last := (*calls)[len(*calls)-1]
	if !strings.Contains(last, "udp dport 8000-8010 accept") || !strings.Contains(last, "policy drop") || strings.Contains(last, "dport 22") {
		t.Fatal(last)
	}
	if err := apply(t, p, Request{Section: "protection", Values: Values{"ssh": On}}); err != nil {
		t.Fatal(err)
	}
	if n := len(*calls); (*calls)[n-1] != "systemctl enable --now sshd.service" || !strings.Contains((*calls)[n-2], "tcp dport 22 accept") {
		t.Fatal(*calls)
	}
	for _, ports := range []string{"0", "70000", "9-5", "80 accept", "80;flush ruleset", ""} {
		if err := apply(t, p, Request{Section: "allowed", Action: "add", Values: Values{"name": "x", "ports": ports, "protocol": "tcp"}}); err == nil {
			t.Errorf("accepted port %q", ports)
		}
	}
	// Broken rules leave the machine protected, not open.
	if err := h.write(firewallFile, "{", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadFirewall(ctx, h); err == nil || !strings.Contains((*calls)[len(*calls)-1], "policy drop") {
		t.Fatal(err, *calls)
	}
}

func TestExtraPackages(t *testing.T) {
	h, _ := host(t, map[string]string{extraFile: "# drivers\nnvidia-open # card\n"}, map[string]string{"baseline-update status --json": `{"running":{"kernel":"7"}}`})
	p := updates{h}
	if err := apply(t, p, Request{Section: "extra", Action: "add", Values: Values{"name": "openvpn"}}); err != nil {
		t.Fatal(err)
	}
	if err := apply(t, p, Request{Section: "extra", Key: "nvidia-open", Action: "remove"}); err != nil || h.read(extraFile) != "# drivers\nopenvpn\n" {
		t.Fatalf("%v %q", err, h.read(extraFile))
	}
	for _, name := range []string{"openvpn", "--overwrite", "a b"} {
		if err := apply(t, p, Request{Section: "extra", Action: "add", Values: Values{"name": name}}); err == nil {
			t.Error("accepted", name)
		}
	}
}

func TestSandboxes(t *testing.T) {
	status := `{"name":"web","app":{"title":"The Web"},"permissions":{"network":"offline","audio":true,"folders":[{"source":"/home/me/Pictures","target":"/mnt/Pictures"}]}}`
	answers := map[string]string{"baseline-sandbox list": "web abc\n", "baseline-sandbox status web": status + "\nNo running managed processes.\n"}
	h, calls := host(t, nil, answers)
	p := apps{h}
	sections, err := p.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v := sections[0].Records[0].Values; v["sound"] != On || v["screen"] != Off || v["running"] != Off || v["folders"] != "/home/me/Pictures (read only)" {
		t.Fatal(v)
	}
	if r := sections[0].Records[0]; r.Title != "The Web" || r.Key != "web" {
		t.Fatal(r)
	}
	change := Request{Section: "sandboxes", Key: "web", Values: Values{"network": "internet", "sound": Off, "screen": On}}
	if err = apply(t, p, change); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"network web internet", "revoke web audio", "grant web wayland"} {
		if !slices.Contains(*calls, "baseline-sandbox --yes "+want) {
			t.Error(want, *calls)
		}
	}
	answers["baseline-sandbox status web"] = status + "\nbaseline-sandbox-web.service\n"
	if err = apply(t, p, change); err == nil {
		t.Error("changed the access of running apps")
	}
	for want, values := range map[string]Values{
		"add gimp":                          {"name": "gimp"},
		"add gimp --access none":            {"name": "gimp", "screen": Off},
		"add gimp --access screen,pictures": {"name": "gimp", "screen": On, "graphics": Off, "pictures": On},
	} {
		if err = apply(t, p, Request{Section: "sandboxes", Action: "add", Values: values}); err != nil || (*calls)[len(*calls)-1] != "baseline-sandbox --yes "+want {
			t.Error(want, err, (*calls)[len(*calls)-1])
		}
	}
	add, _ := sections[0].Action("", "add")
	if screen, _ := FindField(add.Fields, "screen"); screen.Start(nil) != On || screen.Start(Values{"screen": Off}) != Off {
		t.Error("the screen is not proposed")
	}
}

func TestSystemSandboxes(t *testing.T) {
	status := `{"name":"mail","system":true,"app":{"title":"Mail"},"permissions":{"network":"internet"}}`
	answers := map[string]string{"baseline-sandbox list": "mail system\n", "baseline-sandbox status mail": status + "\nNo running managed processes.\n",
		"baseline-sandbox apps": "gimp\tGIMP\tthe screen\nmusic\tMusic\tthe screen\tsystem\n"}
	h, _ := host(t, nil, answers)
	sections, err := apps{h}.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := sections[0].Records[0]
	if r.Values["system"] != On {
		t.Fatal(r.Values)
	}
	for _, a := range r.Actions {
		if a.ID == "install" || a.ID == "uninstall" || a.ID == "update" {
			t.Error("a system app offers", a.ID)
		}
	}
	music, ok := sections[0].Action("", addApp+"music")
	gimp, _ := sections[0].Action("", addApp+"gimp")
	if !ok || music.Title != "Give Music a sandbox" || strings.Contains(music.Confirm, "Arch") || !strings.Contains(gimp.Confirm, "from Arch") {
		t.Fatal(music, gimp)
	}
}

func TestLook(t *testing.T) {
	h, _ := host(t, map[string]string{systemGTK: "[Settings]\ngtk-application-prefer-dark-theme=1\n"}, nil)
	p := look{h: h, style: true, config: "/home/a/.config"}
	sections, err := p.Read(ctx)
	if err != nil || sections[0].Records[0].Values["style"] != "dark" {
		t.Fatal("not the system's dark:", sections, err)
	}
	if err = h.write(p.gtkFile("3.0"), "# mine\n[Settings]\ngtk-font-name=Sans 11\n", 0o644); err != nil {
		t.Fatal(err)
	}
	if err = apply(t, p, Request{Section: "style", Values: Values{"style": "light"}}); err != nil {
		t.Fatal(err)
	}
	three, four := h.read(p.gtkFile("3.0")), h.read(p.gtkFile("4.0"))
	if !strings.Contains(three, "gtk-font-name=Sans 11") || iniValue(three, "gtk-application-prefer-dark-theme") != "0" ||
		iniValue(three, "gtk-theme-name") != "Adwaita" || iniValue(four, "gtk-application-prefer-dark-theme") != "0" || strings.Contains(four, "theme-name") {
		t.Fatalf("written:\n%s\n%s", three, four)
	}
	if sections, _ = p.Read(ctx); sections[0].Records[0].Values["style"] != "light" {
		t.Fatal("the person's choice is not read first")
	}
	if err = h.write(p.gtkFile("3.0"), withValues(three, [][2]string{{"gtk-theme-name", "Mine"}}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err = apply(t, p, Request{Section: "style", Values: Values{"style": "dark"}}); err != nil {
		t.Fatal(err)
	}
	if three = h.read(p.gtkFile("3.0")); iniValue(three, "gtk-theme-name") != "Mine" || iniValue(three, "gtk-application-prefer-dark-theme") != "1" ||
		strings.Count(three, "gtk-theme-name") != 1 {
		t.Fatalf("replaced a chosen theme:\n%s", three)
	}
	if apply(t, p, Request{Section: "style", Values: Values{"style": "grey"}}) == nil {
		t.Fatal("a style that is not there was taken")
	}
}

// The effects of a desktop that has them are set with the rest of its settings, and keep
// what else was set.
func TestEffects(t *testing.T) {
	d, s := desk(t)
	p := look{h: s.h, d: d}
	sections, err := p.Read(ctx)
	if err != nil || len(sections) != 1 || sections[0].ID != "effects" {
		t.Fatal(sections, err)
	}
	if v := sections[0].Records[0].Values; v["fade"] != On || v["turn"] != "slide" || v["wobbly"] != Off {
		t.Fatal("not the desktop's usual effects:", v)
	}
	if err = apply(t, s, Request{Section: "lock", Values: Values{"lock_after": "5", "dark_after": "30"}}); err != nil {
		t.Fatal(err)
	}
	if err = apply(t, p, Request{Section: "effects", Values: Values{"fade": Off, "turn": "cube", "wobbly": On}}); err != nil {
		t.Fatal(err)
	}
	want := effects{Cube: true, Wobbly: true}
	if d.saved.Effects == nil || *d.saved.Effects != want || d.saved.Idle == nil || d.saved.Idle.Lock != 5 {
		t.Fatalf("shown %+v", d.saved)
	}
	if sections, _ = p.Read(ctx); sections[0].Records[0].Values["turn"] != "cube" {
		t.Fatal("not kept:", sections[0].Records[0].Values)
	}
	if err = apply(t, p, Request{Section: "effects", Values: Values{"fade": On, "turn": "cube-up", "wobbly": Off}}); err != nil {
		t.Fatal(err)
	}
	if want = (effects{Fade: true, Cube: true, Vertical: true}); *d.saved.Effects != want {
		t.Fatalf("shown %+v", d.saved.Effects)
	}
	if sections, _ = p.Read(ctx); sections[0].Records[0].Values["turn"] != "cube-up" {
		t.Fatal("not kept:", sections[0].Records[0].Values)
	}
	if apply(t, p, Request{Section: "effects", Values: Values{"fade": On, "turn": "spin", "wobbly": Off}}) == nil {
		t.Fatal("a way to turn that is not there was taken")
	}
	if sections, _ = (look{h: s.h}).Read(ctx); len(sections) != 0 {
		t.Fatal("effects without a desktop:", sections)
	}
}

func TestSound(t *testing.T) {
	h, calls := host(t, nil, map[string]string{"pw-dump": `[
	{"id":40,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"speakers","node.description":"Speakers"},
	  "params":{"Props":[{"mute":false,"channelVolumes":[0.064,0.166375]}]}}},
	{"id":41,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Stream/Output/Audio","node.name":"a player"}}},
	{"id":2,"type":"PipeWire:Interface:Metadata","props":{"metadata.name":"default"},
	  "metadata":[{"subject":0,"key":"default.audio.sink","type":"Spa:String:JSON","value":{"name":"speakers"}}]}]`})
	p := sound{h}
	sections, err := p.Read(ctx)
	if err != nil || len(sections) != 1 || sections[0].Records[0].Values["volume"] != "55" || len(sections[0].Fields[0].Options) != 1 {
		t.Fatal(sections, err)
	}
	if err = apply(t, p, Request{Section: "output", Values: Values{"volume": "30", "mute": On}}); err != nil ||
		!slices.Contains(*calls, "wpctl set-volume 40 30%") || !slices.Contains(*calls, "wpctl set-mute 40 1") {
		t.Fatal(err, *calls)
	}
}

func TestDisks(t *testing.T) {
	h, calls := host(t, nil, map[string]string{"lsblk --json --bytes --output PATH,TYPE,SIZE,FSUSED,FSAVAIL,FSTYPE,LABEL,MODEL,RM,HOTPLUG,MOUNTPOINTS": `{"blockdevices":[
		{"path":"/dev/sda","type":"disk","size":64000000000,"model":"Big","rm":false,"hotplug":false,"mountpoints":[null],"children":[{"path":"/dev/sda1","type":"part","size":1000,"fstype":"ext4","fsavail":500,"mountpoints":["/home","/"]}]},
		{"path":"/dev/sdb","type":"disk","size":8000000000,"model":"Stick","rm":true,"hotplug":true,"mountpoints":[null],"children":[{"path":"/dev/sdb1","type":"part","size":1000,"fstype":"vfat","label":"PHOTOS","mountpoints":[null]}]}]}`})
	p := disks{h}
	sections, err := p.Read(ctx)
	if err != nil || len(sections[0].Records) != 2 {
		t.Fatal(sections, err)
	}
	fixed, stick := sections[1].Records[0], sections[1].Records[1]
	if len(fixed.Actions) != 0 || fixed.Values["place"] != "/" || stick.Title != "PHOTOS (/dev/sdb1)" {
		t.Fatal(fixed, stick)
	}
	if err = apply(t, p, Request{Section: "volumes", Key: "/dev/sdb1", Action: "open"}); err != nil || !strings.HasPrefix((*calls)[len(*calls)-1], "udisksctl mount") {
		t.Fatal(err, *calls)
	}
}

func TestServices(t *testing.T) {
	h, calls := host(t, nil, map[string]string{
		"systemctl list-unit-files --type=service --output=json":  `[{"unit_file":"cups.service","state":"enabled"},{"unit_file":"systemd-networkd.service","state":"enabled"},{"unit_file":"x.service","state":"static"},{"unit_file":"foo@.service","state":"disabled"}]`,
		"systemctl list-units --type=service --output=json --all": `[{"unit":"cups.service","active":"active","description":"Printing"}]`})
	p := services{h}
	sections, err := p.Read(ctx)
	if err != nil || len(sections[0].Records) != 1 || sections[0].Records[0].Values["state"] != "running" {
		t.Fatal(sections, err)
	}
	if err = apply(t, p, Request{Section: "services", Key: "cups.service", Values: Values{"start": Off}}); err != nil || (*calls)[len(*calls)-1] != "systemctl disable -- cups.service" {
		t.Fatal(err, *calls)
	}
}

func TestPower(t *testing.T) {
	h, calls := host(t, map[string]string{"sys/class/power_supply/BAT0/type": "Battery\n", "sys/class/power_supply/BAT0/capacity": "80\n", "sys/class/power_supply/BAT0/status": "Charging\n",
		"sys/class/backlight/x/brightness": "500\n", "sys/class/backlight/x/max_brightness": "1000\n"}, nil)
	p := power{h: h}
	sections, _ := p.Read(ctx)
	if len(sections) != 2 || sections[0].Records[0].Values["battery"] != "80%, charging" || sections[1].Records[0].Values["brightness"] != "50" {
		t.Fatal(sections)
	}
	if err := apply(t, p, Request{Section: "screen", Values: Values{"brightness": "20"}}); err != nil || h.read("sys/class/backlight/x/brightness") != "200\n" && h.read("sys/class/backlight/x/brightness") != "200" {
		t.Fatal(err, h.read("sys/class/backlight/x/brightness"))
	}
	if err := apply(t, p, Request{Section: "power", Values: Values{"lid": "ignore"}}); err != nil || !slices.Contains(*calls, "systemctl reload systemd-logind.service") {
		t.Fatal(err, *calls)
	}
	if sections, _ = p.Read(ctx); sections[0].Records[0].Values["lid"] != "ignore" || sections[0].Records[0].Values["button"] != "poweroff" {
		t.Fatal(sections[0].Records)
	}
}

func TestHibernation(t *testing.T) {
	answers := map[string]string{"baseline-update disk status --json": `{"encrypted":true,"hibernation":false,"hibernation_bytes":17179869184}`}
	h, calls := host(t, nil, answers)
	p := power{h, true}
	sections, err := p.Read(ctx)
	if err != nil || len(sections) != 2 || sections[1].Records[0].Values["on"] != Off || !strings.Contains(sections[1].Fields[0].Help, "16 GB") {
		t.Fatal(sections, err)
	}
	if _, offered := FindOption(sections[0].Fields[0].Options, "hibernate"); sections[0].Fields[0].ID != "lid" || offered {
		t.Fatal("the lid hibernates without room for it")
	}
	if err = apply(t, p, Request{Section: "hibernation", Values: Values{"on": On}}); err != nil || (*calls)[len(*calls)-1] != "baseline-update disk hibernation on" {
		t.Fatal(err, *calls)
	}
	answers["baseline-update disk status --json"] = `{"hibernation":true}`
	if err = apply(t, p, Request{Section: "power", Values: Values{"lid": "hibernate"}}); err != nil {
		t.Fatal(err)
	}
	if err = apply(t, p, Request{Section: "hibernation", Values: Values{"on": Off}}); err == nil {
		t.Fatal("took the room away that the lid uses")
	}
}

func TestEncryption(t *testing.T) {
	answers := map[string]string{"baseline-update disk status --json": `{"encrypted":false}`}
	h, calls := host(t, nil, answers)
	p := encryption{h}
	if sections, err := p.Read(ctx); err != nil || len(sections[0].Actions) != 0 {
		t.Fatal(sections, err)
	}
	answers["baseline-update disk status --json"] = `{"encrypted":true}`
	change := Request{Section: "disk", Action: "password", Values: Values{"old": "a", "new": "b", "again": "c"}}
	if err := apply(t, p, change); err == nil {
		t.Fatal("accepted passwords that differ")
	}
	change.Values["again"] = "b"
	if err := apply(t, p, change); err != nil || !strings.HasPrefix((*calls)[len(*calls)-1], "baseline-update disk password") {
		t.Fatal(err, *calls)
	}
}

// bus gives h a message bus with a service of the test's own on it.
func bus(t *testing.T, h *Host, name string) *dbus.Conn {
	b := dbustest.New(t)
	connect := func(ctx context.Context) (*dbus.Conn, error) { return dbus.Connect(ctx, b.Address()) }
	h.Connect = connect
	conn, err := connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err = conn.RequestName(ctx, name, 0); err != nil {
		t.Fatal(err)
	}
	return conn
}

func export(t *testing.T, c *dbus.Conn, path dbus.ObjectPath, i dbus.Interface) {
	t.Helper()
	if err := c.Export(path, i); err != nil {
		t.Fatal(err)
	}
}

func TestWifi(t *testing.T) {
	h, _ := host(t, map[string]string{"sys/class/net/wlan0/device/x": ""}, nil)
	service := bus(t, h, iwd)
	const device, home = dbus.ObjectPath("/w/0"), dbus.ObjectPath("/w/0/home")
	var connected atomic.Bool
	var agent atomic.Value
	export(t, service, "/", dbus.Interface{Name: "org.freedesktop.DBus.ObjectManager", Methods: map[string]any{"GetManagedObjects": func() objects {
		v := dbus.MakeVariant
		return objects{device: {iwd + ".Device": {"Powered": v(true)}, iwd + ".Station": {"State": v("disconnected")}},
			home: {iwd + ".Network": {"Name": v("Home"), "Type": v("psk"), "Connected": v(connected.Load())}},
			"/k": {iwd + ".KnownNetwork": {"Name": v("Café"), "Type": v("open")}}}
	}}})
	export(t, service, device, dbus.Interface{Name: iwd + ".Station", Methods: map[string]any{"GetOrderedNetworks": func() []seen { return []seen{{home, -5000}} }}})
	export(t, service, "/net/connman/iwd", dbus.Interface{Name: iwd + ".AgentManager", Methods: map[string]any{
		"RegisterAgent":   func(m *dbus.Message, _ dbus.ObjectPath) { agent.Store(m.Sender) },
		"UnregisterAgent": func(dbus.ObjectPath) { agent.Store("") }}})
	export(t, service, home, dbus.Interface{Name: iwd + ".Network", Methods: map[string]any{"Connect": func(ctx context.Context) error {
		var password string
		if err := service.Object(agent.Load().(string), agentPath).Call(ctx, iwd+".Agent.RequestPassphrase", home).Store(&password); err != nil {
			return &dbus.Error{Name: iwd + ".Aborted"}
		}
		if password != "right one" {
			return &dbus.Error{Name: iwd + ".Failed", Body: []any{"Operation failed"}}
		}
		connected.Store(true)
		return nil
	}}})
	p := network{h}
	sections, err := p.Read(ctx)
	if err != nil || len(sections) != 3 {
		t.Fatal(sections, err)
	}
	if r := sections[1].Records; len(r) != 2 || r[0].Values["signal"] != "strong" || r[1].Title != "Café" || r[1].Values["state"] != "saved, not in reach" {
		t.Fatal(r)
	}
	join := Request{Section: "wifi", Key: "Home", Action: "join", Values: Values{"password": "wrong one"}}
	var known *Error
	if err = apply(t, p, join); !errors.As(err, &known) || known.Field != "password" || connected.Load() {
		t.Fatal("a wrong password", err)
	}
	join.Values["password"] = "right one"
	if err = apply(t, p, join); err != nil || !connected.Load() {
		t.Fatal(err)
	}
}

func TestBluetoothPairing(t *testing.T) {
	h, _ := host(t, map[string]string{"sys/class/bluetooth/x": ""}, nil)
	service := bus(t, h, bluez)
	const adapter, keyboard = dbus.ObjectPath("/b"), dbus.ObjectPath("/b/k")
	var agent atomic.Value
	var paired atomic.Bool
	export(t, service, "/", dbus.Interface{Name: "org.freedesktop.DBus.ObjectManager", Methods: map[string]any{"GetManagedObjects": func() objects {
		v := dbus.MakeVariant
		return objects{adapter: {bluez + ".Adapter1": {"Powered": v(true)}},
			keyboard: {bluez + ".Device1": {"Address": v("02:00:00:00:00:01"), "Alias": v("Keys"), "Paired": v(paired.Load())}}}
	}}})
	export(t, service, "/org/bluez", dbus.Interface{Name: bluez + ".AgentManager1", Methods: map[string]any{
		"RegisterAgent":   func(m *dbus.Message, _ dbus.ObjectPath, _ string) { agent.Store(m.Sender) },
		"UnregisterAgent": func(dbus.ObjectPath) {}}})
	export(t, service, keyboard, dbus.Interface{Name: bluez + ".Device1", Methods: map[string]any{
		"Pair": func(ctx context.Context) error {
			paired.Store(true)
			return service.Object(agent.Load().(string), agentPath).Call(ctx, bluez+".Agent1.DisplayPasskey", keyboard, uint32(42), uint16(0)).Err
		}, "Connect": func() {}}, Properties: map[string]dbus.Property{"Trusted": {Value: false, Writable: true}}})
	var out strings.Builder
	p := bluetooth{h}
	if _, err := p.Apply(ctx, Change{Request: Request{Section: "devices", Key: "02:00:00:00:00:01", Action: "pair"}, Output: &out}); err != nil || !paired.Load() || !strings.Contains(out.String(), "000042") {
		t.Fatal(err, out.String())
	}
}
