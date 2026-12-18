package layer

import "testing"

func TestVersion(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"0.1.9"}, "0.1.9"},
		{[]string{"--distro", "d.json", "--packages", "p", "0.1.9.2"}, "0.1.9.2"},
		{[]string{"--arch-date", "2026-11-22", "--version", "0.1.7"}, "0.1.7"},
		{[]string{"--distro", "0.1.5"}, ""},
	} {
		if got := Version(c.args); got != c.want {
			t.Errorf("Version(%q) = %q, want %q", c.args, got, c.want)
		}
	}
}
