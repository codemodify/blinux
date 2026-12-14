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
	in := `{"speed":0.5}`
	refuse := false
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			var r struct {
				Set *struct {
					Screens map[string]json.RawMessage
					Input   json.RawMessage
				}
			}
			json.Unmarshal([]byte(line), &r)
			switch {
			case r.Set == nil:
				c.Write([]byte(`{"screens":[` + now + `,"name":"DP-1","model":"Desk","modes":["1920x1080@60.00","1280x720@60.00"]}],"input":` + in + `,"touchpad":true,"languages":[{"id":"method:pinyin","name":"Chinese (Pinyin)"},{"id":"ru","name":"Russian"}]}` + "\n"))
			case refuse:
				c.Write([]byte(`{"error":"no"}` + "\n"))
			default:
				sets = append(sets, line)
				if s := r.Set.Screens["desc:Desk"]; s != nil {
					now = strings.TrimSuffix(string(s), "}")
				}
				if r.Set.Input != nil {
					in = string(r.Set.Input)
				}
				c.Write([]byte("{}\n"))
			}
			c.Close()
		}
	}()
	is, err := area.d.input(ctx)
	if err != nil || is.Speed != .5 || !is.touchpad {
		t.Fatal(is, err)
	}
	keys := pointer{h, running{h}}
	languages := func() (names []string, left int) {
		sections, err := keys.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s := sections[len(sections)-1]
		if s.ID != "languages" {
			t.Fatal(s)
		}
		for _, r := range s.Records {
			names = append(names, r.Title)
		}
		return names, len(s.Actions[0].Fields[0].Options)
	}
	for _, id := range []string{"ru", "method:pinyin"} {
		if err := apply(t, keys, Request{Section: "languages", Action: "add", Values: Values{"language": id}}); err != nil {
			t.Fatal(err)
		}
	}
	if names, left := languages(); strings.Join(names, ",") != "Russian,Chinese (Pinyin)" || left != 0 {
		t.Fatal(names, left)
	}
	if err := apply(t, keys, Request{Section: "languages", Key: "ru", Action: "remove"}); err != nil {
		t.Fatal(err)
	}
	if names, left := languages(); strings.Join(names, ",") != "Chinese (Pinyin)" || left != 1 || !strings.Contains(in, `"speed":0.5`) {
		t.Fatal(names, left, in)
	}
	sets = nil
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
