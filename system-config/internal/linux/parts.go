package linux

import (
	"os/exec"

	"github.com/codemodify/baselinelinux/system-config/settings"
)

// Machine are the settings only an administrator changes.
func Machine(h *Host) []settings.Part {
	parts := []settings.Part{machine{h}, hardware{h}, network{h}, bluetooth{h}, clock{h}, language{h}, users{h}, power{h}, firewall{h}, services{h}}
	if _, err := exec.LookPath("lpadmin"); err == nil {
		parts = append(parts, printers{h, &foundPrinters{}})
	}
	if _, err := exec.LookPath("baseline-update"); err == nil {
		parts = append(parts, updates{h})
	}
	return parts
}

// User are the settings of the user who runs the interface.
func User(h *Host) []settings.Part {
	var parts []settings.Part
	if _, err := exec.LookPath("hyprctl"); err == nil {
		parts = append(parts, screens{h, hyprland{h}}, pointer{h, hyprland{h}})
	}
	if hasLook() {
		parts = append(parts, look{h})
	}
	parts = append(parts, sound{h}, disks{h})
	if _, err := exec.LookPath(sandboxTool); err == nil {
		parts = append(parts, apps{h})
	}
	return parts
}
