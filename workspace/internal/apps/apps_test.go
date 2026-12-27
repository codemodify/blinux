package apps

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func entry(t *testing.T, folder, name, text string) {
	t.Helper()
	path := filepath.Join(folder, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestList(t *testing.T) {
	user, system := t.TempDir(), t.TempDir()
	const head = "[Desktop Entry]\nType=Application\n"
	entry(t, system, "htop.desktop", head+"Name=Htop\nComment=Processes\nExec=htop\nTerminal=true\n[Desktop Action x]\nExec=nothing\n")
	entry(t, system, "gui.desktop", head+"Name=Gui\nExec=gui %U\n") // not in a terminal
	entry(t, system, "vendor/mail.desktop", head+"Name=Mail\nExec=\"mail tui\" --inbox %f 100%%\nTerminal=true\nPath=/srv\n")
	entry(t, system, "hidden.desktop", head+"Name=H\nExec=h\nTerminal=true\nNoDisplay=true\n")
	entry(t, system, "gnome.desktop", head+"Name=G\nExec=g\nTerminal=true\nOnlyShowIn=GNOME;\n")
	entry(t, system, "missing.desktop", head+"Name=M\nExec=m\nTerminal=true\nTryExec=not-there\n")
	entry(t, system, "over.desktop", head+"Name=Over (system)\nExec=over\nTerminal=true\n")
	entry(t, user, "over.desktop", head+"Name=Over (user)\nExec=over --mine\nTerminal=true\n")
	entry(t, user, "gone.desktop", "[Desktop Entry]\nHidden=true\n")
	entry(t, system, "gone.desktop", head+"Name=Gone\nExec=gone\nTerminal=true\n")
	entry(t, system, "own.desktop", head+"Name=Katalog\nExec=/usr/bin/appkatalog-tui\nTerminal=true\n")
	lookPath := func(name string) (string, error) {
		switch name {
		case "system-config-tui", "appkatalog-tui":
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	apps := List([]string{user, system}, lookPath)
	want := []App{
		{ID: "htop", Name: "Htop", Comment: "Processes", Command: []string{"htop"}},
		{ID: "own", Name: "Katalog", Command: []string{"/usr/bin/appkatalog-tui"}},
		{ID: "vendor-mail", Name: "Mail", Command: []string{"mail tui", "--inbox", "100%"}, Folder: "/srv"},
		{ID: "over", Name: "Over (user)", Command: []string{"over", "--mine"}},
		builtin[0], // Settings; App Katalog's own entry stands for it
	}
	if !reflect.DeepEqual(apps, want) {
		t.Fatalf("listed\n%+v\nwant\n%+v", apps, want)
	}
}

func TestFolders(t *testing.T) {
	env := map[string]string{}
	getenv := func(name string) string { return env[name] }
	if got := Folders(getenv, "/home/u"); !reflect.DeepEqual(got, []string{"/home/u/.local/share/applications",
		"/usr/local/share/applications", "/usr/share/applications"}) {
		t.Fatalf("%q", got)
	}
	env["XDG_DATA_HOME"], env["XDG_DATA_DIRS"] = "/d", "/a:relative:/a:/b"
	if got := Folders(getenv, "/home/u"); !reflect.DeepEqual(got, []string{"/d/applications", "/a/applications", "/b/applications"}) {
		t.Fatalf("%q", got)
	}
}
