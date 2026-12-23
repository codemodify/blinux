package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestSplitExec(t *testing.T) {
	for in, want := range map[string][]string{
		`/usr/lib/firefox/firefox %u`: {"/usr/lib/firefox/firefox", "%u"},
		`sh  -c "a \"b\" c" ""`:       {"sh", "-c", `a "b" c`, ""},
		`app --name="two words" ; rm`: {"app", "--name=two words", ";", "rm"},
	} {
		if got := splitExec(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestLaunchersFollowTheEnvironment(t *testing.T) {
	m := testManager(t)
	data, outside := t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	write(t, filepath.Join(outside, "secret.png"), "secret")
	meta := Metadata{Schema: schema, Name: "web", Generation: "g", Permissions: Permissions{Network: "offline", Wayland: true}, App: &App{Name: "web"}}
	root := m.root(meta)
	db := filepath.Join(root, "var/lib/pacman/local")
	write(t, filepath.Join(db, "web-1/desc"), "%NAME%\nweb\n")
	write(t, filepath.Join(db, "web-1/files"), "%FILES%\nusr/share/applications/web.desktop\nusr/share/applications/../../evil.desktop\n")
	write(t, filepath.Join(db, "dep-1/desc"), "%NAME%\ndep\n\n%REASON%\n1\n")
	write(t, filepath.Join(db, "dep-1/files"), "usr/share/applications/dep.desktop\n")
	write(t, filepath.Join(root, "usr/share/applications/dep.desktop"), "[Desktop Entry]\nType=Application\nName=Dep\nExec=dep\n")
	write(t, filepath.Join(root, "usr/share/applications/web.desktop"), `[Desktop Entry]
Type=Application
Name=Web
Name[pt]=Rede
Exec=/usr/bin/web %u
TryExec=/usr/bin/host
DBusActivatable=true
Icon=web
Actions=private;
[Desktop Action private]
Name=Private
Exec=web --private %u
[Desktop Action hidden]
Exec=hidden
`)
	write(t, filepath.Join(root, "usr/share/icons/hicolor/48x48/apps/web.png"), "icon")
	if err := os.MkdirAll(filepath.Join(root, "usr/share/icons/hicolor/64x64/apps"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.png"), filepath.Join(root, "usr/share/icons/hicolor/64x64/apps/web.png")); err != nil {
		t.Fatal(err)
	}
	if err := m.publishLaunchers(&meta); err != nil {
		t.Fatal(err)
	}
	want := []string{"icons/hicolor/48x48/apps/system-sandbox.web.web.png", "applications/system-sandbox.web.web.desktop"}
	if !reflect.DeepEqual(meta.Launchers, want) {
		t.Fatalf("launchers %q", meta.Launchers)
	}
	b, err := os.ReadFile(filepath.Join(data, want[1]))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, s := range []string{" open web -- /usr/bin/web %u\n", " open web -- web --private %u\n", "Name=Web\n", "Name[pt]=Rede\n", "Icon=system-sandbox.web.web\n", "StartupWMClass=web\n"} {
		if !strings.Contains(text, s) {
			t.Errorf("missing %q in %s", s, text)
		}
	}
	for _, s := range []string{"TryExec", "DBusActivatable", "hidden"} {
		if strings.Contains(text, s) {
			t.Errorf("%q was copied: %s", s, text)
		}
	}
	entries, err := desktopEntries(root)
	if err != nil || len(entries) != 1 || !reflect.DeepEqual(entries[0].command(), []string{"/usr/bin/web"}) {
		t.Fatalf("%v %v", entries, err)
	}
	meta.Permissions.Wayland = false
	if err = m.publishLaunchers(&meta); err != nil || len(meta.Launchers) != 0 {
		t.Fatal(meta.Launchers, err)
	}
	for _, path := range want {
		if exists(filepath.Join(data, path)) {
			t.Error("left behind", path)
		}
	}
}

// Apps a program installs into the sandbox's home, as App Katalog does, are shown too,
// and leave with it.
func TestLaunchersOfTheHome(t *testing.T) {
	m := testManager(t)
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	meta := Metadata{Schema: schema, Name: "apps", Generation: "g", Permissions: Permissions{Network: "internet", Wayland: true}}
	write(t, filepath.Join(m.root(meta), "var/lib/pacman/local/.keep"), "")
	home := m.home("apps")
	share := filepath.Join(home, ".local/share")
	write(t, filepath.Join(share, "applications/appkatalog-codemodify-net-calc-calc.desktop"), "[Desktop Entry]\nType=Application\nName=Calculator\nExec=/home/sandbox/.appkatalog/bin/calc %F\nIcon=appkatalog-codemodify-net-calc\nMimeType=text/x-calc;\n")
	write(t, filepath.Join(share, "applications/hidden.desktop"), "[Desktop Entry]\nType=Application\nName=Hidden\nExec=hidden\nNoDisplay=true\n")
	write(t, filepath.Join(share, "icons/hicolor/48x48/apps/appkatalog-codemodify-net-calc.png"), "icon")
	if err := m.publishLaunchers(&meta); err != nil {
		t.Fatal(err)
	}
	want := []string{"icons/hicolor/48x48/apps/system-sandbox.apps.appkatalog-codemodify-net-calc.png", "applications/system-sandbox.apps.appkatalog-codemodify-net-calc-calc.desktop"}
	if !reflect.DeepEqual(meta.Launchers, want) {
		t.Fatalf("launchers %q", meta.Launchers)
	}
	b, err := os.ReadFile(filepath.Join(data, want[1]))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{" open apps -- /home/sandbox/.appkatalog/bin/calc %F\n", "Name=Calculator (apps)\n", "MimeType=text/x-calc;\n", "Icon=system-sandbox.apps.appkatalog-codemodify-net-calc\n"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("missing %q in %s", s, b)
		}
	}
	config := filepath.Join(t.TempDir(), "mimeapps.list")
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(config))
	write(t, config, "[Default Applications]\ntext/plain=editor.desktop;\ntext/x-calc=other.desktop;\n\n[Added Associations]\nimage/png=viewer.desktop;\n")
	write(t, filepath.Join(home, ".config/mimeapps.list"), "[Default Applications]\ntext/x-calc=appkatalog-codemodify-net-calc-calc.desktop;\ntext/x-calc2=appkatalog-codemodify-net-calc-calc.desktop;\ntext/x-gone=gone.desktop;\n")
	if err := m.publishLaunchers(&meta); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(config)
	if want := "[Default Applications]\ntext/plain=editor.desktop;\ntext/x-calc=system-sandbox.apps.appkatalog-codemodify-net-calc-calc.desktop;other.desktop;\ntext/x-calc2=system-sandbox.apps.appkatalog-codemodify-net-calc-calc.desktop;\n\n[Added Associations]\nimage/png=viewer.desktop;\n"; string(b) != want {
		t.Fatalf("the desktop's defaults:\n%s", b)
	}
	if err := os.RemoveAll(filepath.Join(share, "applications")); err != nil {
		t.Fatal(err)
	}
	if err := m.publishLaunchers(&meta); err != nil || len(meta.Launchers) != 0 {
		t.Fatal(meta.Launchers, err)
	}
	b, _ = os.ReadFile(config)
	if want := "[Default Applications]\ntext/plain=editor.desktop;\ntext/x-calc=other.desktop;\n\n[Added Associations]\nimage/png=viewer.desktop;\n"; string(b) != want {
		t.Fatalf("the desktop's defaults after the app left:\n%s", b)
	}
}

func TestAccess(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	write(t, filepath.Join(home, ".config/user-dirs.dirs"), "XDG_DOWNLOAD_DIR=\"$HOME/Transferências\"\nXDG_MUSIC_DIR=\"$HOME/\"\n")
	p, err := accessPermissions([]string{"internet", "screen", "downloads", "music"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Grant{{home + "/Transferências", "/home/sandbox/Downloads", true}, {home + "/Music", "/home/sandbox/Music", true}}
	if p.Network != "internet" || !p.Wayland || p.Audio || !reflect.DeepEqual(p.Folders, want) {
		t.Fatalf("%+v", p)
	}
	for _, g := range p.Folders {
		if err = validateGrant(g); err != nil {
			t.Error(err)
		}
	}
	if _, err = accessPermissions([]string{"everything"}); err == nil {
		t.Error("unknown access was accepted")
	}
	for _, target := range []string{"/home/sandbox/.config", "/home/sandbox", "/home/sandbox/a/b", "/etc", "/home/sandbox/../x"} {
		if validateGrant(Grant{Source: home, Target: target}) == nil {
			t.Error("accepted", target)
		}
	}
	write(t, filepath.Join(home, "Transferências/a b.pdf"), "")
	write(t, filepath.Join(home, "private.pdf"), "")
	got, err := sharedPath("file://"+home+"/Transfer%C3%AAncias/a%20b.pdf", p.Folders)
	if err != nil || got != "file:///home/sandbox/Downloads/a%20b.pdf" {
		t.Error(got, err)
	}
	if _, err = sharedPath(home+"/private.pdf", p.Folders); err == nil {
		t.Error("a private file was passed on")
	}
	if got, err = sharedPath("https://archlinux.org/", p.Folders); err != nil || got != "https://archlinux.org/" {
		t.Error(got, err)
	}
}

func TestLimitsAndProfiles(t *testing.T) {
	for memory, ok := range map[string]bool{"4G": true, "75%": true, "100%": true, "0%": false, "4": false, "infinity": false, "1G --x": false} {
		if (Limits{Memory: memory}.valid() == nil) != ok {
			t.Error(memory)
		}
	}
	files, err := filepath.Glob("../../apps.d/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal("no profiles", err)
	}
	defer func(d []string) { profileDirs = d }(profileDirs)
	profileDirs = []string{"../../apps.d"}
	known := map[string]bool{}
	for _, a := range accessWords {
		known[a.word] = true
	}
	for _, name := range profileNames() {
		p, err := readProfile(name)
		if err != nil {
			t.Error(err)
			continue
		}
		for _, a := range p.Access {
			if !known[a] {
				t.Errorf("%s: unknown access %s", name, a)
			}
		}
		var strict Profile
		f, _ := os.Open("../../apps.d/" + name + ".json")
		d := json.NewDecoder(f)
		d.DisallowUnknownFields()
		if err = d.Decode(&strict); err != nil {
			t.Error(name, err)
		}
		f.Close()
	}
}

func TestOwnNames(t *testing.T) {
	var entries []desktopEntry
	for _, f := range []string{"gimp.desktop", "org.gnome.Papers.desktop", "org.freedesktop.Notifications.desktop", "org.gnome.desktop"} {
		entries = append(entries, desktopEntry{file: f})
	}
	if got := ownNames(entries); !reflect.DeepEqual(got, []string{"org.gnome.Papers.*"}) {
		t.Fatal(got)
	}
	if !busPattern.MatchString("org.gnome.Papers.*") {
		t.Fatal("the launch refuses the name")
	}
}

func TestUsesGTK(t *testing.T) {
	root := t.TempDir()
	if usesGTK(root) {
		t.Fatal("found GTK in an empty folder")
	}
	write(t, filepath.Join(root, "usr/lib/libgtk-3.so.0"), "")
	if !usesGTK(root) {
		t.Fatal("did not find GTK")
	}
}

func TestLinksStayInTheSandbox(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	write(t, filepath.Join(dir, "usr/lib/office/start.desktop"), "inside")
	write(t, filepath.Join(outside, "secret"), "secret")
	for name, to := range map[string]string{"good": "/usr/lib/office/start.desktop", "evil": filepath.Join(outside, "secret"), "up": "../../" + outside + "/secret", "loop": "/loop"} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if b, err := readWithin(root, "good"); err != nil || string(b) != "inside" {
		t.Error(string(b), err)
	}
	for _, name := range []string{"evil", "up", "loop"} {
		if b, err := readWithin(root, name); err == nil {
			t.Error(name, string(b))
		}
	}
}

func TestChooseAccess(t *testing.T) {
	for _, c := range []struct {
		args, rest, access []string
		fails              bool
	}{
		{args: []string{"web"}, rest: []string{"web"}},
		{args: []string{"web", "--access", "none"}, rest: []string{"web"}, access: []string{}},
		{args: []string{"web", "--without", "downloads,local,microphone"}, rest: []string{"web"}, access: []string{"internet", "screen", "graphics", "sound"}},
		{args: []string{"web", "--without", "none"}, rest: []string{"web"},
			access: []string{"internet", "local", "screen", "graphics", "sound", "microphone", "downloads"}},
		{args: []string{"web", "--with", "notifications,music"}, rest: []string{"web"},
			access: []string{"internet", "local", "screen", "graphics", "sound", "microphone", "notifications", "downloads", "music"}},
		{args: []string{"web", "--access", "sound,screen"}, rest: []string{"web"}, access: []string{"screen", "sound"}},
		{args: []string{"web", "--without", "teleport"}, fails: true},
		{args: []string{"web", "--with", "camera"}, rest: []string{"web"},
			access: []string{"internet", "local", "screen", "graphics", "sound", "microphone", "camera", "downloads"}},
	} {
		rest, access, err := chooseAccess(c.args)
		if (err != nil) != c.fails || !slices.Equal(rest, c.rest) || !slices.Equal(access, c.access) || (c.access != nil) != (access != nil) {
			t.Errorf("%q: %q %q %v", c.args, rest, access, err)
		}
	}
}
