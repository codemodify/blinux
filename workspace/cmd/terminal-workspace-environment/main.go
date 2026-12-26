// Command terminal-workspace-environment is the Terminal Workspace: blinux's
// text desktop, in any terminal (the kernel console first). Workspaces of
// windows, tiled or floating, each window a terminald session; the F-keys
// run it (internal/screen). It starts terminal-workspace-environmentd and
// terminald when they do not answer; leaving it (Shift+F10) leaves every
// window and program running, and the next start shows the same desk.
//
//	terminal-workspace-environment
//	terminal-workspace-environment --version
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/codemodify/blinux/workspace/internal/screen"
	"github.com/codemodify/blinux/workspace/internal/wslink"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/link"
	"github.com/codemodify/terminal/termapi"
	ui "goframework.io/terminal-ui"
)

// Version is the release's date (yyyy.mm.dd), set at build.
var Version = "dev"

func main() {
	flags := flag.NewFlagSet(wsapi.Name, flag.ContinueOnError)
	version := flags.Bool("version", false, "print the version and exit")
	if err := flags.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *version {
		fmt.Println(wsapi.Name, Version)
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, wsapi.Name+":", err)
		os.Exit(1)
	}
}

func run() error {
	app := ui.New(ui.Options{Mouse: ui.MouseDrags, Title: "workspace"})
	var s *screen.Screen
	terminald, err := link.New(link.Options{Name: wsapi.Name, Version: Version,
		Sessions:  func(list []termapi.Session) { app.Do(func() { s.SetSessions(list) }) },
		Connected: func(up bool) { app.Do(func() { s.SetTerminald(up) }) },
	})
	if err != nil {
		return err
	}
	defer terminald.Close() // the sessions run on
	s = screen.New(app, screen.Options{Sessions: terminald.API})
	daemon, err := wslink.Start(wslink.Options{Name: wsapi.Name, Version: Version,
		State:     func(state wsapi.State) { app.Do(func() { s.SetState(state) }) },
		Connected: func(up bool) { app.Do(func() { s.SetConnected(up) }) },
	})
	if err != nil {
		return err
	}
	defer daemon.Close() // the desk stays
	s.SetWorkspaces(daemon.API)
	terminald.Start()
	return app.Run(s.Root())
}
