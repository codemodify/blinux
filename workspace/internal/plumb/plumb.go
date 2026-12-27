// Package plumb decides what opens a piece of text picked from a window
// (a path, a path with its line, a link), as acme's plumber does: the
// user's rules first, a line each in the workspace's plumbing file, then
// the workspace's own. A rule is a pattern (Go's regular expressions) and
// the command that opens what it matches:
//
//	# a picture: the suite's image viewer
//	\.(png|jpe?g|gif|webp)$    media-player-image-tui $file
//	# a log: from its end
//	\.log$                     less +G $file
//
// In the command, $0 is the text, $1 to $9 the pattern's groups, $file the
// path made whole (from the window's folder, ~ the home folder), $line the
// line asked for or 1, and $editor the user's editor. A rule whose command
// is "copy" only copies the text. Each word of the command is one argument:
// no shell runs it.
package plumb

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// FileName is the rules' file, in the workspace's config folder.
const FileName = "plumbing"

// Rule is a pattern and what opens what it matches.
type Rule struct {
	Pattern *regexp.Regexp
	Command []string
}

// Parse reads rules: a pattern, blanks, then the command; # starts a
// comment line.
func Parse(text string) ([]Rule, error) {
	var rules []Rule
	lines := bufio.NewScanner(strings.NewReader(text))
	for number := 1; lines.Scan(); number++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		words := strings.Fields(line)
		if len(words) < 2 {
			return nil, fmt.Errorf("line %d: a pattern, then the command that opens what it matches", number)
		}
		pattern, err := regexp.Compile(words[0])
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", number, err)
		}
		rules = append(rules, Rule{Pattern: pattern, Command: words[1:]})
	}
	return rules, nil
}

// Read reads the rules of the file at path; none when it is missing.
func Read(path string) ([]Rule, error) {
	text, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(string(text))
}

// Place is where a plumbing happens: the window's folder, the home folder,
// the user's editor, and whether a path is a folder.
type Place struct {
	Folder, Home, Editor string
	// IsFolder tells whether a path is a folder; nil asks the system.
	IsFolder func(path string) bool
}

// Plumbed is what opens a text: Command in Folder, or only a copy (Copy).
type Plumbed struct {
	Command []string
	Folder  string
	Copy    bool
	// Why names the rule: the user's line, or the workspace's own.
	Why string
}

// withLine is a path and its line, file.go:12 or file.go:12:3.
var withLine = regexp.MustCompile(`^(.+?):(\d+)(?::\d+)?$`)

// Plumb finds what opens text: the first of rules that matches, then the
// workspace's own: a link is copied (no browser here), a folder gets a
// shell in it, a file the editor, at its line. ok is false when nothing
// fits (a path that is not there).
func Plumb(text string, rules []Rule, place Place) (plumbed Plumbed, ok bool) {
	if place.IsFolder == nil {
		place.IsFolder = func(path string) bool { info, err := os.Stat(path); return err == nil && info.IsDir() }
	}
	if place.Editor == "" {
		place.Editor = "vi"
	}
	path, line := text, "1"
	if match := withLine.FindStringSubmatch(text); match != nil {
		path, line = match[1], match[2]
	}
	file := whole(path, place)
	for i, rule := range rules {
		match := rule.Pattern.FindStringSubmatch(text)
		if match == nil {
			continue
		}
		why := fmt.Sprintf("your rule %d (%s)", i+1, rule.Pattern)
		if len(rule.Command) == 1 && rule.Command[0] == "copy" {
			return Plumbed{Copy: true, Why: why}, true
		}
		command := make([]string, len(rule.Command))
		for j, word := range rule.Command {
			command[j] = expand(word, match, file, line, place.Editor)
		}
		return Plumbed{Command: command, Folder: place.Folder, Why: why}, true
	}
	switch {
	case strings.Contains(text, "://"):
		return Plumbed{Copy: true, Why: "a link: copied (no browser in the workspace)"}, true
	case place.IsFolder(file):
		return Plumbed{Folder: file, Why: "a folder: a shell in it"}, true
	}
	if _, err := os.Stat(file); err != nil {
		return Plumbed{}, false
	}
	command := strings.Fields(place.Editor) // "nvim -u x" too
	if line != "1" {
		command = append(command, "+"+line)
	}
	command = append(command, file)
	return Plumbed{Command: command, Folder: filepath.Dir(file), Why: "a file: the editor"}, true
}

// whole is a path made whole: ~ the home folder, a relative one from the
// window's folder.
func whole(path string, place Place) string {
	switch {
	case path == "~":
		return place.Home
	case strings.HasPrefix(path, "~/"):
		return filepath.Join(place.Home, path[2:])
	case filepath.IsAbs(path) || place.Folder == "":
		return filepath.Clean(path)
	}
	return filepath.Join(place.Folder, path)
}

// expand puts the match into a word of a command.
func expand(word string, match []string, file, line, editor string) string {
	word = strings.NewReplacer("$file", file, "$line", line, "$editor", editor).Replace(word)
	for i := 9; i >= 0; i-- {
		value := ""
		if i < len(match) {
			value = match[i]
		}
		word = strings.ReplaceAll(word, "$"+strconv.Itoa(i), value)
	}
	return word
}

// Editor is the user's editor: $VISUAL, $EDITOR, else the first of nano and
// vi found by look (exec.LookPath).
func Editor(getenv func(string) string, look func(string) (string, error)) string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			return value
		}
	}
	for _, name := range []string{"nano", "vi"} {
		if _, err := look(name); err == nil {
			return name
		}
	}
	return "vi"
}
