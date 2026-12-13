package rpc

import (
	"testing"
	"time"

	"github.com/codemodify/baselinelinux/system-config/engine"
)

// Setting the clock back must not change which change is the newest.
func TestMergeKeepsOrderWhenTheClockGoesBack(t *testing.T) {
	at := func(id, hour int) engine.Entry {
		return engine.Entry{ID: id, Time: time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC)}
	}
	var got []int
	for _, e := range merge([]engine.Entry{at(4, 5), at(3, 9), at(1, 4)}, []engine.Entry{at(-2, 6), at(-1, 3)}) {
		got = append(got, e.ID)
	}
	want := []int{-2, 4, 3, 1, -1}
	for i := range want {
		if len(got) != len(want) || got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
