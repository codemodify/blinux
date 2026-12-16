package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDistro(t *testing.T) {
	d, err := parseDistro([]byte(`{"format":1,"id":"codalinux","name":"CodaLinux","packages":["codalinux-desktop"],"start":"graphical","disk":{"system_gib":16}}`))
	if err != nil || d.target() != "graphical.target" || d.minimumDisk() != 42<<30 || d.Defaults.Hostname != "codalinux" || !strings.Contains(d.osRelease(), "ID=codalinux\n") {
		t.Fatalf("%+v %v", d, err)
	}
	if d, err = parseDistro([]byte(`{ "format": 1, "id": "testdistro", "name": "Test Distro", "packages": [] }`)); err != nil || d.target() != "multi-user.target" || d.minimumDisk() != 34<<30 || d.Installer != nil {
		t.Fatalf("%+v %v", d, err)
	}
	if d, err = parseDistro([]byte(`{"format":1,"id":"a","name":"A","packages":[],"defaults":{"user":"user","password":"1"}}`)); err != nil || d.Defaults.User != "user" || d.Defaults.Password != "1" {
		t.Fatalf("%+v %v", d, err)
	}
	if d, err = parseDistro([]byte(`{"format":1,"id":"a","name":"A","packages":[],"source":{"url":"http://10.0.2.2:8737/","key":"0123456789ABCDEF0123456789ABCDEF01234567"}}`)); err != nil || d.server() != "http://10.0.2.2:8737" {
		t.Fatalf("%+v %v", d, err)
	}
	if d.Source = nil; d.server() != "file://"+ownRepository {
		t.Fatal(d.server())
	}
	if d, err = parseDistro([]byte(`{"format":1,"id":"a","name":"A","packages":[],"installer":{"packages":["a-installer"],"command":"/usr/lib/a/install"}}`)); err != nil || d.Installer.Command != "/usr/lib/a/install" {
		t.Fatalf("%+v %v", d, err)
	}
	for _, bad := range []string{
		`{"format":2,"id":"a","name":"A","packages":[]}`, `{"format":1,"id":"A b","name":"A","packages":[]}`,
		`{"format":1,"id":"a","name":"A"}`, `{"format":1,"id":"a","name":"A","packages":["--root"]}`,
		`{"format":1,"id":"a","name":"A","packages":["x","x"]}`, `{"format":1,"id":"a","name":"A","packages":["a"]}`,
		`{"format":1,"id":"a","name":"A\"\nB","packages":[]}`, `{"format":1,"id":"baseline","name":"A","packages":[]}`,
		`{"format":1,"id":"a","name":"A","packages":[],"script":"x"}`, `{"format":1,"id":"a","name":"A","packages":[]} x`,
		`{"format":1,"id":"a","name":"A","packages":[],"start":"web"}`, `{"format":1,"id":"a","name":"A","packages":[],"disk":{"system_gib":4}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"source":{"url":"https://example.org","key":"k"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"defaults":{"user":"root"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"defaults":{"user":"Ann"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"defaults":{"password":"a\nb"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"source":{"url":"ftp://example.org","key":"0123456789ABCDEF0123456789ABCDEF01234567"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"source":{"url":"https://example.org/a b","key":"0123456789ABCDEF0123456789ABCDEF01234567"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"source":{"url":"https://example.org\nServer = file:///","key":"0123456789ABCDEF0123456789ABCDEF01234567"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"source":{"url":"https://example.org/../x","key":"0123456789ABCDEF0123456789ABCDEF01234567"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"installer":{"packages":["x"],"command":"rm -rf /"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"installer":{"packages":["x"],"command":"/usr/lib/../../bin/sh"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"installer":{"packages":[],"command":"x"}}`,
		`{"format":1,"id":"a","name":"A","packages":[],"installer":{"packages":["x"],"command":"x","more":1}}`,
	} {
		if d, err := parseDistro([]byte(bad)); err == nil {
			t.Errorf("accepted %s as %+v", bad, d)
		}
	}
}

func TestNewerDefinitionOnAMachine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "distro.json")
	if err := os.WriteFile(path, []byte(`{"format":1,"id":"a","name":"A","packages":[],"later":{"x":1}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if d, err := readDistro(path); err != nil || d.ID != "a" {
		t.Fatal(d, err)
	}
}

func TestNoDistroIsBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "distro.json")
	d, err := readDistro(path)
	if err != nil || d.ID != "baseline" || !strings.Contains(d.osRelease(), "ID=baselinelinux\n") {
		t.Fatal(d, err)
	}
	if err = os.WriteFile(path, []byte("{"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = readDistro(path); err == nil {
		t.Fatal("a damaged definition must stop an update, not turn the system into Baseline")
	}
}
