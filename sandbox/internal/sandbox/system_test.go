package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestSystemApps(t *testing.T) {
	m := testManager(t)
	m.Yes = true
	data, system, profiles := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	defer func(d []string, f string, i func([]string) error) {
		profileDirs, systemFiles, installedPackages = d, f, i
	}(profileDirs, systemFiles, installedPackages)
	profileDirs, systemFiles = []string{profiles}, system
	installed := []string{"mail"}
	installedPackages = func(pkgs []string) error {
		for _, p := range pkgs {
			if !slices.Contains(installed, p) {
				return errors.New(p + " is missing")
			}
		}
		return nil
	}
	write(t, filepath.Join(profiles, "mail.json"), `{"title":"Mail","packages":["mail"],"access":["internet","screen","documents"],"system":true,"default":true}`)
	write(t, filepath.Join(profiles, "music.json"), `{"title":"Music","packages":["music"],"access":["screen"],"system":true,"default":true}`)
	write(t, filepath.Join(profiles, "web.json"), `{"title":"Web","packages":["web"],"access":["screen"]}`)
	db := filepath.Join(system, "var/lib/pacman/local")
	for _, p := range []string{"mail", "other"} {
		write(t, filepath.Join(db, p+"-1/desc"), "%NAME%\n"+p+"\n")
		write(t, filepath.Join(db, p+"-1/files"), "%FILES%\nusr/share/applications/"+p+".desktop\n")
		write(t, filepath.Join(system, "usr/share/applications/"+p+".desktop"), "[Desktop Entry]\nType=Application\nName="+p+"\nExec="+p+"-gui %F\nIcon="+p+"\nMimeType=text/x-"+p+";\n")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.MkdirAll(filepath.Join(os.Getenv("HOME"), "Documents"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := m.defaults(); err != nil {
		t.Fatal(err)
	}
	meta, err := m.read("mail")
	// Every sandbox starts with the default access, whatever its profile says.
	if err != nil || !meta.System || meta.Permissions.Network != "internet,local" || !meta.Permissions.Wayland || !meta.Permissions.GPU ||
		!meta.Permissions.Audio || !meta.Permissions.Microphone || meta.Permissions.Notifications || len(meta.Permissions.Folders) != 1 {
		t.Fatalf("%+v %v", meta, err)
	}
	if exists(m.dir("music")) || exists(m.dir("web")) {
		t.Fatal("added an app that is not installed, or not the system's")
	}
	// Its entry takes the system's place: the same name, the system's icon, started in it.
	if !reflect.DeepEqual(meta.Launchers, []string{"applications/mail.desktop"}) {
		t.Fatalf("launchers %q", meta.Launchers)
	}
	b, err := os.ReadFile(filepath.Join(data, "applications/mail.desktop"))
	text := string(b)
	for _, s := range []string{" open mail -- mail-gui %F\n", "Icon=mail\n", "MimeType=text/x-mail;\n"} {
		if err != nil || !strings.Contains(text, s) {
			t.Errorf("missing %q in %s %v", s, text, err)
		}
	}
	if m.root(meta) != system {
		t.Fatal(m.root(meta))
	}
	for _, op := range []string{"install", "update", "remove"} {
		if err = m.packageOperation("mail", op, []string{"x"}); err == nil || !strings.Contains(err.Error(), "part of the system") {
			t.Errorf("%s: %v", op, err)
		}
	}
	if err = m.clone("mail", "copy"); err == nil || exists(m.dir("copy")) {
		t.Fatal("copied the system", err)
	}
	if err = m.defaults(); err != nil {
		t.Fatal("a second time:", err)
	}
	// As delete does, without a service manager to ask whether it runs.
	meta.Permissions.Wayland = false
	if err = m.publishLaunchers(&meta); err != nil || exists(filepath.Join(data, "applications/mail.desktop")) {
		t.Fatal("deleting leaves its entry", err)
	}
	if err = removeTree(m.dir("mail")); err != nil {
		t.Fatal(err)
	}
	if err = m.defaults(); err != nil || !exists(m.dir("mail")) {
		t.Fatal("a default app is given back", err)
	}
}

func TestSystemRoot(t *testing.T) {
	args := strings.Join(systemRoot(), " ")
	for _, s := range []string{"--ro-bind /usr /usr", "--symlink usr/lib /lib64", "--dir /etc"} {
		if !strings.Contains(args, s) {
			t.Errorf("missing %q in %s", s, args)
		}
	}
	for _, s := range []string{"shadow", "/home", "/var", "/etc /etc"} {
		if strings.Contains(args, s) {
			t.Errorf("%q in %s", s, args)
		}
	}
	runtime := t.TempDir()
	dir, err := sharedRuntime(runtime, "baseline-sandbox-x-mail-")
	if st, e := os.Stat(dir); err != nil || e != nil || st.Mode().Perm() != 0o700 || !strings.HasPrefix(dir, runtime) {
		t.Fatal(dir, err, e)
	}
	if _, err = sharedRuntime("", "x"); err == nil {
		t.Fatal("no runtime folder")
	}
}
