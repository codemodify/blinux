// A deliberately small static gate between namespace setup and application exec.
// Closing a bubblewrap block-fd releases its wait; it does not signify approval.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "sandbox init: missing command")
		os.Exit(125)
	}
	// Look the program up before reporting ready, so that starting a missing one
	// always fails instead of appearing to have started.
	program, lookErr := exec.LookPath(os.Args[1])
	status := "ready\n"
	if lookErr != nil {
		status = "missing\n"
	}
	if err := os.WriteFile("/run/system-sandbox-namespace-ready", []byte(status), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(125)
	}
	if lookErr != nil {
		fmt.Fprintln(os.Stderr, lookErr)
		os.Exit(127)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		b, err := os.ReadFile("/run/system-sandbox-start")
		if err == nil && strings.TrimSpace(string(b)) == "start" {
			break
		}
		if time.Now().After(deadline) {
			fmt.Fprintln(os.Stderr, "sandbox init: policy setup was not approved")
			os.Exit(125)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Exec(program, os.Args[1:], os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(126)
	}
}
