//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/codemodify/blinux/display/kms"
	"github.com/codemodify/blinux/display/mouse"
	"github.com/codemodify/blinux/display/seat"
	"github.com/codemodify/blinux/workspace/internal/console"
	"github.com/codemodify/blinux/workspace/internal/settingsfile"
	"github.com/codemodify/blinux/workspace/wsapi"
	ui "goframework.io/desktop-ui"
	terminalview "goframework.io/desktop-ui-terminal"
	"goframework.io/desktop-ui/platform"
	"goframework.io/desktop-ui/style"
	paint2d "goframework.io/graphics-paint2d"
	"goframework.io/terminal"
	pty "goframework.io/terminal-pty"
	disk "goframework.io/vfs-source-disk"
)

// session is the program's pseudo-terminal, as the view takes it.
type session struct{ *pty.PTY }

func (thisRef session) Resize(columns, rows int) error {
	return thisRef.PTY.Resize(pty.Size{Columns: columns, Rows: rows})
}

// The console's keyboard modes (linux/kd.h): the kernel's keymap turning
// keys into UTF-8, as on a text console.
const (
	kdSetKeyboardMode = 0x4b45
	keyboardUnicode   = 3
)

var virtualConsole = regexp.MustCompile(`^/dev/tty[0-9]+$`)

