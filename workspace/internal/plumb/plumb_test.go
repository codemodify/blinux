package plumb

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPlumb(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "src")
	os.MkdirAll(filepath.Join(project, "docs"), 0o700)
	os.WriteFile(filepath.Join(project, "main.go"), nil, 0o600)
	os.WriteFile(filepath.Join(project, "shot.png"), nil, 0o600)
	place := Place{Folder: project, Home: home, Editor: "nano"}
	rules, err := Parse("# pictures\n\\.(png|jpe?g)$   media-player-image-tui $file\n^https://example\\.org/(\\w+)  echo $1\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, each := range []struct {
		text    string
		command []string
		folder  string
		copied  bool
	}{
		{"main.go:12:3", []string{"nano", "+12", filepath.Join(project, "main.go")}, project, false},
		{"main.go", []string{"nano", filepath.Join(project, "main.go")}, project, false},
		{"docs", nil, filepath.Join(project, "docs"), false},
		{"~/src", nil, project, false},
		{"shot.png", []string{"media-player-image-tui", filepath.Join(project, "shot.png")}, project, false},
		{"https://example.org/abc", []string{"echo", "abc"}, project, false},
		{"https://other.org", nil, "", true},
	} {
		got, ok := Plumb(each.text, rules, place)
		if !ok || !slices.Equal(got.Command, each.command) || got.Folder != each.folder || got.Copy != each.copied || got.Why == "" {
			t.Errorf("Plumb(%q) = %+v, %v", each.text, got, ok)
		}
	}
	if _, ok := Plumb("missing.go:3", rules, place); ok {
		t.Error("a missing file plumbed")
	}
	if _, err := Parse("alone\n"); err == nil {
		t.Error("a rule with no command")
	}
	if _, err := Parse("(  x\n"); err == nil {
		t.Error("a bad pattern")
	}
	if rules, err := Read(filepath.Join(home, "none")); rules != nil || err != nil {
		t.Error("a missing file is no rules")
	}
}

func TestEditor(t *testing.T) {
	env := map[string]string{"EDITOR": "micro"}
	none := func(string) (string, error) { return "", errors.New("no") }
	if got := Editor(func(n string) string { return env[n] }, none); got != "micro" {
		t.Fatal(got)
	}
	if got := Editor(func(string) string { return "" }, func(n string) (string, error) {
		if n == "vi" {
			return "/usr/bin/vi", nil
		}
		return "", errors.New("no")
	}); got != "vi" {
		t.Fatal(got)
	}
}
