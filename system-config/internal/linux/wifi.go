package linux

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	. "github.com/codemodify/baselinelinux/system-config/settings"
	dbus "goframework.io/system-dbus"
)

const iwd = "net.connman.iwd"

// station is the Wi-Fi device to use, the first that can join networks, or "".
// withStation is empty while it is switched off.
func station(all objects) (device, withStation dbus.ObjectPath) {
	for path, interfaces := range all {
		if _, ok := interfaces[iwd+".Device"]; !ok {
			continue
		}
		_, joins := interfaces[iwd+".Station"]
		if device == "" || joins && withStation == "" || joins == (withStation != "") && path < device {
			device, withStation = path, ""
			if joins {
				withStation = path
			}
		}
	}
	return device, withStation
}

type seen struct {
	Path   dbus.ObjectPath
	Signal int16 // hundredths of a dBm
}

func (p network) wifi(ctx context.Context) ([]Section, error) {
	all, err := p.h.objects(ctx, iwd)
	if err != nil {
		// No Wi-Fi service, so no Wi-Fi settings.
		return nil, nil
	}
	device, station := station(all)
	if device == "" {
		return nil, nil
	}
	powered := value[bool](all[device][iwd+".Device"], "Powered")
	radio := Section{ID: "radio", Title: "Wi-Fi", Fields: []Field{{ID: "on", Title: "Wi-Fi", Kind: Switch}},
		Records: single(Values{"on": SwitchValue(powered)})}
	list := Section{ID: "wifi", Title: "Wi-Fi networks", List: true, Fields: []Field{
		{ID: "state", Title: "State", Kind: Text, ReadOnly: true},
		{ID: "signal", Title: "Signal", Kind: Text, ReadOnly: true},
		{ID: "security", Title: "Security", Kind: Text, ReadOnly: true}}}
	if station == "" {
		return []Section{radio}, nil
	}
	list.Actions = []Action{{ID: "search", Title: "Search again"},
		{ID: "hidden", Title: "Join a hidden network", Fields: []Field{
			{ID: "name", Title: "Network name", Kind: Text, Required: true}, {ID: "password", Title: "Password", Kind: Secret}}}}
	var order []seen
	if err = p.h.call(ctx, iwd, station, iwd+".Station.GetOrderedNetworks", nil, &order); err != nil {
		return nil, err
	}
	shown := map[string]bool{}
	add := func(name, kind, state, signal string, known bool) {
		if shown[name] {
			return
		}
		shown[name] = true
		r := Record{Key: name, Title: name, Values: Values{"state": state, "signal": signal, "security": security(kind)}}
		switch {
		case state == "connected":
			r.Actions = append(r.Actions, Action{ID: "leave", Title: "Disconnect"})
		case signal != "" && kind != "8021x":
			join := Action{ID: "join", Title: "Connect"}
			if !known && kind != "open" {
				join.Fields = []Field{{ID: "password", Title: "Password", Kind: Secret, Required: true}}
			}
			r.Actions = append(r.Actions, join)
		}
		if known {
			r.Actions = append(r.Actions, Action{ID: "forget", Title: "Forget", Confirm: "Forget " + name + " and its password?"})
		}
		list.Records = append(list.Records, r)
	}
	for _, s := range order {
		n := all[s.Path][iwd+".Network"]
		known := value[dbus.ObjectPath](n, "KnownNetwork") != ""
		state := ""
		if known {
			state = "saved"
		}
		if value[bool](n, "Connected") {
			state = "connected"
		}
		add(value[string](n, "Name"), value[string](n, "Type"), state, strength(s.Signal), known)
	}
	var away []map[string]dbus.Variant
	for _, interfaces := range all {
		if k, ok := interfaces[iwd+".KnownNetwork"]; ok {
			away = append(away, k)
		}
	}
	sort.Slice(away, func(i, j int) bool { return value[string](away[i], "Name") < value[string](away[j], "Name") })
	for _, k := range away {
		add(value[string](k, "Name"), value[string](k, "Type"), "saved, not in reach", "", true)
	}
	return []Section{radio, list}, nil
}

func security(kind string) string {
	switch kind {
	case "open":
		return "none"
	case "8021x":
		return "company login (not supported yet)"
	case "wep":
		return "WEP (obsolete)"
	}
	return "password"
}

