package linux

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"testing"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

func TestDirect(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", folder)
	settleWait = 0
	h, _ := host(t, nil, nil)
	area := screens{h, running{h}}
	if _, ok := area.d.(running).now().(hyprland); !ok {
		t.Fatal("no socket, and not Hyprland")
	}
	l, err := net.Listen("unix", directSocket())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	now := `{"on":true,"mode":"1920x1080@60.00","scale":1,"x":0,"y":0,"rotation":0`
	var sets []string
	refuse := false
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			var r struct {
				Set *struct{ Screens map[string]json.RawMessage }
			}
			json.Unmarshal([]byte(line), &r)
			switch {
			case r.Set == nil:
				c.Write([]byte(`{"screens":[` + now + `,"name":"DP-1","model":"Desk","modes":["1920x1080@60.00","1280x720@60.00"]}],"input":{"speed":0.5},"touchpad":true}` + "\n"))
			case refuse:
				c.Write([]byte(`{"error":"no"}` + "\n"))
			default:
				sets = append(sets, line)
				if s := r.Set.Screens["desc:Desk"]; s != nil {
					now = strings.TrimSuffix(string(s), "}")
				}
				c.Write([]byte("{}\n"))
			}
			c.Close()
		}
	}()
	in, err := area.d.input(ctx)
	if err != nil || in.Speed != .5 || !in.touchpad {
		t.Fatal(in, err)
	}
	if err := apply(t, area, Request{Section: "screens", Key: "DP-1", Values: Values{"mode": "1280x720@60.00"}}); err != nil {
		t.Fatal(err)
	}
	all, err := area.d.screens(ctx)
	if err != nil || len(all) != 1 || all[0].Mode != "1280x720@60.00" || len(sets) != 1 {
		t.Fatal(all, err, sets)
	}
	refuse = true
	if err := apply(t, area, Request{Section: "screens", Key: "DP-1", Values: Values{"mode": "1920x1080@60.00"}}); err == nil || !strings.Contains(err.Error(), "refused this: no") {
		t.Fatal(err)
	}
	if w, _ := h.wanted(); w.Screens["desc:Desk"].Mode != "1280x720@60.00" {
		t.Fatal("what was refused is kept", w)
	}
}
