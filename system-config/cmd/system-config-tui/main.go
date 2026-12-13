// system-config-tui shows and changes the settings of this machine in a
// terminal window. It draws what the settings engine describes.
package main

import (
	"fmt"
	"os"

	"github.com/codemodify/baselinelinux/system-config/open"
	ui "goframework.io/terminal-ui"
)

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "Usage: system-config-tui\n\nsystem-config does the same from the command line.")
		os.Exit(2)
	}
	w := newWindow()
	service, err := open.Settings(w.askPassword)
	if err == nil {
		w.service = service
		err = w.run(ui.Options{Title: "Settings", Mouse: ui.MouseClicks})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "system-config-tui:", err)
		os.Exit(1)
	}
}
