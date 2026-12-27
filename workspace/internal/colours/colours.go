// Package colours is the workspace's colours' file: a terminal-ui theme as
// text (ui.ParseTheme), which each screen follows (App.WatchTheme). The
// settings page writes its first lines, the choices it offers; the lines
// after "# yours" are the person's own, kept as they are.
package colours

import (
	"errors"
	"slices"
	"strings"

	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
)

// Choices are what the settings page sets. Base is ansi (the terminal's
// own colours), dark, light, or desktop: like the desktop's programs,
// goframework's desktop look (look.json, the pack's dark or light and its
// accent), which the file then lets through, writing no base; Lines the borders' (rounded, light, heavy,
// double, ascii); Accent a colour's name, with ansi only ("": the
// theme's own).
type Choices struct {
	Base, Lines, Accent string
}

// The choices offered.
var (
	Bases   = []string{"ansi", "dark", "light", "desktop"}
	Lines   = []string{"rounded", "light", "heavy", "double", "ascii"}
	Accents = []string{"cyan", "blue", "green", "yellow", "magenta", "red"}
)

// mark starts the person's own lines.
const mark = "# yours"

// desktopLine is written in place of a base line for the desktop's look:
// a comment, as the theme has no word for it.
const desktopLine = "# base = desktop (like the desktop's programs)"

// written are the roles the page writes: an accent's.
var written = []string{"base", "lines", "accent", "border-focused", "title-focused", "selection-focused",
	"control-focused", "scrollbar-thumb"}

// Read reads the choices from the file at path; a missing file is the
// defaults (ansi, rounded).
func Read(path string) (Choices, error) {
	choices := Choices{Base: "ansi", Lines: "rounded"}
	text, err := disk.ReadFile(path)
	if errors.Is(err, vfs.ErrNotExist) {
		return choices, nil
	}
	if err != nil {
		return choices, err
	}
	ours, _ := split(string(text))
	if desktop(string(text)) {
		choices.Base = "desktop"
	}
	for _, line := range ours {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "base":
			if slices.Contains(Bases, value) {
				choices.Base = value
			}
		case "lines":
			if slices.Contains(Lines, value) {
				choices.Lines = value
			}
		case "accent":
			if slices.Contains(Accents, value) {
				choices.Accent = value
			}
		}
	}
	return choices, nil
}

// Write writes the choices to the file at path, keeping the person's own
// lines. A file written by hand without the mark is kept whole after it,
// but for the lines of the roles the page writes.
func Write(path string, choices Choices) error {
	var yours []string
	text, err := disk.ReadFile(path)
	if err != nil && !errors.Is(err, vfs.ErrNotExist) {
		return err
	}
	if err == nil {
		ours, theirs := split(string(text))
		if theirs == nil { // no mark: all of it is theirs, but for our roles
			for _, line := range ours {
				key, _, _ := strings.Cut(line, "=")
				if !slices.Contains(written, strings.TrimSpace(key)) {
					theirs = append(theirs, line)
				}
			}
		}
		yours = theirs
	}
	return disk.WriteFile(path, []byte(Text(choices, yours)), vfs.Mode(0o600))
}

// Text is the file: the choices' lines, the mark, then yours.
func Text(choices Choices, yours []string) string {
	var out strings.Builder
	out.WriteString("# The Terminal Workspace's colours: a terminal-ui theme, a role a line.\n")
	out.WriteString("# Workspace ▸ Settings writes the lines down to \"" + mark + "\"; add yours after it.\n")
	if choices.Base == "desktop" {
		out.WriteString(desktopLine + "\n")
	} else {
		out.WriteString("base = " + choices.Base + "\n")
	}
	out.WriteString("lines = " + choices.Lines + "\n")
	if choices.Base == "ansi" && slices.Contains(Accents, choices.Accent) {
		accent := choices.Accent
		out.WriteString("accent = " + accent + "\n")
		out.WriteString("border-focused = " + accent + "\n")
		out.WriteString("title-focused = bold " + accent + "\n")
		out.WriteString("selection-focused = black on " + accent + "\n")
		out.WriteString("control-focused = black on " + accent + "\n")
		out.WriteString("scrollbar-thumb = " + accent + "\n")
	}
	out.WriteString(mark + "\n")
	for _, line := range yours {
		out.WriteString(line + "\n")
	}
	return out.String()
}

// desktop tells whether the page's part of the file asks for the
// desktop's look.
func desktop(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		switch strings.TrimSpace(line) {
		case mark:
			return false
		case desktopLine:
			return true
		}
	}
	return false
}

// split cuts the file's lines at the mark: the page's, and the person's
// (nil with no mark). Blank lines and comments of the page's part go.
func split(text string) (ours, theirs []string) {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == mark {
			theirs = append([]string{}, lines[i+1:]...)
			lines = lines[:i]
			break
		}
	}
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			ours = append(ours, line)
		}
	}
	return ours, theirs
}
