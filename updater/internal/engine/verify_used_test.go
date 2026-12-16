package engine

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The verification disk gets only a system's used blocks; the filesystem must come
// out whole, and the room it takes must follow what it holds.
func TestCopyUsedBlocks(t *testing.T) {
	for _, tool := range []string{"mkfs.ext4", "e2image", "dumpe2fs", "e2fsck", "debugfs"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is missing")
		}
	}
	dir := t.TempDir()
	files := filepath.Join(dir, "files")
	if err := os.MkdirAll(files, 0755); err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte("system "), 100000)
	if err := os.WriteFile(filepath.Join(files, "f"), want, 0644); err != nil {
		t.Fatal(err)
	}
	dev := filepath.Join(dir, "core.img")
	if out, err := exec.Command("mkfs.ext4", "-q", "-F", "-d", files, dev, "256M").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	occupied, err := ext4Occupancy(dev)
	if err != nil || occupied <= int64(len(want)) || occupied > 64<<20 {
		t.Fatal(occupied, err)
	}
	image := filepath.Join(dir, "disk.raw")
	const offset = 1 << 20
	if err = os.WriteFile(image, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// A disk with more after the partition.
	const size = offset + (256 << 20) + (64 << 20)
	if err = os.Truncate(image, size); err != nil {
		t.Fatal(err)
	}
	tail, err := os.OpenFile(image, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tail.WriteAt([]byte("TAIL"), size-4); err != nil {
		t.Fatal(err)
	}
	tail.Close()
	if err = copyUsedBlocks(dev, image, offset); err != nil {
		t.Fatal(err)
	}
	// Read the partition back out of the disk image, and check it.
	whole, err := os.ReadFile(image)
	if err != nil {
		t.Fatal(err)
	}
	// What follows is the caller's to write again; the size stays.
	if len(whole) != size {
		t.Fatal("the disk changed size")
	}
	part := filepath.Join(dir, "part.img")
	if err = os.WriteFile(part, whole[offset:offset+(256<<20)], 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("e2fsck", "-fn", part).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	got, err := exec.Command("debugfs", "-R", "cat /f", part).Output()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("the file changed", err)
	}
}
