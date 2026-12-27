// Package layoutfile reads and writes the Terminal Workspace's layout
// files: one workspace, its windows, where they start and what runs in
// them, as small text a person can read and write.
//
//	# the blinux project
//	name    blinux
//	layout  main
//	window  editor
//	  folder  workspace
//	  run     vim layoutfile/layoutfile.go
//	window  tests
//	  run     go test ./...
//	window  logs
//	  float   4 3 80 20
//	  command journalctl --user -f
//	focus   editor
//
// Each line is a word and its value. The workspace's: name, layout (main,
// columns, rows, grid or stacked), zoom (no value), focus (a window's name or
// number, from 1). Each window starts with "window" and its name, maybe
// none; the lines after it are its own, indented or not: folder (relative
// to the project's folder, or the home folder for a layout of the user's;
// ~ is the home folder), run (a line typed in its shell as it opens: the
// shell stays when the line ends), command (a program run in place of the
// shell, its words split as a shell splits them, single and double quotes
// and backslashes too; the window closes when it ends), float (x y width
// height: the window floats there), minimised (no value). A line starting
// with # is a note.
package layoutfile

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/codemodify/blinux/workspace/wsapi"
)

// File is a layout.
type File struct {
	// Name is the workspace's name; "" for its number.
	Name string
	// Layout tiles the windows that do not float; "" for main.
	Layout wsapi.Layout
	// Zoom shows the focused window alone.
	Zoom bool
	// Focus is the window with the keyboard: its name, or its number
	// from 1; "" for the last.
	Focus string
	// Windows are in tiling order.
	Windows []Window
}

// Window is one window of a layout.
type Window struct {
	Name string
	// Folder is where it starts: relative to the layout's base folder,
	// or absolute, or under ~; "" for the base folder.
	Folder string
	// Run is the line typed in its shell as it opens.
	Run string
	// Command is the program run in place of the shell; none for the
	// shell.
	Command []string
	// Floating places it over the tiles, at Rect.
	Floating bool
	Rect     wsapi.Rect
	// Minimised puts it on the taskbar.
	Minimised bool
}

// Parse reads a layout. An error names the line.
func Parse(text []byte) (File, error) {
	var file File
	var window *Window
	for number, line := range strings.Split(string(text), "\n") {
		fail := func(format string, args ...any) (File, error) {
			return File{}, fmt.Errorf("line %d: %s", number+1, fmt.Sprintf(format, args...))
		}
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		word, value := line, ""
		if at := strings.IndexAny(line, " \t"); at >= 0 {
			word, value = line[:at], strings.TrimSpace(line[at:])
		}
		switch word {
		case "name":
			file.Name = value
		case "layout":
			if !slices.Contains(wsapi.Layouts, wsapi.Layout(value)) {
				return fail("no layout %q (main, columns, rows, grid or stacked)", value)
			}
			file.Layout = wsapi.Layout(value)
		case "zoom":
			file.Zoom = true
		case "focus":
			file.Focus = value
		case "window":
			file.Windows = append(file.Windows, Window{Name: value})
			window = &file.Windows[len(file.Windows)-1]
		case "folder", "run", "command", "float", "minimised":
			if window == nil {
				return fail("%q comes after a window line", word)
			}
			switch word {
			case "folder":
				window.Folder = value
			case "run":
				window.Run = value
			case "command":
				words, err := Split(value)
				if err != nil {
					return fail("%v", err)
				}
				window.Command = words
			case "float":
				fields := strings.Fields(value)
				numbers := make([]int, 0, 4)
				for _, field := range fields {
					n, err := strconv.Atoi(field)
					if err != nil || n < 0 {
						break
					}
					numbers = append(numbers, n)
				}
				if len(fields) != 4 || len(numbers) != 4 || numbers[2] == 0 || numbers[3] == 0 {
					return fail("float wants x y width height, in cells")
				}
				window.Floating = true
				window.Rect = wsapi.Rect{X: numbers[0], Y: numbers[1], Width: numbers[2], Height: numbers[3]}
			case "minimised":
				window.Minimised = true
			}
		default:
			return fail("unknown word %q", word)
		}
	}
	return file, nil
}

// Text writes the layout as Parse reads it.
func (thisRef File) Text() []byte {
	var out strings.Builder
	line := func(indent, word, value string) {
		out.WriteString(indent + word)
		if value != "" {
			out.WriteString(strings.Repeat(" ", max(8-len(word), 1)) + value)
		}
		out.WriteString("\n")
	}
	out.WriteString("# A Terminal Workspace layout (terminal-workspace-environment --help-layout tells the words).\n")
	if thisRef.Name != "" {
		line("", "name", oneLine(thisRef.Name))
	}
	if thisRef.Layout != "" {
		line("", "layout", string(thisRef.Layout))
	}
	if thisRef.Zoom {
		line("", "zoom", "")
	}
	for _, window := range thisRef.Windows {
		line("", "window", oneLine(window.Name))
		if window.Folder != "" {
			line("  ", "folder", oneLine(window.Folder))
		}
		if window.Run != "" {
			line("  ", "run", oneLine(window.Run))
		}
		if len(window.Command) > 0 {
			line("  ", "command", Join(window.Command))
		}
		if window.Floating {
			r := window.Rect
			line("  ", "float", fmt.Sprintf("%d %d %d %d", r.X, r.Y, r.Width, r.Height))
		}
		if window.Minimised {
			line("  ", "minimised", "")
		}
	}
	if thisRef.Focus != "" {
		line("", "focus", oneLine(thisRef.Focus))
	}
	return []byte(out.String())
}

