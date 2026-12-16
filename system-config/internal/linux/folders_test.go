package linux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFolders(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".config")
	if err := Folders(home, config); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(config, "user-dirs.dirs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`XDG_DOWNLOAD_DIR="$HOME/Downloads"`, `XDG_DESKTOP_DIR="$HOME"`, `XDG_VIDEOS_DIR="$HOME/Videos"`} {
		if !strings.Contains(string(text), want+"\n") {
			t.Fatalf("no %s in %s", want, text)
		}
	}
	for _, name := range []string{"Documents", "Downloads", "Music", "Pictures", "Videos"} {
		if info, err := os.Stat(filepath.Join(home, name)); err != nil || !info.IsDir() {
			t.Fatal(name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "Desktop")); err == nil {
		t.Fatal("a Desktop folder nobody asked for")
	}

	// The person removes a folder and moves another: both choices stay.
	os.Remove(filepath.Join(home, "Music"))
	os.WriteFile(filepath.Join(config, "user-dirs.dirs"), []byte(`XDG_DOWNLOAD_DIR="$HOME/In"`+"\n"), 0o644)
	if err := Folders(home, config); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "Music")); err == nil {
		t.Fatal("a removed folder came back")
	}
	if text, _ = os.ReadFile(filepath.Join(config, "user-dirs.dirs")); string(text) != `XDG_DOWNLOAD_DIR="$HOME/In"`+"\n" {
		t.Fatal("the person's file was rewritten:", string(text))
	}
}
