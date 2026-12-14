package linux

import (
	"os/exec"

	"github.com/codemodify/baselinelinux/system-config/settings"
)

func hasProgram(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// Machine are the settings only an administrator changes.
func Machine(h *Host) []settings.Part {
	parts := []settings.Part{machine{h}, hardware{h}, network{h}, bluetooth{h}, clock{h}, language{h, hasProgram(diskTool)}, users{h}, power{h, hasProgram(diskTool)}, firewall{h}, services{h}}
	if _, err := exec.LookPath("lpadmin"); err == nil {
		parts = append(parts, printers{h, &foundPrinters{}})
	}
	if hasProgram(diskTool) {
		parts = append(parts, encryption{h}, updates{h})
	}
	return parts
}

// User are the settings of the user who runs the interface.
func User(h *Host) []settings.Part {
	var parts []settings.Part
	for _, program := range []string{"coda-display", "hyprctl"} {
		if _, err := exec.LookPath(program); err == nil {
			parts = append(parts, screens{h, running{h}}, pointer{h, running{h}})
			break
		}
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