func run(command []string) error {
	tty := os.Stdin
	if path, _ := os.Readlink("/proc/self/fd/0"); !virtualConsole.MatchString(path) {
		return errors.New("start it on a text console (Ctrl+Alt+F2 and log in); it takes that console's screen")
	}
	if _, err := exec.LookPath(command[0]); err != nil {
		return err
	}
	place, err := seat.Open()
	if err != nil {
		return fmt.Errorf("take this console's screen from logind: %w", err)
	}
	defer place.Close() // the text console is back, however this ends
	// logind silenced the console's keys for the graphics; they are ours,
	// through the kernel's keymap, as typed on a text console.
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, tty.Fd(), kdSetKeyboardMode, keyboardUnicode); errno != 0 {
		return fmt.Errorf("read the console's keys: %w", errno)
	}
	card, screen, major, minor, active, err := openCard(place)
	if err != nil {
		return err
	}
	output, err := console.NewOutput(card, screen, active)
	if err != nil {
		return err
	}
	defer output.Close()
	system := console.NewSystem(output)
	platform.Register(system)

	app := ui.New(ui.Options{Backend: console.Name, Scale: 1, Look: style.DarkLook(), DisableLookWatch: true})
	width, height := output.Size()
	window, err := app.NewWindow(platform.WindowOptions{Title: name, Width: width, Height: height})
	if err != nil {
		return err
	}
	surface := system.Window()
	if surface == nil {
		return errors.New("the window is not on the screen")
	}

	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = append(terminalview.Env(os.Environ()), "TERMINAL_WORKSPACE_CONSOLE=1")
	program, err := pty.Start(cmd, pty.Size{Columns: 80, Rows: 24})
	if err != nil {
		return err
	}
	defer program.Close()
	view := terminalview.New(session{program})
	view.SetFont("", fontSize(height, 0))
	// The text's size follows the workspace's settings (Console text).
	if places, err := disk.UserPlaces(wsapi.Name); err == nil {
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		size := 0
		settingsfile.Follow(ctx, places.Config, func(settings wsapi.Settings) {
			app.Post(func() {
				if settings.ConsoleTextSize != size {
					size = settings.ConsoleTextSize
					view.SetFont("", fontSize(height, size))
				}
			})
		}, func(string, ...any) {})
	}
	ended := make(chan struct{})
	view.OnExit(func(int, error) { close(ended); app.Quit() })
	window.SetContent(view)
	window.RequestFocus(view)

	state, err := terminal.MakeRaw(tty)
	if err != nil {
		return err
	}
	defer state.Restore()
	go func() { // the keys, as the kernel's keymap gives them
		buffer := make([]byte, 4096)
		for {
			n, err := tty.Read(buffer)
			if err != nil {
				return
			}
			typed := slices.Clone(buffer[:n])
			app.Post(func() { output.Hide(); view.SendInput(console.Translate(typed)) })
		}
	}()

	pointer := &pointing{output: output, surface: surface, width: width, height: height}
	mice, err := mouse.Open(place)
	if err != nil {
		fmt.Fprintln(os.Stderr, name+": no pointer:", err)
	} else {
		fmt.Fprintln(os.Stderr, name+": pointing with", strings.Join(mice.Names(), ", "))
		defer mice.Close()
		go func() {
			for event := range mice.Events {
				app.Post(func() { pointer.handle(event) })
			}
		}()
	}

	go func() { // another console in front, and back
		for event := range place.Events {
			app.Post(func() {
				switch {
				case event.Major == major && event.Minor == minor:
					if event.File != nil {
						event.File.Close() // the same open card as before
						output.Resume()
					} else {
						output.Pause()
					}
				case mice != nil && mice.Has(event.Major, event.Minor):
					mice.Lent(event.Major, event.Minor, event.File)
				case event.File != nil:
					event.File.Close()
				}
			})
		}
	}()
	go func() {
		for range place.Asks { // locking and sleep are the workspace's to come
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	go func() {
		select {
		case <-stop:
		case err := <-output.Broken:
			fmt.Fprintln(os.Stderr, name+": the graphics card is gone:", err)
		case <-ended:
			return
		}
		app.Post(app.Quit)
	}()
	err = app.Run()
	program.Kill()
	return err
}

// fontSize is the cells' size: the one chosen (Console text), else for a
// screen this many pixels high, about 45 rows, never smaller than a text
// console's.
func fontSize(height, chosen int) float32 {
	if chosen > 0 {
		return float32(chosen)
	}
	return float32(max(16, height/45))
}

// openCard takes the graphics card with a screen connected, and that
// screen.
func openCard(place *seat.Seat) (*kms.Card, *kms.Screen, uint32, uint32, bool, error) {
	paths, _ := filepath.Glob("/dev/dri/card*")
	reason := errors.New("this machine has no graphics card with a screen")
	for _, path := range paths {
		file, active, err := place.Take(path)
		if err != nil {
			reason = err
			continue
		}
		major, minor, _ := seat.Number(path)
		card, err := kms.Open(file)
		if err == nil {
			var screens []*kms.Screen
			if screens, err = card.Screens(nil); err == nil && len(screens) > 0 {
				screen := screens[0]
				screen.Use(screen.Preferred)
				return card, screen, major, minor, active, nil
			}
		}
		if err != nil {
			reason = fmt.Errorf("%s: %w", path, err)
		}
		file.Close()
		place.Return(major, minor)
	}
	return nil, nil, 0, 0, false, reason
}

// pointing turns the mice's reports into the pointer on the screen and the
// window's mouse events.
type pointing struct {
	output        *console.Output
	surface       *console.Surface
	width, height int
	x, y          float64
}

func (thisRef *pointing) handle(event mouse.Event) {
	if event.Absolute {
		thisRef.x, thisRef.y = event.X*float64(thisRef.width-1), event.Y*float64(thisRef.height-1)
	} else {
		thisRef.x = min(max(thisRef.x+event.DX, 0), float64(thisRef.width-1))
		thisRef.y = min(max(thisRef.y+event.DY, 0), float64(thisRef.height-1))
	}
	at := paint2d.Pt(float32(thisRef.x), float32(thisRef.y))
	switch {
	case event.Button != 0:
		kind := platform.EventMouseUp
		if event.Pressed {
			kind = platform.EventMouseDown
		}
		button := map[int]platform.MouseButton{1: platform.ButtonLeft, 2: platform.ButtonMiddle, 3: platform.ButtonRight}[event.Button]
		thisRef.surface.Inject(platform.Event{Kind: kind, Pos: at, Button: button})
	case event.Wheel != 0:
		thisRef.surface.Inject(platform.Event{Kind: platform.EventScroll, Pos: at, Scroll: paint2d.Pt(0, float32(-event.Wheel))})
	default:
		thisRef.surface.Inject(platform.Event{Kind: platform.EventMouseMove, Pos: at})
	}
	thisRef.output.Point(int(thisRef.x), int(thisRef.y))
}
