package install

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/codemodify/baselinelinux/system-config/settings"
)

func TestDistro(t *testing.T) {
	if d := ReadDistro(""); d.Name != "Baseline Linux" || d.MinimumDisk() != 34 || d.Defaults.Hostname != "baseline" {
		t.Fatal(d)
	}
	path := filepath.Join(t.TempDir(), "distro.json")
	os.WriteFile(path, []byte(`{"name":"CodaLinux","disk":{"system_gib":16},"defaults":{"hostname":"coda","language":"de_DE.UTF-8","user":"user","password":"1"},"installer":{"command":"x"}}`), 0o644)
	d := ReadDistro(path)
	if d.Name != "CodaLinux" || d.MinimumDisk() != 42 || d.Defaults.Language != "de_DE.UTF-8" {
		t.Fatal(d)
	}
	fields, start := Questions(d, Choices{Disks: settings.Options("/dev/vda")})
	if len(fields) != 9 || start["disk"] != "/dev/vda" || start["hostname"] != "coda" || start["encrypt"] != settings.On ||
		start["user"] != "user" || start["password"] != "1" || start["again"] != "1" {
		t.Fatal(fields, start)
	}
	// Every question is on exactly one page.
	seen := map[string]int{}
	for _, p := range Pages {
		for _, id := range p.Fields {
			seen[id]++
		}
	}
	for _, f := range fields {
		if seen[f.ID] != 1 {
			t.Error(f.ID, seen[f.ID])
		}
		delete(seen, f.ID)
	}
	if len(seen) != 0 {
		t.Error("pages name fields that are not asked:", seen)
	}
}

func TestCheck(t *testing.T) {
	good := settings.Values{"hostname": "coda", "user": "ann", "password": "1", "again": "1"}
	if p := Check(good); p != nil {
		t.Fatal(p)
	}
	wrong := func(v settings.Values) []string {
		var fields []string
		for _, p := range Check(v) {
			var e *settings.Error
			if errors.As(p, &e) {
				fields = append(fields, e.Field)
			}
		}
		return fields
	}
	bad := settings.Values{"hostname": "-coda", "user": "root", "password": "1", "again": "2"}
	if f := wrong(bad); !slices.Equal(f, []string{"hostname", "user", "again"}) {
		t.Fatal(f)
	}
	if f := wrong(settings.Values{"hostname": "a", "user": "Ann"}); !slices.Equal(f, []string{"user", "password"}) {
		t.Fatal(f)
	}
}

func TestReading(t *testing.T) {
	disks := Disks([]string{"/dev/vda\t68719476736\tQEMU disk", "broken"})
	if len(disks) != 1 || disks[0].Title != "/dev/vda  69 GB  QEMU disk" {
		t.Fatal(disks)
	}
	l := Languages("C.UTF-8 UTF-8\nde_DE.UTF-8 UTF-8\nde_DE ISO-8859-1\nen_US.UTF-8 UTF-8\n")
	if len(l) != 2 || l[0].Value != "C.UTF-8" || l[1].Value != "en_US.UTF-8" { // de_DE is not built
		t.Fatal(l)
	}
	args := Arguments(settings.Values{"disk": "/dev/vda", "user": "ann", "encrypt": settings.On, "password": "never on the command line"})
	if !slices.Contains(args, "--encrypt") || slices.Contains(args, "never on the command line") || !slices.Contains(args, "--password-stdin") {
		t.Fatal(args)
	}
}
