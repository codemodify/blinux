//go:build !linux

package main

import "errors"

func run([]string) error { return errors.New("the console is Linux's only") }
