package pam

import (
	"strings"
	"testing"
)

// TestNoService: a service with no file in pam.d is not usable, and says
// so; nothing is asked of anybody.
func TestNoService(t *testing.T) {
	err := Usable("blinux-pam-test-no-such-service")
	if err == nil || !strings.Contains(err.Error(), "pam.d") {
		t.Fatalf("a missing service: %v", err)
	}
}
