package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// healthDirectory holds extra checks supplied by a spinoff's packages, such as
// "the desktop started". blinux itself never names a desktop.
const healthDirectory = "/usr/lib/system-update/health.d"

const healthCheckTimeout = 60 * time.Second

// extraHealthChecks runs every check in name order and stops at the first
// failure. Each is called with "verify" inside the local verification VM or
// "boot" on the real machine. Anything but exit status 0 rejects the system.
func extraHealthChecks(directory string, owner uint32, verifying bool, timeout time.Duration) error {
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	mode := "boot"
	if verifying {
		mode = "verify"
	}
	for _, entry := range entries {
		path := filepath.Join(directory, entry.Name())
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0022 != 0 || stat.Uid != owner {
			return fmt.Errorf("health check %s must be an executable file that only its owner can change", entry.Name())
		}
		if err := runHealthCheck(path, mode, timeout); err != nil {
			return fmt.Errorf("health check %s: %w", entry.Name(), err)
		}
	}
	return nil
}

func runHealthCheck(path, mode string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := exec.CommandContext(ctx, path, mode)
	c.Env = []string{"PATH=/usr/local/bin:/usr/bin", "LANG=C.UTF-8"}
	// A check may start helpers. Stop the whole group at the deadline, and do not
	// wait for a helper that keeps the output open.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 2 * time.Second
	out, err := c.CombinedOutput()
	if ctx.Err() != nil {
		return fmt.Errorf("did not finish within %s", timeout)
	}
	if err != nil {
		text := strings.TrimSpace(string(out))
		if len(text) > 500 {
			text = text[len(text)-500:]
		}
		return fmt.Errorf("%w: %s", err, text)
	}
	return nil
}
