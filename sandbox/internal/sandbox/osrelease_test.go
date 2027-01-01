package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// A new generation's system says what it is in /etc/os-release, as a booted Arch does.
func TestLinkOSRelease(t *testing.T) {
	root := t.TempDir()
	if err := linkOSRelease(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "etc/os-release")); err == nil {
		t.Fatal("linked to a file that is not there")
	}
	os.MkdirAll(filepath.Join(root, "usr/lib"), 0o755)
	os.WriteFile(filepath.Join(root, "usr/lib/os-release"), []byte("ID=arch\n"), 0o644)
	for range 2 { // and again, when it is there already
		if err := linkOSRelease(root); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, "etc/os-release")); err != nil || string(b) != "ID=arch\n" {
		t.Fatalf("/etc/os-release: %q, %v", b, err)
	}
}
