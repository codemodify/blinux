// Package cast records a terminal's output as an asciicast (version 2: a
// JSON header line, then a line [seconds, "o", text] for each piece of
// output), the format other players read too, and plays one back.
package cast

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
	"unicode/utf8"
)

// header is a recording's first line.
type header struct {
	Version   int    `json:"version"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Timestamp int64  `json:"timestamp,omitempty"`
	Title     string `json:"title,omitempty"`
}

// Recorder writes a recording.
type Recorder struct {
	lock  sync.Mutex
	out   *bufio.Writer
	close io.Closer
	start time.Time
	tail  []byte // the start of a character cut between two pieces
	err   error
	now   func() time.Time
}

// NewRecorder starts a recording to out, of a terminal width by height,
// titled; Close closes out when it is a Closer.
func NewRecorder(out io.Writer, width, height int, title string, now func() time.Time) (*Recorder, error) {
	if now == nil {
		now = time.Now
	}
	thisRef := &Recorder{out: bufio.NewWriter(out), start: now(), now: now}
	thisRef.close, _ = out.(io.Closer)
	line, _ := json.Marshal(header{Version: 2, Width: width, Height: height, Timestamp: thisRef.start.Unix(), Title: title})
	thisRef.out.Write(append(line, '\n'))
	return thisRef, thisRef.out.Flush()
}

// Write records a piece of output; a character cut at its end waits for
// the next piece. It never fails: the first error is Close's.
func (thisRef *Recorder) Write(p []byte) (int, error) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if thisRef.err != nil || len(p) == 0 {
		return len(p), nil
	}
	data := append(thisRef.tail, p...)
	cut := len(data)
	for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- { // a character started and not ended
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				cut = i
			}
			break
		}
	}
	thisRef.tail = append([]byte(nil), data[cut:]...)
	if cut == 0 {
		return len(p), nil
	}
	seconds := thisRef.now().Sub(thisRef.start).Seconds()
	line, _ := json.Marshal([]any{float64(int64(seconds*1e6)) / 1e6, "o", string(data[:cut])})
	if _, err := thisRef.out.Write(append(line, '\n')); err != nil {
		thisRef.err = err
	}
	return len(p), nil
}

// Close ends the recording.
func (thisRef *Recorder) Close() error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if thisRef.err == nil && len(thisRef.tail) > 0 {
		line, _ := json.Marshal([]any{thisRef.now().Sub(thisRef.start).Seconds(), "o", string(thisRef.tail)})
		thisRef.out.Write(append(line, '\n'))
	}
	err := errors.Join(thisRef.err, thisRef.out.Flush())
	if thisRef.close != nil {
		err = errors.Join(err, thisRef.close.Close())
	}
	thisRef.err = errors.New("closed")
	return err
}

// Options are a playback's.
type Options struct {
	// Speed is how much faster than recorded; 0 is 1.
	Speed float64
	// MostIdle bounds each wait between two pieces; 0 is 2 seconds.
	MostIdle time.Duration
	// Sleep waits; nil waits in time, ending with ctx.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Play writes a recording's output to out, in its time; it returns the
// recording's width and height as soon as the header is read, through
// size, when not nil.
func Play(ctx context.Context, recording io.Reader, out io.Writer, options Options, size func(width, height int)) error {
	if options.Speed <= 0 {
		options.Speed = 1
	}
	if options.MostIdle <= 0 {
		options.MostIdle = 2 * time.Second
	}
	if options.Sleep == nil {
		options.Sleep = func(ctx context.Context, d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		}
	}
	lines := bufio.NewScanner(recording)
	lines.Buffer(make([]byte, 64*1024), 16*1024*1024)
	if !lines.Scan() {
		return errors.Join(errors.New("not a recording: it is empty"), lines.Err())
	}
	var head header
	if err := json.Unmarshal(lines.Bytes(), &head); err != nil || head.Version != 2 {
		return fmt.Errorf("not an asciicast version 2 recording")
	}
	if size != nil {
		size(head.Width, head.Height)
	}
	last := 0.0
	for number := 2; lines.Scan(); number++ {
		var event []json.RawMessage
		if len(lines.Bytes()) == 0 {
			continue
		}
		if err := json.Unmarshal(lines.Bytes(), &event); err != nil || len(event) < 3 {
			return fmt.Errorf("line %d: not an event", number)
		}
		var at float64
		var kind, data string
		if json.Unmarshal(event[0], &at) != nil || json.Unmarshal(event[1], &kind) != nil || json.Unmarshal(event[2], &data) != nil {
			return fmt.Errorf("line %d: not an event", number)
		}
		if kind != "o" {
			continue
		}
		if wait := time.Duration((at - last) / options.Speed * float64(time.Second)); wait > 0 {
			if err := options.Sleep(ctx, min(wait, options.MostIdle)); err != nil {
				return err
			}
		}
		last = at
		if _, err := io.WriteString(out, data); err != nil {
			return err
		}
	}
	return lines.Err()
}
