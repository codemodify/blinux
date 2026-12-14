package linux

import (
	"os"
	"strings"
	"testing"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

func TestHardware(t *testing.T) {
	const at = "sys/bus/usb/devices/"
	h, _ := host(t, map[string]string{
		"sys/class/dmi/id/sys_vendor": "Maker\n", "sys/class/dmi/id/product_name": "20XX\n", "sys/class/dmi/id/product_version": "Thin Book 7\n",
		"sys/class/dmi/id/product_serial": "SECRET\n",
		"proc/cpuinfo":                    "model name\t: Fast CPU\nphysical id\t: 0\ncore id\t: 0\n\nmodel name\t: Fast CPU\nphysical id\t: 0\ncore id\t: 0\n\nphysical id\t: 0\ncore id\t: 1\n",
		"proc/meminfo":                    "MemTotal: 16777216 kB\n",
		at + "usb1/idVendor":              "1d6b", at + "usb1/bDeviceClass": "09",
		at + "1-2/idVendor": "046d", at + "1-2/bDeviceClass": "00", at + "1-2/manufacturer": "Logi", at + "1-2/product": "Logi Mouse",
		at + "1-3/idVendor": "1234", at + "1-3/idProduct": "5678", at + "1-3/serial": "SECRET",
		at + "1-2/1-2:1.0/x": "",
	}, map[string]string{"lspci -D -vmm -k -nn": "Slot:\t0000:00:02.0\nClass:\tVGA compatible controller [0300]\nVendor:\tIntel Corporation [8086]\nDevice:\tIris Xe Graphics [9a49]\nRev:\t01\nDriver:\ti915\nModule:\txe\n\n" +
		"Slot:\t0000:00:14.3\nClass:\tNetwork controller [0280]\nVendor:\tIntel Corporation [8086]\nDevice:\tWi-Fi 6 AX201 [a0f0]\n\n"})
	if err := os.Symlink("../../usbhid", h.path(at+"1-2/1-2:1.0/driver")); err != nil {
		t.Fatal(err)
	}
	sections, err := hardware{h}.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Section{}
	for _, s := range sections {
		got[s.ID] = s
		for _, r := range s.Records {
			for _, v := range r.Values {
				if strings.Contains(v+r.Title, "SECRET") {
					t.Fatal("a serial number is told", r)
				}
			}
		}
	}
	c := got["computer"].Records[0].Values
	if c["model"] != "20XX (Thin Book 7)" || c["processor"] != "Fast CPU" || !strings.HasPrefix(c["cores"], "2, running") || c["memory"] != "16.0 GiB" {
		t.Fatal(c)
	}
	if r := got["graphics"].Records; len(r) != 1 || r[0].Title != "Intel Iris Xe Graphics" || r[0].Values["driver"] != "i915" {
		t.Fatal(r)
	}
	if r := got["network"].Records; len(r) != 1 || r[0].Values["driver"] != "none" {
		t.Fatal(r)
	}
	if r := got["usb"].Records; len(r) != 2 || r[0].Title != "Logi Mouse" || r[0].Values["driver"] != "usbhid" || r[1].Title != "1234:5678" {
		t.Fatal(r)
	}
	if _, ok := got["sound"]; ok || len(got["pci"].Records) != 2 {
		t.Fatal(got)
	}
}
