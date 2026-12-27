// Command terminal-workspace-environment is the Terminal Workspace: blinux's
// text desktop, in any terminal (the kernel console first). Workspaces of
// windows, tiled or floating, each window a terminald session; the F-keys
// run it (internal/screen). It starts terminal-workspace-environmentd and
// terminald when they do not answer; leaving it (Shift+F8) leaves every
// window and program running, and the next start shows the same desk.
//
//	terminal-workspace-environment
//	terminal-workspace-environment --at-login on|off   # start it at each login on a text console
//	terminal-workspace-environment --help-layout                # the words of a layout file
//	terminal-workspace-environment --notify TEXT [--level L]   # from a window's program: a notice on the screen
//	terminal-workspace-environment --tile TITLE [LINE...]   # from a window's program: its tile on the home screen ('' takes it away)
//	terminal-workspace-environment --version
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/codemodify/blinux/workspace/internal/screen"
	"github.com/codemodify/blinux/workspace/internal/wslink"
	"github.com/codemodify/blinux/workspace/layoutfile"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/blinux/workspace/wsprog"
	"github.com/codemodify/terminal/link"
	"github.com/codemodify/terminal/termapi"
	ui "goframework.io/terminal-ui"
	disk "goframework.io/vfs-source-disk"
)

// Version is the release's date (yyyy.mm.dd), set at build.
var Version = "dev"

func main() {
	flags := flag.NewFlagSet(wsapi.Name, flag.ContinueOnError)
	version := flags.Bool("version", false, "print the version and exit")
	helpLayout := flags.Bool("help-layout", false, "tell the words of a layout file and exit")
	notify := flags.String("notify", "", "from a program in a workspace window: show this notice on the workspace's screen")
	level := flags.String("level", "info", "the notice's level: info, success, warning or failure")
	tile := flags.String("tile", "", "from a program in a workspace window: its tile on the home screen, this title and the arguments' lines (at most 6); an empty title takes it away")
	atLogin := flags.String("at-login", "", "on: start the workspace at each login on a text console; off: the plain shell again")
	if err := flags.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *version {
		fmt.Println(wsapi.Name, Version)
		return
	}
	if *helpLayout {
		fmt.Print(layoutfile.Help)
		return
	}
	if *notify != "" {
		ws, err := wsprog.FromEnv(wsapi.Name, Version)
		if err == nil {
			err = ws.Notify(*notify, wsapi.Level(*level))
			ws.Close()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, wsapi.Name+":", err)
			os.Exit(1)
		}
		return
	}
	tileGiven := false
	flags.Visit(func(each *flag.Flag) { tileGiven = tileGiven || each.Name == "tile" })
	if tileGiven {
		ws, err := wsprog.FromEnv(wsapi.Name, Version)
		if err == nil {
			err = ws.SetTile(*tile, flags.Args())
			ws.Close()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, wsapi.Name+":", err)
			os.Exit(1)
		}
		return
	}
	if *atLogin != "" {
		if err := setAtLogin(*atLogin); err != nil {
			fmt.Fprintln(os.Stderr, wsapi.Name+":", err)
			os.Exit(1)
		}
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
	defer terminald.Close()                           // the sessions run on
	systemConfig, _ := exec.LookPath("system-config") // the top bar's status; none without it
	s = screen.New(app, screen.Options{Sessions: terminald.API, Status: systemConfig})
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

// setAtLogin turns starting at login on or off for this user: a file in
// the workspace's config folder, which the login hook
// (/etc/profile.d/terminal-workspace-environment.sh) looks for.
func setAtLogin(value string) error {
	places, err := disk.UserPlaces(wsapi.Name)
	if err != nil {
		return err
	}
	path := filepath.Join(places.Config, "at-login")
	switch value {
	case "on":
		if err := os.MkdirAll(places.Config, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte("on\n"), 0o600); err != nil {
			return err
		}
		fmt.Println("The workspace starts at each login on a text console. Shift+F8 leaves it for the shell.")
	case "off":
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		fmt.Println("A login on a text console gives the plain shell again.")
	default:
		return fmt.Errorf("--at-login takes on or off, not %q", value)
	}
	return nil
}
