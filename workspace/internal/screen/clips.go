package screen

import (
	"fmt"
	"slices"
	"strings"
)

// The copies (Window ▸ Paste a copy…): what was copied from any window is
// kept, the latest first, and one picked from the list is pasted into the
// focused window and is the clipboard's again. They are kept only while the
// screen runs, never on disk: a copy may be a password.

// mostClips is how many copies are kept.
const mostClips = 30

// copied keeps a copy and puts it on the clipboard.
func (thisRef *Screen) copied(text string) {
	if text == "" {
		return
	}
	thisRef.app.Clipboard().Copy(text)
	thisRef.clips = slices.DeleteFunc(thisRef.clips, func(each string) bool { return each == text })
	thisRef.clips = slices.Insert(thisRef.clips, 0, text)
	if len(thisRef.clips) > mostClips {
		thisRef.clips = thisRef.clips[:mostClips]
	}
}

// pickClip lists the copies; the one chosen is pasted into the focused
// window.
func (thisRef *Screen) pickClip() {
	window, ok := thisRef.focused()
	if !ok || thisRef.home {
		return
	}
	if len(thisRef.clips) == 0 {
		thisRef.say("Nothing copied yet")
		return
	}
	clips := slices.Clone(thisRef.clips)
	rows := make([]choice, len(clips))
	for i, text := range clips {
		rows[i] = choice{title: clipTitle(text), detail: clipDetail(text)}
	}
	thisRef.choose("Paste a copy", "Type to find a copy", rows, func(index int) {
		text := clips[index]
		thisRef.copied(text)
		if p := thisRef.panes[window.Session]; p != nil {
			p.view.Paste(text)
		}
	})
}

// clipTitle is a copy's first line with words in it, cut short.
func clipTitle(text string) string {
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			if runes := []rune(line); len(runes) > 60 {
				return string(runes[:59]) + "…"
			}
			return line
		}
	}
	return "(blank)"
}

// clipDetail says how long a copy is.
func clipDetail(text string) string {
	if lines := strings.Count(strings.TrimRight(text, "\n"), "\n") + 1; lines > 1 {
		return fmt.Sprintf("%d lines", lines)
	}
	return fmt.Sprintf("%d characters", len([]rune(text)))
}
