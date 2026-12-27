package console

import "bytes"

// The kernel's console sends its own strings for some keys (its keymap's,
// as for TERM=linux), while the program in the console's view is told it
// runs in an xterm: Translate turns those strings into xterm's. The
// console's keymap gives Shift+F1 to Shift+F8 as F13 to F20, which become
// xterm's Shift+F1 to Shift+F8; Home and End become xterm's too.
var consoleKeys = []struct{ console, xterm string }{
	{"\x1b[[A", "\x1bOP"}, {"\x1b[[B", "\x1bOQ"}, {"\x1b[[C", "\x1bOR"}, {"\x1b[[D", "\x1bOS"}, {"\x1b[[E", "\x1b[15~"},
	{"\x1b[25~", "\x1b[1;2P"}, {"\x1b[26~", "\x1b[1;2Q"}, {"\x1b[28~", "\x1b[1;2R"}, {"\x1b[29~", "\x1b[1;2S"},
	{"\x1b[31~", "\x1b[15;2~"}, {"\x1b[32~", "\x1b[17;2~"}, {"\x1b[33~", "\x1b[18;2~"}, {"\x1b[34~", "\x1b[19;2~"},
	{"\x1b[1~", "\x1b[H"}, {"\x1b[4~", "\x1b[F"},
}

// Translate turns the console's key strings in typed into xterm's; the
// rest is left as it is. The kernel writes a key's string whole, so a
// string is never cut between two reads.
func Translate(typed []byte) []byte {
	if bytes.IndexByte(typed, 0x1b) < 0 {
		return typed
	}
	var out []byte
	for len(typed) > 0 {
		at := bytes.IndexByte(typed, 0x1b)
		if at < 0 {
			return append(out, typed...)
		}
		out, typed = append(out, typed[:at]...), typed[at:]
		matched := false
		for _, key := range consoleKeys {
			if bytes.HasPrefix(typed, []byte(key.console)) {
				out, typed, matched = append(out, key.xterm...), typed[len(key.console):], true
				break
			}
		}
		if !matched {
			out, typed = append(out, typed[0]), typed[1:]
		}
	}
	return out
}
