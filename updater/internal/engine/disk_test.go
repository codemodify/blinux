package engine

import (
	"strings"
	"testing"
)

func TestMemoryIsRoundedUp(t *testing.T) {
	got, err := parseMemory("MemTotal:       16123456 kB\nMemFree: 1 kB\n")
	if err != nil || got != 16<<30 {
		t.Fatal(got, err)
	}
	if _, err = parseMemory("nothing"); err == nil {
		t.Fatal("made up a size")
	}
}

func TestLayoutNames(t *testing.T) {
	for _, bad := range []string{"", "a b", `de"`, "../x", "x\n"} {
		if err := storeLayout("/dev/null", bad); err == nil || !strings.Contains(err.Error(), "invalid keyboard") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
