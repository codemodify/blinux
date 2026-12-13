package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMachineSettings(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{"usr/share/zoneinfo/Europe/Paris": "x", "usr/share/kbd/keymaps/i386/azerty/fr.map.gz": "x",
		"usr/share/i18n/SUPPORTED": "fr_FR.UTF-8 UTF-8  \nfr_FR ISO-8859-1  \n", "etc/localtime": "old"} {
		if err := durableWrite(filepath.Join(root, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	good := machineSettings{"attic-2", "fr_FR.UTF-8", "fr", "Europe/Paris"}
	if err := good.check(root); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*machineSettings){
		func(m *machineSettings) { m.Hostname = "a b" }, func(m *machineSettings) { m.Hostname = "-a" },
		func(m *machineSettings) { m.Language = "fr_FR" }, func(m *machineSettings) { m.Language = "xx_XX.UTF-8" },
		func(m *machineSettings) { m.Keyboard = "../fr" }, func(m *machineSettings) { m.Keyboard = "zz" },
		func(m *machineSettings) { m.Zone = "../../etc/passwd" }, func(m *machineSettings) { m.Zone = "Europe" }, func(m *machineSettings) { m.Zone = "" },
	} {
		bad := good
		change(&bad)
		if bad.check(root) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := good.write(root); err != nil {
		t.Fatal(err)
	}
	link, _ := os.Readlink(filepath.Join(root, "etc/localtime"))
	name, _ := os.ReadFile(filepath.Join(root, "etc/hostname"))
	if link != "../usr/share/zoneinfo/Europe/Paris" || string(name) != "attic-2\n" {
		t.Fatal(link, string(name))
	}
}
