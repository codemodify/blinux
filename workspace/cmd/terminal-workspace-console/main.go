// Command terminal-workspace-console is the Terminal Workspace on the
// graphics card, in place of the kernel's text console: started from a
// login on a text console, it takes the session's screen and mouse from
// logind and shows terminal-workspace-environment (or the command after
// --) in the Terminal's own view, with real fonts, true colour and
// pictures. The keys come from the console as typed, through the kernel's
// keymap; Alt+F-keys still change consoles. When the program ends, so does
// the console, and the text console is back. Linux only.
//
//	terminal-workspace-console [-- COMMAND [ARGUMENT...]]
package main

import (
	"fmt"
	"os"
)

// Version is the release's date (yyyy.mm.dd), set at build.
var Version = "dev"

const name = "terminal-workspace-console"

func main() {
	command, args := []string{"terminal-workspace-environment"}, os.Args[1:]
	switch {
	case len(args) == 1 && args[0] == "--version":
		fmt.Println(name, Version)
		return
	case len(args) >= 2 && args[0] == "--":
		command = args[1:]
	case len(args) > 0:
		fmt.Fprintln(os.Stderr, "usage: "+name+" [-- COMMAND [ARGUMENT...]]")
		os.Exit(2)
	}
	if err := run(command); err != nil {
		fmt.Fprintln(os.Stderr, name+":", err)
		os.Exit(1)
	}
}
