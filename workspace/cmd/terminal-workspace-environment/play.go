package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/codemodify/blinux/workspace/internal/cast"
)

// playNow plays a recording on standard output, then says it ended.
func playNow(path string, speed float64) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err = cast.Play(ctx, file, os.Stdout, cast.Options{Speed: speed}, func(width, height int) {
		fmt.Printf("\x1b[2J\x1b[H") // a clean screen, as the recording began
	})
	fmt.Print("\x1b[0m\r\n[the recording ended]\r\n")
	if ctx.Err() != nil {
		return nil
	}
	return err
}
