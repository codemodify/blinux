package linux

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/codemodify/baselinelinux/system-config/settings"
)

func hasProgram(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// Machine are the settings only an administrator changes.
func Machine(h *Host) []settings.Part {
	parts := []settings.Part{machine{h}, hardware{h}, network{h}}
	if hasProgram("bluetoothctl") { // a desktop brings Bluetooth; Baseline alone has none
		parts = append(parts, bluetooth{h})
	}
	parts = append(parts, clock{h}, language{h, hasProgram(diskTool)}, users{h}, power{h, hasProgram(diskTool)}, firewall{h}, services{h})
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
	var d desktop
	for _, program := range []string{"coda-display", "hyprctl"} {
		if _, err := exec.LookPath(program); err == nil {
			d = running{h}
			parts = append(parts, screens{h, d}, pointer{h, d})
			break
		}
	}
	if d != nil {
		parts = append(parts, look{h: h, d: d, style: true, config: userConfig()})
	}
	// Sound and removable disks come with a desktop; Baseline alone has neither.
	if hasProgram("pw-dump") && hasProgram("wpctl") {
		parts = append(parts, sound{h})
	}
	if hasProgram("udisksctl") {
		parts = append(parts, disks{h})
	}
	if _, err := exec.LookPath(sandboxTool); err == nil {
		parts = append(parts, apps{h})
	}
	return parts
}

// userConfig is the folder of the user's settings, XDG_CONFIG_HOME.
func userConfig() string {
	if c := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(c) {
		return c
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config")
}
