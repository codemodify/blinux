package layoutfile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/codemodify/blinux/workspace/wsapi"
)

const example = `# the blinux project
name    blinux
layout  columns
zoom
window  editor
  folder  workspace
  run     vim layoutfile/layoutfile.go
window
window	logs
	float   4 3 80 20
	command journalctl --user -f "a b" 'c d' e\ f
	minimised
focus   editor
`

func TestParse(t *testing.T) {
	file, err := Parse([]byte(example))
	if err != nil {
		t.Fatal(err)
	}
	want := File{Name: "blinux", Layout: wsapi.Columns, Zoom: true, Focus: "editor", Windows: []Window{
		{Name: "editor", Folder: "workspace", Run: "vim layoutfile/layoutfile.go"},
		{},
		{Name: "logs", Floating: true, Rect: wsapi.Rect{X: 4, Y: 3, Width: 80, Height: 20}, Minimised: true,
			Command: []string{"journalctl", "--user", "-f", "a b", "c d", "e f"}},
	}}
	if !reflect.DeepEqual(file, want) {
		t.Fatalf("parsed\n%+v\nwant\n%+v", file, want)
	}
	if file.FocusIndex() != 0 {
		t.Fatalf("focus %d", file.FocusIndex())
	}
	again, err := Parse(file.Text())
	if err != nil || !reflect.DeepEqual(again, file) {
		t.Fatalf("written and read again:\n%s\n%+v %v", file.Text(), again, err)
	}
	runs := file.Runs()
	if len(runs) != 2 || runs[0] != "vim layoutfile/layoutfile.go (in workspace)" || !strings.HasPrefix(runs[1], "journalctl") {
		t.Fatalf("runs %q", runs)
	}
}

func TestParseHelpExample(t *testing.T) {
	_, example, _ := strings.Cut(Help, "Example:\n")
	file, err := Parse([]byte(example))
	if err != nil || len(file.Windows) != 3 || file.FocusIndex() != 0 {
		t.Fatalf("%+v %v", file, err)
	}
}

func TestParseErrors(t *testing.T) {
	for text, want := range map[string]string{
		"layout spiral":                  "line 1: no layout",
		"\nrun ls":                       "line 2: \"run\" comes after a window line",
		"window\nfloat 1 2 3":            "line 2: float wants",
		"window\nfloat 1 2 0 4":          "line 2: float wants",
		"window\nfloat a b c d":          "line 2: float wants",
		"window\ncommand vim 'x":         "line 2: a quote is not closed",
		"colour red":                     "line 1: unknown word",
		"window\ncommand \"open \\\"x\"": "",
	} {
		_, err := Parse([]byte(text))
		if want == "" {
			if err != nil {
				t.Errorf("%q: %v", text, err)
			}
			continue
		}
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
}

func TestSplitJoin(t *testing.T) {
	for _, words := range [][]string{{"a"}, {"a b", "c"}, {"it's", `"q"`, `back\slash`, ""}, {"#x", "tab\there"}} {
		line := Join(words)
		back, err := Split(line)
		if err != nil || !reflect.DeepEqual(back, words) {
			t.Errorf("%q → %q → %q %v", words, line, back, err)
		}
	}
	if words, _ := Split(`  go   test  ./... `); !reflect.DeepEqual(words, []string{"go", "test", "./..."}) {
		t.Fatalf("%q", words)
	}
}

func TestFolders(t *testing.T) {
	home, base := "/home/u", "/home/u/src/p"
	for _, each := range []struct{ folder, full string }{
		{"", base}, {"cmd", base + "/cmd"}, {"~", home}, {"~/notes", home + "/notes"}, {"/etc", "/etc"},
		{"../q", "/home/u/src/q"},
	} {
		if got := Folder(each.folder, base, home); got != each.full {
			t.Errorf("Folder(%q) = %q, want %q", each.folder, got, each.full)
		}
	}
	for _, each := range []struct{ full, folder string }{
		{base, ""}, {base + "/cmd", "cmd"}, {home, "~"}, {home + "/notes", "~/notes"}, {"/etc", "/etc"},
		{"/home/u/src/pq", "~/src/pq"}, {"", ""},
	} {
		if got := Relative(each.full, base, home); got != each.folder {
			t.Errorf("Relative(%q) = %q, want %q", each.full, got, each.folder)
		}
	}
}
