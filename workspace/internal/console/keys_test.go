package console

import "testing"

func TestTranslate(t *testing.T) {
	for typed, want := range map[string]string{
		"ls\r":                  "ls\r",
		"\x1b[[A":               "\x1bOP",
		"\x1b[[E\x1b[17~":       "\x1b[15~\x1b[17~", // F5, F6 as they are
		"\x1b[34~":              "\x1b[19;2~",       // Shift+F8: leave
		"a\x1b[1~b\x1b[4~":      "a\x1b[Hb\x1b[F",
		"\x1b[A\x1b[3~\x1bx":    "\x1b[A\x1b[3~\x1bx", // arrows, Delete, Alt+x as they are
		"\x1b[[":                "\x1b[[",
		"\x1b[25~\x1b[26~\x1b[": "\x1b[1;2P\x1b[1;2Q\x1b[",
	} {
		if got := string(Translate([]byte(typed))); got != want {
			t.Errorf("%q: %q, not %q", typed, got, want)
		}
	}
}
