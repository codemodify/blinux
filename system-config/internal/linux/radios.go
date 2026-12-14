package linux

import (
	"context"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// Airplane mode turns off every radio at once: Wi-Fi, Bluetooth and mobile data. The
// kernel keeps a switch for each, and systemd restores them at the next start.

const radioSwitches = "sys/class/rfkill"

// airplane is the section for it, if the machine has a radio.
func (p network) airplane() []Section {
	all := p.h.entries(radioSwitches)
	if len(all) == 0 {
		return nil
	}
	silent := true
	for _, radio := range all {
		silent = silent && (p.h.line(radio+"/soft") == "1" || p.h.line(radio+"/hard") == "1")
	}
	return []Section{{ID: "airplane", Title: "Airplane mode", KeepWithin: 60, Fields: []Field{
		{ID: "on", Title: "Airplane mode", Help: "Turns off Wi-Fi, Bluetooth and mobile data together", Kind: Switch}},
		Records: single(Values{"on": SwitchValue(silent)})}}
}

func (p network) applyAirplane(ctx context.Context, c Change) error {
	if c.Action != "" {
		return wrongRequest(c)
	}
	do := "unblock"
	if c.Values["on"] == On {
		do = "block"
	}
	_, err := p.h.Run(ctx, "", "rfkill", do, "all")
	return err
}
