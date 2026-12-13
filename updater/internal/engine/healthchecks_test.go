package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeCheck(t *testing.T, dir, name, script string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestExtraHealthChecks(t *testing.T) {
	owner := uint32(os.Getuid())
	if err := extraHealthChecks(filepath.Join(t.TempDir(), "absent"), owner, false, time.Second); err != nil {
		t.Fatalf("a system without extra checks was rejected: %v", err)
	}
	for _, c := range []struct {
		name, script string
		mode         os.FileMode
		verifying    bool
		want         string
	}{
		{"passes", "exit 0", 0755, false, ""},
		{"told-boot", `[ "$1" = boot ]`, 0755, false, ""},
		{"told-verify", `[ "$1" = verify ]`, 0755, true, ""},
		{"reports-output", "echo no desktop; exit 3", 0755, false, "no desktop"},
		{"not-executable", "exit 0", 0644, false, "must be an executable"},
		{"writable-by-others", "exit 0", 0777, false, "must be an executable"},
		{"too-slow", "sleep 30 & wait", 0755, false, "did not finish"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCheck(t, dir, "50-check", c.script, c.mode)
			start := time.Now()
			err := extraHealthChecks(dir, owner, c.verifying, 500*time.Millisecond)
			if c.want == "" && err != nil {
				t.Fatal(err)
			}
			if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
			if time.Since(start) > 10*time.Second {
				t.Fatal("a slow check was not stopped")
			}
		})
	}
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")
	writeCheck(t, dir, "10-fails", "exit 1", 0755)
	writeCheck(t, dir, "20-later", "touch "+marker, 0755)
	if err := extraHealthChecks(dir, owner, false, time.Second); err == nil {
		t.Fatal("a failed check was accepted")
	}
	if exists(marker) {
		t.Fatal("checks continued after a failure")
	}
	if err := extraHealthChecks(dir, owner+1, false, time.Second); err == nil {
		t.Fatal("a check owned by another user was run")
	}
}
