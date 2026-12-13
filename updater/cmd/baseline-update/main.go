package main

import (
	"fmt"
	"os"

	"github.com/codemodify/baselinelinux/updater/internal/engine"
)

func main() {
	if err := engine.Main(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "baseline-update:", err)
		os.Exit(1)
	}
}
