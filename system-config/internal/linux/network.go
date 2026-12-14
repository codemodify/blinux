package linux

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// network is the machine's connections: addresses through systemd-networkd, and
// Wi-Fi through iwd (wifi.go).
type network struct{ h *Host }

func (network) About() Area {
	return Area{ID: "network", Title: "Network", Help: "Wi-Fi, cable and addresses"}
}

const generated = "# Written by system-config. Use it to change this; edits here are noticed.\n"

// defaultMark in a network file says that it only holds defaults.
const defaultMark = "# system-config: default"

func networkFile(link string) string {
	return "etc/systemd/network/00-system-config-" + link + ".network"
}

func (p network) Read(ctx context.Context) ([]Section, error) {
	links := Section{ID: "links", Title: "Connections", List: true, KeepWithin: 60, Fields: []Field{
		{ID: "state", Title: "State", Kind: Text, ReadOnly: true},
		{ID: "current", Title: "Addresses now", Kind: Text, ReadOnly: true},
		{ID: "method", Title: "Addresses", Kind: Choice, Required: true, Options: []Option{
			{Value: "automatic", Title: "Automatic"}, {Value: "manual", Title: "Set by hand"}, {Value: "off", Title: "Connection off"}}},
		{ID: "address", Title: "Address", Help: "For addresses set by hand, with the prefix length, such as 192.168.1.10/24. Separate several with spaces", Kind: Text},
		{ID: "gateway", Title: "Gateway", Help: "For addresses set by hand: the router's address", Kind: Text},
		{ID: "dns", Title: "Name servers", Help: "Empty uses those the network offers. Separate several with spaces", Kind: Text},
	}}
	names, err := p.links()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		v := parseNetwork(p.h.read(networkFile(name)))
		v["state"], v["current"] = p.state(name)
		links.Records = append(links.Records, Record{Key: name, Title: name, Values: v})
	}
	wireless, err := p.wifi(ctx)
	return append(append(p.airplane(), wireless...), links), err
}

// links are the machine's real network devices, not bridges or tunnels.
func (p network) links() ([]string, error) {
	all, err := os.ReadDir(p.h.path("sys/class/net"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range all {
		if p.h.exists("sys/class/net/" + e.Name() + "/device") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

func (p network) state(name string) (state, addresses string) {
	state = "not connected"
	if strings.TrimSpace(p.h.read("sys/class/net/"+name+"/operstate")) == "up" {
		state = "connected"
	}
	i, err := net.InterfaceByName(name)
	if err != nil {
		return state, ""
	}
	all, _ := i.Addrs()
	var out []string
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.String())
		}
	}
	return state, strings.Join(out, " ")
}

func parseNetwork(text string) Values {
	v := Values{"method": "automatic", "address": "", "gateway": "", "dns": ""}
	add := func(id, value string) { v[id] = strings.TrimSpace(v[id] + " " + value) }
	for _, line := range strings.Split(text, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch {
		case key == "ActivationPolicy" && value == "down":
			v["method"] = "off"
		case key == "DHCP" && value == "no" && v["method"] != "off":
			v["method"] = "manual"
		case key == "Address":
			add("address", value)
		case key == "Gateway":
			add("gateway", value)
		case key == "DNS":
			add("dns", value)
		}
	}
	return v
}

func writeNetwork(link string, v Values) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s[Match]\nName=%s\n", generated, link)
	if v["method"] == "off" {
		b.WriteString("\n[Link]\nActivationPolicy=down\nRequiredForOnline=no\n")
	}
	b.WriteString("\n[Network]\n")
	if v["method"] == "automatic" {
		b.WriteString("DHCP=yes\nIgnoreCarrierLoss=3s\n")
	} else {
		b.WriteString("DHCP=no\n")
	}
	addresses, gateways, servers := strings.Fields(v["address"]), strings.Fields(v["gateway"]), strings.Fields(v["dns"])
	if v["method"] == "manual" && len(addresses) == 0 {
		return "", Errorf("address", "addresses set by hand need at least one address")
	}
	if v["method"] != "manual" && len(addresses)+len(gateways) > 0 {
		return "", Errorf("address", "an address or gateway needs \"Set by hand\"")
	}
	for _, a := range addresses {
		if _, err := netip.ParsePrefix(a); err != nil {
			return "", Errorf("address", "%q is not an address with a prefix length, such as 192.168.1.10/24", a)
		}
		fmt.Fprintf(&b, "Address=%s\n", a)
	}
	for _, g := range gateways {
		if _, err := netip.ParseAddr(g); err != nil {
			return "", Errorf("gateway", "%q is not an address", g)
		}
		fmt.Fprintf(&b, "Gateway=%s\n", g)
	}
	for _, d := range servers {
		if _, err := netip.ParseAddr(d); err != nil {
			return "", Errorf("dns", "%q is not an address", d)
		}
		fmt.Fprintf(&b, "DNS=%s\n", d)
	}
	if v["method"] == "automatic" && len(servers) > 0 {
		b.WriteString("\n[DHCPv4]\nUseDNS=no\n\n[DHCPv6]\nUseDNS=no\n\n[IPv6AcceptRA]\nUseDNS=no\n")
	}
	return b.String(), nil
}

func (p network) Apply(ctx context.Context, c Change) (*Request, error) {
	switch c.Section {
	case "links":
	case "airplane":
		return nil, p.applyAirplane(ctx, c)
	default:
		return p.applyWifi(ctx, c)
	}
	if c.Action != "" {
		return nil, wrongRequest(c)
	}
	// Choosing "Automatic" or "off" drops the addresses, unless they were given too.
	if c.Values["method"] != "manual" {
		for _, id := range []string{"address", "gateway"} {
			if !c.Changed(id) {
				c.Values[id] = ""
			}
		}
	}
	text, err := writeNetwork(c.Key, c.Values)
	if err != nil {
		return nil, err
	}
	if !c.Replace {
		if err = p.foreignFile(ctx, c.Key); err != nil {
			return nil, err
		}
	}
	if err = p.h.writeOwned(networkFile(c.Key), text, c.Replace); err != nil {
		return nil, err
	}
	steps := [][]string{{"reload"}, {"reconfigure", c.Key}}
	if c.Values["method"] == "off" {
		steps = append(steps, []string{"down", c.Key})
	} else if c.Before["method"] == "off" {
		steps = append(steps, []string{"up", c.Key})
	}
	for _, args := range steps {
		if _, err = p.h.Run(ctx, "", "networkctl", args...); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// foreignFile complains when somebody's own file configures the link. Files with
// defaults, and those of packages, are there to be overridden.
func (p network) foreignFile(ctx context.Context, link string) error {
	out, err := p.h.Run(ctx, "", "networkctl", "status", link, "--json=short")
	if err != nil {
		return err
	}
	var status struct{ NetworkFile string }
	if err = json.Unmarshal([]byte(out), &status); err != nil {
		return err
	}
	file := status.NetworkFile
	if file == "" || filepath.Base(file) == filepath.Base(networkFile(link)) || !strings.HasPrefix(file, "/etc/") ||
		strings.Contains(p.h.read(file), defaultMark) {
		return nil
	}
	return byHand(file)
}
