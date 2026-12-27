package colours

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	ui "goframework.io/terminal-ui"
)

func TestChoicesKeepTheirLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theme")
	if got, err := Read(path); err != nil || got != (Choices{Base: "ansi", Lines: "rounded"}) {
		t.Fatalf("no file: %+v %v", got, err)
	}
	if err := Write(path, Choices{Base: "ansi", Lines: "double", Accent: "green"}); err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(path)
	theme, err := ui.ParseTheme(text, nil)
	if err != nil {
		t.Fatalf("not a theme: %v\n%s", err, text)
	}
	if theme.Lines != ui.LineDouble || theme.BorderFocused.Foreground != ui.ANSITheme().Success.Foreground {
		t.Fatalf("the theme: lines %v, border %+v", theme.Lines, theme.BorderFocused)
	}
	// the person's own lines are kept
	os.WriteFile(path, append(text, []byte("muted = magenta\n")...), 0o600)
	if err := Write(path, Choices{Base: "dark", Lines: "ascii", Accent: "green"}); err != nil {
		t.Fatal(err)
	}
	text, _ = os.ReadFile(path)
	if !strings.HasSuffix(string(text), "# yours\nmuted = magenta\n") || strings.Contains(string(text), "accent") {
		t.Fatalf("the file:\n%s", text)
	}
	if got, _ := Read(path); got != (Choices{Base: "dark", Lines: "ascii"}) {
		t.Fatalf("read back: %+v", got)
	}
	// a file written by hand, without the mark: kept, but for the page's roles
	os.WriteFile(path, []byte("base = light\nborder-focused = red\ntext = blue\n"), 0o600)
	if got, _ := Read(path); got.Base != "light" {
		t.Fatalf("a hand-written file: %+v", got)
	}
	Write(path, Choices{Base: "ansi", Lines: "rounded"})
	text, _ = os.ReadFile(path)
	if !strings.HasSuffix(string(text), "# yours\ntext = blue\n") || strings.Contains(string(text), "red") {
		t.Fatalf("the hand-written file rewritten:\n%s", text)
	}
}
