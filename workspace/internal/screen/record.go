package screen

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/codemodify/blinux/workspace/internal/cast"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/attach"
)

// Recording a window (Window ▸ Record the window): what its program shows
// from now on goes to an asciicast file, until the same command again; a
// recording plays back in a new window (Window ▸ Play a recording…, or
// terminal-workspace-environment --play FILE in any terminal).

// tapped is a window's session with its output also going to a recording
// while there is one (terminald's stream is all "replay" to the view: its
// screen and then its output; recorded as it comes).
type tapped struct {
	*attach.Session
	recording atomic.Pointer[recording]
}

// recording is a window's recording.
type recording struct {
	recorder *cast.Recorder
	path     string
}

func (thisRef *tapped) Read(p []byte) (int, error) {
	n, err := thisRef.Session.Read(p)
	if r := thisRef.recording.Load(); r != nil && n > 0 {
		r.recorder.Write(p[:n])
	}
	return n, err
}

func (thisRef *tapped) ReadReplay(p []byte) (int, bool, error) {
	n, replay, err := thisRef.Session.ReadReplay(p)
	if r := thisRef.recording.Load(); r != nil && n > 0 {
		r.recorder.Write(p[:n])
	}
	return n, replay, err
}

// recordings counts the windows being recorded.
func (thisRef *Screen) recordings() int {
	count := 0
	for _, p := range thisRef.panes {
		if p.tap.recording.Load() != nil {
			count++
		}
	}
	return count
}

// toggleRecording starts recording the focused window, asking where, or
// ends its recording.
func (thisRef *Screen) toggleRecording() {
	window, ok := thisRef.focused()
	if !ok || thisRef.home {
		return
	}
	p := thisRef.panes[window.Session]
	if p == nil {
		return
	}
	if r := p.tap.recording.Swap(nil); r != nil {
		if err := r.recorder.Close(); err != nil {
			thisRef.say("The recording: " + err.Error())
		} else {
			thisRef.showBanner()
			thisRef.say("Recorded to " + short(r.path))
		}
		return
	}
	home, _ := homeDir()
	label := thisRef.label(window)
	name := safeName(label) + "-" + now().Format("2006-01-02-150405") + ".cast"
	thisRef.ask("Record the window", "the file", filepath.Join(home, name), "Record", func(path string) {
		if path == "" {
			return
		}
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(home, path[2:])
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			thisRef.say("Recording: " + err.Error())
			return
		}
		columns, rows := p.view.Emulator().Size()
		recorder, err := cast.NewRecorder(file, columns, rows, label, nil)
		if err != nil {
			file.Close()
			thisRef.say("Recording: " + err.Error())
			return
		}
		// it starts from the screen as it is: its text, the cursor under it
		recorder.Write([]byte("\x1b[2J\x1b[H" + strings.ReplaceAll(strings.TrimRight(screenText(p), "\n"), "\n", "\r\n")))
		if old := p.tap.recording.Swap(&recording{recorder: recorder, path: path}); old != nil {
			old.recorder.Close()
		}
		thisRef.showBanner()
	})
}

// endRecording ends a window's recording, when its window goes.
func (thisRef *Screen) endRecording(p *pane) {
	if r := p.tap.recording.Swap(nil); r != nil {
		r.recorder.Close()
	}
}

// playRecording asks for a recording and plays it in a new window, which
// stays when it ends.
func (thisRef *Screen) playRecording() {
	home, _ := homeDir()
	thisRef.ask("Play a recording", "an asciicast file (.cast)", home+string(filepath.Separator), "Play", func(path string) {
		if path == "" {
			return
		}
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(home, path[2:])
		}
		if _, err := os.Stat(path); err != nil {
			thisRef.say("Play: " + err.Error())
			return
		}
		self, err := os.Executable()
		if err != nil {
			self = wsapi.Name
		}
		thisRef.open(wsapi.Open{Command: []string{self, "--play", path}, Name: "▶ " + filepath.Base(path), Keep: true})
	})
}