func strength(signal int16) string {
	switch {
	case signal >= -6000:
		return "strong"
	case signal >= -7500:
		return "medium"
	}
	return "weak"
}

func (p network) applyWifi(ctx context.Context, c Change) (*Request, error) {
	all, err := p.h.objects(ctx, iwd)
	if err != nil {
		return nil, err
	}
	device, station := station(all)
	if c.Section == "radio" && c.Action == "" && device != "" {
		return nil, p.h.setProperty(ctx, iwd, device, iwd+".Device.Powered", c.Values["on"] == On)
	}
	if c.Section != "wifi" || station == "" {
		return nil, wrongRequest(c)
	}
	var target, known dbus.ObjectPath
	for path, interfaces := range all {
		if n, ok := interfaces[iwd+".Network"]; ok && value[string](n, "Name") == c.Key {
			target = path
		}
		if k, ok := interfaces[iwd+".KnownNetwork"]; ok && value[string](k, "Name") == c.Key {
			known = path
		}
	}
	switch c.Action {
	case "search":
		err = p.h.call(ctx, iwd, station, iwd+".Station.Scan", nil)
		if err != nil {
			return nil, err
		}
		for range 20 { // a search takes some seconds
			time.Sleep(500 * time.Millisecond)
			var scanning bool
			if err = p.h.property(ctx, iwd, station, iwd+".Station.Scanning", &scanning); err != nil || !scanning {
				break
			}
		}
		return nil, err
	case "leave":
		return nil, p.h.call(ctx, iwd, station, iwd+".Station.Disconnect", nil)
	case "forget":
		return nil, p.h.call(ctx, iwd, known, iwd+".KnownNetwork.Forget", nil)
	case "join":
		if err = p.join(ctx, target, iwd+".Network.Connect", c.Values["password"]); err != nil {
			return nil, err
		}
		if known != "" {
			return &Request{Area: "network", Section: "wifi", Key: c.Key, Action: "leave"}, nil
		}
		return &Request{Area: "network", Section: "wifi", Key: c.Key, Action: "forget"}, nil
	case "hidden":
		if err = p.join(ctx, station, iwd+".Station.ConnectHiddenNetwork", c.Values["password"], c.Values["name"]); err != nil {
			return nil, err
		}
		return &Request{Area: "network", Section: "wifi", Key: c.Values["name"], Action: "forget"}, nil
	}
	return nil, wrongRequest(c)
}

const agentPath = dbus.ObjectPath("/system_config/agent")

// join connects while answering iwd's question for the password.
func (p network) join(ctx context.Context, path dbus.ObjectPath, method, password string, args ...any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	conn, err := p.h.bus(ctx)
	if err != nil {
		return err
	}
	asked := false
	err = conn.Export(agentPath, dbus.Interface{Name: iwd + ".Agent", Methods: map[string]any{
		"Release": func() {},
		"Cancel":  func(string) {},
		"RequestPassphrase": func(dbus.ObjectPath) (string, error) {
			if password == "" || asked {
				return "", &dbus.Error{Name: iwd + ".Agent.Error.Canceled"}
			}
			asked = true
			return password, nil
		},
	}})
	if err != nil {
		return err
	}
	defer conn.Unexport(agentPath, iwd+".Agent")
	manager := conn.Object(iwd, "/net/connman/iwd")
	if err = manager.Call(ctx, iwd+".AgentManager.RegisterAgent", agentPath).Err; err != nil {
		return explain(err)
	}
	defer manager.Call(context.WithoutCancel(ctx), iwd+".AgentManager.UnregisterAgent", agentPath)
	err = conn.Object(iwd, path).Call(ctx, method, args...).Err
	var known *dbus.Error
	if errors.As(err, &known) {
		switch known.Name {
		case iwd + ".Failed":
			return Errorf("password", "could not connect; the password may be wrong")
		case iwd + ".Aborted", iwd + ".Agent.Error.Canceled":
			return Errorf("password", "this network needs a password")
		case iwd + ".NotFound":
			return Errorf("name", "there is no such network in reach")
		}
		return fmt.Errorf("could not connect: %w", explain(err))
	}
	return err
}