func oneLine(text string) string {
	return strings.TrimSpace(strings.NewReplacer("\n", " ", "\r", " ").Replace(text))
}

// Runs are what the layout starts, one line a window that starts
// something: to show before a project's file is let run.
func (thisRef File) Runs() []string {
	var runs []string
	for _, window := range thisRef.Windows {
		where := ""
		if window.Folder != "" {
			where = " (in " + window.Folder + ")"
		}
		if window.Run != "" {
			runs = append(runs, window.Run+where)
		}
		if len(window.Command) > 0 {
			runs = append(runs, Join(window.Command)+where)
		}
	}
	return runs
}

// FocusIndex is the index of the window Focus names; -1 for none.
func (thisRef File) FocusIndex() int {
	if thisRef.Focus == "" {
		return -1
	}
	for i, window := range thisRef.Windows {
		if window.Name == thisRef.Focus {
			return i
		}
	}
	if n, err := strconv.Atoi(thisRef.Focus); err == nil && n >= 1 && n <= len(thisRef.Windows) {
		return n - 1
	}
	return -1
}

// Folder is where a window starts: its folder against base, ~ the home
// folder.
func Folder(folder, base, home string) string {
	switch {
	case folder == "":
		return base
	case folder == "~":
		return home
	case strings.HasPrefix(folder, "~/"):
		return filepath.Join(home, folder[2:])
	case filepath.IsAbs(folder):
		return filepath.Clean(folder)
	}
	return filepath.Join(base, folder)
}

// Relative writes a folder for a layout whose base folder is base: under
// it as relative, under home with ~, else as it is.
func Relative(folder, base, home string) string {
	if folder == "" {
		return ""
	}
	if rel, err := filepath.Rel(base, folder); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		if rel == "." {
			return ""
		}
		return rel
	}
	if home != "" {
		if rel, err := filepath.Rel(home, folder); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			if rel == "." {
				return "~"
			}
			return "~/" + rel
		}
	}
	return folder
}

// ErrQuote is a quote left open.
var ErrQuote = errors.New("a quote is not closed")

// Split splits a command line into words as a shell does, without its
// variables or globs: spaces part words, '…' keeps all, "…" keeps all but
// \" and \\, and \ keeps the next character.
func Split(line string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		case r == '\\':
			inWord = true
			if i+1 < len(runes) {
				i++
				word.WriteRune(runes[i])
			}
		case r == '\'':
			inWord = true
			end := slices.Index(runes[i+1:], '\'')
			if end < 0 {
				return nil, ErrQuote
			}
			word.WriteString(string(runes[i+1 : i+1+end]))
			i += end + 1
		case r == '"':
			inWord = true
			closed := false
			for i++; i < len(runes); i++ {
				if runes[i] == '"' {
					closed = true
					break
				}
				if runes[i] == '\\' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
					i++
				}
				word.WriteRune(runes[i])
			}
			if !closed {
				return nil, ErrQuote
			}
		default:
			inWord = true
			word.WriteRune(r)
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

// Join writes words as Split reads them back.
func Join(words []string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		if word != "" && !strings.ContainsAny(word, " \t'\"\\\n#") {
			quoted[i] = word
			continue
		}
		quoted[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

// Help tells the words of a layout file, for --help-layout.
const Help = `A Terminal Workspace layout file: one workspace and its windows.

Each line is a word and its value; a line starting with # is a note.

The workspace:
  name NAME          its name (else its number)
  layout LAYOUT      main, columns, rows, grid or stacked (else main)
  zoom               the focused window alone, over the desk
  focus WINDOW       the window with the keyboard: its name, or its number from 1

Each window starts with "window NAME" (the name may be left out); the lines
after it are its own:
  folder FOLDER      where it starts: relative to the project's folder (or the
                     home folder, for a layout of yours); ~ is the home folder
  run LINE           typed in its shell as it opens; the shell stays after
  command PROGRAM…   run in place of the shell ('' "" and \ quote, as in a
                     shell); the window closes when it ends
  float X Y W H      floats over the tiles there, in cells
  minimised          starts on the taskbar

A project's own layout is the file .terminal-workspace in its folder. Its
run and command lines start only once you have said yes to them, and again
after each change to the file. Your own layouts are in
~/.config/terminal-workspace-environment/layouts, one NAME.layout each.

Example:

  name    blinux
  layout  main
  window  editor
    folder  workspace
    run     vim layoutfile/layoutfile.go
  window  tests
    run     go test ./...
  window  logs
    float   4 3 80 20
    command journalctl --user -f
  focus   editor
`
