// baseline-install-tui asks what baseline-install needs to know, and runs it.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/codemodify/baselinelinux/installer/install"
	ui "goframework.io/terminal-ui"
)

func main() {
	err := errors.New("run the installer as root")
	if os.Geteuid() == 0 {
		w := &window{machine: install.Live{}, distro: install.ReadDistro(install.DistroFile)}
		err = w.run(ui.Options{Title: "Install " + w.distro.Name, Mouse: ui.MouseClicks})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "baseline-install-tui:", err)
		os.Exit(1)
	}
}
