// Package status is what the Terminal Workspace's top bar shows of the
// machine: the battery, the network, the sound and a system update. It
// owns none of it: it follows system-config, which owns every setting and
// device (`system-config --json watch AREA`, a line of JSON for the area now
// and after each change), as clinux's panel shows the same facts. Where
// system-config is missing or fails, the bar shows nothing of it, and the
// watch is tried again later.
package status

import (
	"bufio"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Status is the bar's words; "" for each not known or not to show.
type Status struct {
	Battery string // "battery 87%", "battery 87% charging"
	Network string // "wifi home", "wired", "offline"
	Sound   string // "volume 40%", "muted"
	Update  string // "update ready", "updating"
}

// Words are the status's words, in the bar's order.
func (thisRef Status) Words() []string {
	var words []string
	for _, word := range []string{thisRef.Update, thisRef.Network, thisRef.Sound, thisRef.Battery} {
		if word != "" {
			words = append(words, word)
		}
	}
	return words
}

// area is what this package reads of system-config's areas.
type area struct {
	ID       string    `json:"id"`
	Sections []section `json:"sections"`
}

type section struct {
	ID      string   `json:"id"`
	Records []record `json:"records"`
}

type record struct {
	Key    string            `json:"key"`
	Title  string            `json:"title"`
	Values map[string]string `json:"values"`
}

func (thisRef area) section(id string) section {
	for _, each := range thisRef.Sections {
		if each.ID == id {
			return each
		}
	}
	return section{}
}

// watched are the areas followed, and how each sets its word.
var watched = []struct {
	what string
	set  func(*Status, area)
}{
	{"power/batteries", func(s *Status, a area) { s.Battery = Battery(a) }},
	{"network", func(s *Status, a area) { s.Network = Network(a) }},
	{"sound/outputs", func(s *Status, a area) { s.Sound = Sound(a) }},
	{"updates/system", func(s *Status, a area) { s.Update = Update(a) }},
}

// Battery is the first battery's charge: none on mains power.
func Battery(a area) string {
	records := a.section("batteries").Records
	if len(records) == 0 {
		return ""
	}
	values := records[0].Values
	level := values["level"]
	if level == "" {
		return ""
	}
	word := "battery " + strings.ToLower(level)
	if values["state"] == "charging" {
		word += " charging"
	}
	return word
}

// Network is the Wi-Fi network joined, else a cable connected, else
// offline.
func Network(a area) string {
	for _, r := range a.section("wifi").Records {
		if r.Values["state"] == "connected" {
			return "wifi " + r.Title
		}
	}
	for _, r := range a.section("links").Records {
		if r.Key != "lo" && r.Values["state"] == "connected" && r.Values["current"] != "" {
			return "wired"
		}
	}
	if len(a.Sections) == 0 {
		return ""
	}
	return "offline"
}

// Sound is the volume of the speakers sound goes to, or muted.
func Sound(a area) string {
	for _, r := range a.section("outputs").Records {
		if r.Values["default"] != "on" {
			continue
		}
		if r.Values["mute"] == "on" {
			return "muted"
		}
		if volume := r.Values["volume"]; volume != "" {
			return "volume " + volume + "%"
		}
	}
	return ""
}

// Update tells a system update ready or being made; nothing otherwise.
func Update(a area) string {
	records := a.section("system").Records
	if len(records) == 0 {
		return ""
	}
	state := records[0].Values["state"]
	switch {
	case strings.HasPrefix(state, "a new system is ready"):
		return "update ready"
	case strings.HasPrefix(state, "working"):
		return "updating"
	}
	return ""
}

// Watch follows system-config's areas with program (system-config) until
// ctx ends, telling changed the status at each change, on the watches'
// goroutines one at a time.
func Watch(ctx context.Context, program string, changed func(Status)) {
	var lock sync.Mutex
	var now Status
	for _, each := range watched {
		go func() {
			wait := time.Second
			for ctx.Err() == nil {
				heard := follow(ctx, program, each.what, func(a area) {
					lock.Lock()
					defer lock.Unlock()
					each.set(&now, a)
					changed(now)
				})
				if heard {
					wait = time.Second
				} else {
					wait = min(wait*2, 2*time.Minute) // missing or failing: later
				}
				select {
				case <-ctx.Done():
				case <-time.After(wait):
				}
			}
		}()
	}
}

// follow runs one watch until it ends; it tells whether any area came.
func follow(ctx context.Context, program, what string, heard func(area)) bool {
	cmd := exec.CommandContext(ctx, program, "--json", "watch", what)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false
	}
	if err := cmd.Start(); err != nil {
		return false
	}
	came := false
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for lines.Scan() {
		var a area
		if json.Unmarshal(lines.Bytes(), &a) == nil {
			came = true
			heard(a)
		}
	}
	cmd.Wait()
	return came
}
