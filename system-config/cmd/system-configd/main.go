// system-configd reads and changes settings for every interface. As root it offers
// the machine's on a socket and decides itself who may change them (internal/approve). As "system-configd
// user" it offers those of the user it runs as, to that user alone.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/internal/approve"
	"github.com/codemodify/baselinelinux/system-config/internal/linux"
	"github.com/codemodify/baselinelinux/system-config/open"
	"github.com/codemodify/baselinelinux/system-config/rpc"
	"goframework.io/networking-connections/peer"
)

const stateDir = "/var/lib/system-config"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "system-configd:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if len(args) == 1 && args[0] == "user" {
		return serveUser(ctx)
	}
	if os.Geteuid() != 0 {
		return errors.New("the machine's settings service runs as root; system-configd user is yours")
	}
	host := linux.NewHost(stateDir)
	if len(args) == 1 && args[0] == "firewall" {
		return linux.LoadFirewall(ctx, host)
	}
	if len(args) != 0 {
		return errors.New("usage: system-configd [firewall | user]")
	}
	e, err := engine.New(stateDir, linux.Machine(host)...)
	if err != nil {
		return err
	}
	// Anyone may ask; what they may change is decided for each request.
	return serve(ctx, rpc.Socket, 0o666, e, authorize)
}

func serveUser(ctx context.Context) error {
	path, me := rpc.UserSocket(), os.Geteuid()
	if path == "" || me == 0 {
		return errors.New("system-configd user runs in the session of a user other than root")
	}
	// The person's well-known folders, at their first login.
	if home, err := os.UserHomeDir(); err == nil {
		config := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(config) {
			config = filepath.Join(home, ".config")
		}
		if err := linux.Folders(home, config); err != nil {
			fmt.Fprintln(os.Stderr, "system-configd: the well-known folders:", err)
		}
	}
	e, err := open.UserEngine()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return serve(ctx, path, 0o600, e, func(_ context.Context, who peer.Peer, _ rpc.Intent, _ func(string) ([]byte, bool)) error {
		if who.UID != strconv.Itoa(me) {
			return errors.New("these are another user's settings")
		}
		return nil
	})
}

func serve(ctx context.Context, path string, mode os.FileMode, e *engine.Engine, authorize rpc.Authorize) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err = os.Chmod(path, mode); err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { listener.Close() })
	err = rpc.Serve(listener, e, authorize)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

var approver = approve.New()

func authorize(ctx context.Context, who peer.Peer, w rpc.Intent, ask func(string) ([]byte, bool)) error {
	uid, err := strconv.Atoi(who.UID)
	if err != nil {
		return errors.New("unknown caller")
	}
	return approver.Approve(approve.Caller{UID: uid, PID: who.PID}, approve.What{Op: w.Op, Area: w.Area, Action: w.Action}, ask)
}
