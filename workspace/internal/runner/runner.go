// Package runner runs a window's program for the workspace
// (terminal-workspace-environment --run): when the program fails, its
// window stays, with its last screen and a line saying how it ended, and
// Enter runs it again, so a failed app shows its error instead of
// vanishing; a window kept (a layout's command) stays when the program
// ends well too. After a restart (Wait) the program is not run again
// until Enter is pressed: a command is never run twice unasked.
package runner

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"goframework.io/terminal"
)

// Options is a run's.
type Options struct {
	// Command is the program and its arguments.
	Command []string
	// Keep keeps the window when the program ends well too.
	Keep bool
	// Wait asks before the first run: the program ran here before a
	// restart.
	Wait bool

	// Status, when set, is told what the window is doing: "working",
	// "waiting", "done", "failed" (the workspace's taskbar marks it).
	Status func(state, text string)

	// For tests; nil: the program run in this terminal, a key read from
	// it, standard output.
	Run func(command []string) (code int, signal string, err error)
	Key func() byte
	Out io.Writer
}

// Run runs the program as Options say, and returns the exit code to end
// with: the window then closes.
func Run(options Options) int {
	if len(options.Command) == 0 {
		return 2
	}
	if options.Out == nil {
		options.Out = os.Stdout
	}
	if options.Run == nil {
		options.Run = runHere
	}
	if options.Key == nil {
		options.Key = keyHere
	}
	status := func(state, text string) {
		if options.Status != nil {
			options.Status(state, text)
		}
	}
	name := strings.Join(options.Command, " ")
	say := func(format string, args ...any) { fmt.Fprintf(options.Out, format, args...) }
	again := func() bool {
		say("\x1b[2mEnter runs it again; q closes the window.\x1b[0m")
		for {
			switch options.Key() {
			case '\r', '\n':
				say("\r\n")
				return true
			case 'q', 'Q', 4, 3, 0x1b, 0: // q, Ctrl+D, Ctrl+C, Escape, the terminal gone
				say("\r\n")
				return false
			}
		}
	}
	if options.Wait {
		status("waiting", "ran before the restart: Enter runs it")
		say("\x1b]2;%s · waiting\x07\x1b[2m%s ran here before the restart.\x1b[0m\r\n", name, name)
		if !again() {
			return 0
		}
	}
	for {
		say("\x1b]2;%s\x07", name)
		status("working", "")
		code, signal, err := options.Run(options.Command)
		if err == nil && signal == "" && code == 0 && !options.Keep {
			return 0
		}
		say("%s\r\n", reset)
		switch {
		case err != nil:
			status("failed", "could not start")
		case signal != "":
			status("failed", signal)
		case code != 0:
			status("failed", fmt.Sprintf("exit %d", code))
		default:
			status("done", "")
		}
		switch {
		case err != nil:
			say("\x1b]2;%s · could not start\x07\x1b[31m[could not start: %v]\x1b[0m\r\n", name, err)
			code = 127
		case signal != "":
			say("\x1b]2;%s · %s\x07\x1b[31m[ended by a signal: %s]\x1b[0m\r\n", name, signal, signal)
			code = 128
		case code != 0:
			say("\x1b]2;%s · failed (%d)\x07\x1b[31m[failed: exit %d]\x1b[0m\r\n", name, code, code)
		default:
			say("\x1b]2;%s · done\x07\x1b[32m[done: exit 0]\x1b[0m\r\n", name)
		}
		if !again() {
			return code
		}
	}
}

// reset puts the terminal back as a program that ended badly may have left
// it: plain colours, the cursor shown, out of the other screen, no mouse
// reports, no bracketed paste, the cursor keys plain.
const reset = "\x1b[0m\x1b[?25h\x1b[?1049l\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1l\x1b>"

// runHere runs the program in this terminal, its modes put back after it.
func runHere(command []string) (int, string, error) {
	state, _ := terminal.GetState(os.Stdin)
	if state != nil {
		defer state.Restore()
	}
	// The terminal's Ctrl+C and Ctrl+\ are the program's: the runner
	// waits for it. Handled, not ignored, so the program gets them as
	// usual.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGQUIT)
	defer signal.Stop(signals)
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 0, status.Signal().String(), nil
		}
		return exit.ExitCode(), "", nil
	}
	return 0, "", err
}

// keyHere reads one key from this terminal; 0 when it is gone.
func keyHere() byte {
	state, err := terminal.MakeRaw(os.Stdin)
	if err == nil {
		defer state.Restore()
	}
	key := make([]byte, 16)
	n, err := os.Stdin.Read(key)
	if err != nil || n == 0 {
		return 0
	}
	return key[0]
}
