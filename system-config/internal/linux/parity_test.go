package linux

import (
	"os"
	"slices"
	"strconv"
	"testing"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

func TestShell(t *testing.T) {
	h, calls := host(t, map[string]string{
		"etc/passwd": "ann:x:1000:1000::/home/ann:/bin/bash\nbob:x:1001:1001::/home/bob:/opt/odd\n", "etc/group": "wheel:x:998:ann\n", "etc/shadow": "ann:$y$a:1::::::\n",
		"etc/shells":   "# shells\n/bin/sh\n/bin/bash\n/usr/bin/bash\n/usr/bin/git-shell\n/usr/bin/zsh\n/usr/bin/fish\n",
		"usr/bin/bash": "", "usr/bin/sh": "", "usr/bin/zsh": "", "usr/bin/git-shell": ""}, nil)
	p := users{h}
	sections, err := p.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range sections[0].Fields {
		if f.ID == "shell" && !slices.Equal(f.Options, Options("bash", "zsh", "/opt/odd")) {
			t.Fatal(f.Options)
		}
	}
	if r := sections[0].Records; r[0].Values["shell"] != "bash" || r[1].Values["shell"] != "/opt/odd" {
		t.Fatal(r)
	}
	if err = apply(t, p, Request{Section: "users", Key: "ann", Values: Values{"shell": "zsh"}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"usermod --shell /usr/bin/zsh ann"}; !slices.Equal(*calls, want) {
		t.Fatalf("%q", *calls)
	}
}

func TestAirplaneMode(t *testing.T) {
	h, _ := host(t, nil, nil)
	if (network{h}).airplane() != nil {
		t.Fatal("airplane mode without a radio")
	}
	const at = radioSwitches + "/rfkill"
	h, calls := host(t, map[string]string{at + "0/soft": "1\n", at + "0/hard": "0\n", at + "1/soft": "0\n", at + "1/hard": "0\n", "sys/class/net/lo/x": ""}, nil)
	p := network{h}
	if v := p.airplane()[0].Records[0].Values["on"]; v != Off {
		t.Fatal("on though a radio is")
	}
	if err := h.write(at+"1/hard", "1\n", 0o644); err != nil {
		t.Fatal(err)
	}
	if v := p.airplane()[0].Records[0].Values["on"]; v != On {
		t.Fatal("off though no radio is on")
	}
	for _, on := range []string{Off, On} {
		if _, err := p.Apply(ctx, Change{Request: Request{Section: "airplane", Values: Values{"on": on}}}); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"rfkill unblock all", "rfkill block all"}; !slices.Equal(*calls, want) {
		t.Fatalf("%q", *calls)
	}
}

func TestLock(t *testing.T) {
	ask := "loginctl show-user " + strconv.Itoa(os.Getuid()) + " --property=Display --value"
	for session, want := range map[string]int{"": 1, "4": 2} {
		h, calls := host(t, nil, map[string]string{ask: session + "\n"})
		err := apply(t, screens{h, &fakeDesktop{}}, Request{Section: "lock", Action: "lock"})
		if (err == nil) != (session != "") || len(*calls) != want {
			t.Fatal(session, err, *calls)
		}
	}
}
