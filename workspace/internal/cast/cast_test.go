package cast

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// TestRecordPlay: output recorded with its times, a character cut between
// two pieces kept whole, played back in the same order and waits, each
// wait no longer than the most.
func TestRecordPlay(t *testing.T) {
	clock := time.Unix(1000, 0)
	now := func() time.Time { return clock }
	var file bytes.Buffer
	recorder, err := NewRecorder(&file, 80, 24, "sh", now)
	if err != nil {
		t.Fatal(err)
	}
	recorder.Write([]byte("hello "))
	clock = clock.Add(500 * time.Millisecond)
	euro := []byte("€")
	recorder.Write(append([]byte("price 3"), euro[:1]...))
	clock = clock.Add(10 * time.Second)
	recorder.Write(append(euro[1:], '\n'))
	if err := recorder.Close(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(file.String()), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], `"version":2`) || !strings.Contains(lines[0], `"width":80`) ||
		lines[2] != `[0.5,"o","price 3"]` || lines[3] != `[10.5,"o","€\n"]` {
		t.Fatalf("recorded:\n%s", file.String())
	}
	var out bytes.Buffer
	var waits []time.Duration
	var width, height int
	err = Play(context.Background(), strings.NewReader(file.String()), &out, Options{MostIdle: 2 * time.Second,
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }},
		func(w, h int) { width, height = w, h })
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello price 3€\n" || width != 80 || height != 24 {
		t.Fatalf("played %q at %dx%d", out.String(), width, height)
	}
	if len(waits) != 2 || waits[0] != 500*time.Millisecond || waits[1] != 2*time.Second {
		t.Fatalf("waits %v", waits)
	}
	if Play(context.Background(), strings.NewReader("{}\n"), &out, Options{}, nil) == nil {
		t.Fatal("played what is not a recording")
	}
}
