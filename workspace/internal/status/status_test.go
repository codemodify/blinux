package status

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

func parse(t *testing.T, text string) area {
	t.Helper()
	var a area
	if err := json.Unmarshal([]byte(text), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestWords(t *testing.T) {
	for _, each := range []struct {
		of   func(area) string
		json string
		want string
	}{
		{Battery, `{"id":"power","sections":[{"id":"batteries","records":[{"key":"BAT0","values":{"level":"87%","state":"charging"}}]}]}`, "battery 87% charging"},
		{Battery, `{"id":"power","sections":[{"id":"batteries","records":[{"key":"BAT0","values":{"level":"Low","state":"discharging"}}]}]}`, "battery low"},
		{Battery, `{"id":"power","sections":[{"id":"batteries","records":[]}]}`, ""},
		{Network, `{"id":"network","sections":[{"id":"wifi","records":[{"title":"home","values":{"state":"connected"}}]},{"id":"links","records":[]}]}`, "wifi home"},
		{Network, `{"id":"network","sections":[{"id":"links","records":[{"key":"lo","values":{"state":"connected","current":"127.0.0.1/8"}},{"key":"enp1s0","values":{"state":"connected","current":"10.0.2.15/24"}}]}]}`, "wired"},
		{Network, `{"id":"network","sections":[{"id":"links","records":[{"key":"enp1s0","values":{"state":"not connected"}}]}]}`, "offline"},
		{Network, `{"id":"network","sections":null}`, ""},
		{Sound, `{"id":"sound","sections":[{"id":"outputs","records":[{"values":{"default":"off","volume":"10"}},{"values":{"default":"on","volume":"40","mute":"off"}}]}]}`, "volume 40%"},
		{Sound, `{"id":"sound","sections":[{"id":"outputs","records":[{"values":{"default":"on","volume":"40","mute":"on"}}]}]}`, "muted"},
		{Update, `{"id":"updates","sections":[{"id":"system","records":[{"values":{"state":"a new system is ready; restart to use it"}}]}]}`, "update ready"},
		{Update, `{"id":"updates","sections":[{"id":"system","records":[{"values":{"state":"working: downloading"}}]}]}`, "updating"},
		{Update, `{"id":"updates","sections":[{"id":"system","records":[{"values":{"state":"no update is waiting"}}]}]}`, ""},
	} {
		if got := each.of(parse(t, each.json)); got != each.want {
			t.Errorf("%s: %q, want %q", each.json, got, each.want)
		}
	}
	s := Status{Battery: "battery 50%", Network: "wired", Update: "update ready"}
	if got := s.Words(); !slices.Equal(got, []string{"update ready", "wired", "battery 50%"}) {
		t.Errorf("%q", got)
	}
}

// TestWatch follows a stand-in system-config: a script printing each area
// as JSON lines, then the second line a change.
func TestWatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	program := filepath.Join(t.TempDir(), "system-config")
	script := `#!/bin/sh
case "$3" in
power/batteries) echo '{"id":"power","sections":[{"id":"batteries","records":[{"values":{"level":"80%"}}]}]}'
  sleep 0.2
  echo '{"id":"power","sections":[{"id":"batteries","records":[{"values":{"level":"79%"}}]}]}' ;;
network) echo '{"id":"network","sections":[{"id":"links","records":[{"key":"e","values":{"state":"connected","current":"x"}}]}]}' ;;
*) exit 1 ;;
esac
sleep 30
`
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lock sync.Mutex
	var last Status
	Watch(ctx, program, func(s Status) { lock.Lock(); last = s; lock.Unlock() })
	deadline := time.Now().Add(10 * time.Second)
	for {
		lock.Lock()
		now := last
		lock.Unlock()
		if now.Battery == "battery 79%" && now.Network == "wired" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("followed: %+v", now)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWatchWithoutTheProgram(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	Watch(ctx, filepath.Join(t.TempDir(), "none"), func(s Status) { t.Errorf("told %+v", s) })
	<-ctx.Done()
}
