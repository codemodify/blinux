package engine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPlannedPackagesReadsFileNames(t *testing.T) {
	got, err := plannedPackages([]string{"/c/linux-7.3.8.arch1-1-x86_64.pkg.tar.zst", "/c/ca-certificates-utils-20240618-1-any.pkg.tar.zst", "/c/vim-1:9.1-2-x86_64.pkg.tar.xz"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"linux": "7.3.8.arch1-1", "ca-certificates-utils": "20240618-1", "vim": "1:9.1-2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	for _, bad := range [][]string{{"notes.txt"}, {"a-1-x86_64.pkg.tar.zst"}, {"a-1-1-any.pkg.tar.zst", "a-2-1-any.pkg.tar.zst"}} {
		if _, err := plannedPackages(bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestCheckPlan(t *testing.T) {
	compare := func(a, b string) (int, error) { return strings.Compare(a, b), nil }
	current := map[string]string{"linux": "2", "bash": "5"}
	for _, c := range []struct {
		name             string
		rejected, plan   map[string]string
		nothing, refused bool
	}{
		{"new version", nil, map[string]string{"linux": "3", "bash": "5"}, false, false},
		{"already current", nil, map[string]string{"linux": "2", "bash": "5"}, true, true},
		{"rejected and unchanged", map[string]string{"linux": "3", "bash": "5"}, map[string]string{"linux": "3", "bash": "5"}, true, true},
		{"rejected but fixed since", map[string]string{"linux": "3", "bash": "5"}, map[string]string{"linux": "4", "bash": "5"}, false, false},
		{"downgrade", nil, map[string]string{"linux": "1", "bash": "5"}, false, true},
		{"package removed", nil, map[string]string{"linux": "2"}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := checkPlan(current, c.rejected, c.plan, compare)
			if (err != nil) != c.refused || errors.Is(err, errNothingNew) != c.nothing {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestPackageSeeds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "extra.txt")
	got, err := packageSeedsFrom("baseline", path)
	if err != nil || !reflect.DeepEqual(got, []string{"baseline"}) {
		t.Fatalf("%v %v", got, err)
	}
	if err = os.WriteFile(path, []byte("# drivers\nnvidia-open # graphics\n\nnvidia-open\nbaseline\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err = packageSeedsFrom("baseline", path); err != nil || !reflect.DeepEqual(got, []string{"baseline", "nvidia-open"}) {
		t.Fatalf("%v %v", got, err)
	}
	if err = os.WriteFile(path, []byte("--overwrite\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = packageSeedsFrom("baseline", path); err == nil {
		t.Fatal("an option was accepted as a package name")
	}
}

func TestPreviousSystem(t *testing.T) {
	s := Store{t.TempDir()}
	boot := map[string]string{"vmlinuz-linux": "x"}
	older := Deployment{Schema: Schema, ID: "older", Core: "older", Slot: "a", PhysicalHealthy: true, BootHashes: boot}
	current := Deployment{Schema: Schema, ID: "current", Core: "current", Slot: "b", PhysicalHealthy: true, BootHashes: boot}
	untried := Deployment{Schema: Schema, ID: "untried", Core: "untried", Slot: "a", Verified: true, BootHashes: boot}
	for _, d := range []Deployment{older, current, untried} {
		if err := s.put(d); err != nil {
			t.Fatal(err)
		}
	}
	got, err := previousSystem(s, State{Confirmed: "current", Fallback: "older"}, "current")
	if err != nil || got.ID != "older" {
		t.Fatalf("%v %v", got.ID, err)
	}
	for name, st := range map[string]State{
		"fresh installation":  {Confirmed: "current"},
		"update waiting":      {Confirmed: "current", Fallback: "older", Pending: "untried"},
		"not accepted":        {Confirmed: "older", Fallback: "older"},
		"previous never ran":  {Confirmed: "current", Fallback: "untried"},
		"points to itself":    {Confirmed: "current", Fallback: "current"},
		"description missing": {Confirmed: "current", Fallback: "gone"},
	} {
		if _, err := previousSystem(s, st, "current"); err == nil {
			t.Errorf("%s: went back", name)
		}
	}
}

func TestTrialFallback(t *testing.T) {
	for _, c := range []struct {
		entry, want string
		bad         bool
	}{
		{"baseline-current.conf", "", false},
		{"baseline-older.conf", "older", false},
		{"arch.conf", "", true},
		{"baseline-../x.conf", "", true},
	} {
		got, err := trialFallback(c.entry, "current")
		if got != c.want || (err != nil) != c.bad {
			t.Errorf("%s: %q %v", c.entry, got, err)
		}
	}
}

func TestCredentialsStayOutOfTheSlot(t *testing.T) {
	root := t.TempDir()
	etc := filepath.Join(root, "etc")
	if err := os.MkdirAll(etc, 0755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"shadow":  "root:!:1::::::\nuser:$y$secret:1:0:99999:7:::\n",
		"gshadow": "wheel:$6$secret::user\n",
		"shadow-": "user:$y$older-secret:1::::::\n",
	} {
		if err := os.WriteFile(filepath.Join(etc, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeCredentials(root); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(etc)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(etc, e.Name()))
		if strings.Contains(string(b), "secret") {
			t.Fatalf("%s still holds a password hash", e.Name())
		}
	}
	shadow := filepath.Join(etc, "shadow")
	if err := setCredential(shadow, "user", "$y$new"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(shadow)
	if string(b) != "root:!*:1::::::\nuser:$y$new:1:0:99999:7:::\n" {
		t.Fatalf("got %q", b)
	}
	info, _ := os.Stat(shadow)
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if err := setCredential(shadow, "user", "x:y"); err == nil {
		t.Fatal("accepted a hash that breaks the record")
	}
}
