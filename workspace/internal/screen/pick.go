package screen

import (
	"regexp"
	"slices"
	"strings"
)

// Pick from the screen (Window ▸ Pick from the screen…): the links, paths
// (with a line, file:12), and commit hashes on the focused window's screen,
// listed the latest first; the one chosen is typed at the prompt (pasted)
// and kept as a copy. As kitty's hints, without the mouse.

// pickable finds what can be picked in a line of text: links, then paths
// (~/x, /x/y, ./x, x/y.go, with :line[:column]), then hashes.
var pickable = regexp.MustCompile(`(?:https?|ftp|file)://[^\s<>"'` + "`" + `]+` +
	`|(?:~|\.{1,2})?/[\w.@%+~-]+(?:/[\w.@%+~-]+)*(?::\d+(?::\d+)?)?` +
	`|[\w.-]+/[\w.@%+~/-]*\w(?::\d+(?::\d+)?)?` +
	`|[\w.-]+\.\w{1,8}:\d+(?::\d+)?` +
	`|\b[0-9a-f]{7,40}\b`)

// pickIn is what can be picked in text, the last found first, each once.
func pickIn(text string) []string {
	var found []string
	for _, line := range strings.Split(text, "\n") {
		for _, match := range pickable.FindAllString(line, -1) {
			match = strings.TrimRight(match, ".,;:)]}")
			if len(match) < 3 || match == "/" || isNumber(match) {
				continue
			}
			found = append(found, match)
		}
	}
	slices.Reverse(found)
	seen := map[string]bool{}
	return slices.DeleteFunc(found, func(each string) bool {
		if seen[each] {
			return true
		}
		seen[each] = true
		return false
	})
}

// isNumber tells a hash that is only digits: a number, not a commit.
func isNumber(text string) bool {
	return strings.Trim(text, "0123456789") == ""
}

// screenText is the text of a window's screen, wrapped lines joined.
func screenText(p *pane) string {
	emulator := p.view.Emulator()
	_, rows := emulator.Size()
	var out strings.Builder
	for row := range rows {
		out.WriteString(emulator.Text(row))
		if !emulator.Wrapped(row) {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// pickFromScreen lists what can be picked on the focused window's screen.
func (thisRef *Screen) pickFromScreen() {
	window, ok := thisRef.focused()
	if !ok || thisRef.home {
		return
	}
	p := thisRef.panes[window.Session]
	if p == nil {
		return
	}
	found := pickIn(screenText(p))
	if len(found) == 0 {
		thisRef.say("No link, path or hash on the screen")
		return
	}
	rows := make([]choice, len(found))
	for i, each := range found {
		rows[i] = choice{title: each, detail: pickKind(each)}
	}
	thisRef.choose("Pick from the screen", "Type to narrow; Enter types it at the prompt", rows, func(index int) {
		thisRef.copied(found[index])
		if p := thisRef.panes[window.Session]; p != nil {
			p.view.Paste(found[index])
		}
	})
}

var (
	hashOnly = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	withLine = regexp.MustCompile(`:\d+(:\d+)?$`)
)

// pickKind says what a thing picked is.
func pickKind(text string) string {
	switch {
	case strings.Contains(text, "://"):
		return "link"
	case hashOnly.MatchString(text):
		return "hash"
	case withLine.MatchString(text):
		return "file and line"
	}
	return "path"
}
