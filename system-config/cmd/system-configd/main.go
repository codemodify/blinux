// system-configd is the part of system-config that runs as root. It offers a
// fixed set of changes on a socket and asks polkit about each caller.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/internal/linux"
	"github.com/codemodify/baselinelinux/system-config/internal/polkit"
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
	if os.Geteuid() != 0 {
		return errors.New("this is the machine's settings service; it runs as root")
	}
	host := linux.NewHost(stateDir)
	if len(args) == 1 && args[0] == "firewall" {
		return linux.LoadFirewall(ctx, host)
	}
	if len(args) != 0 {
		return errors.New("usage: system-configd [firewall]")
	}
	e, err := engine.New(stateDir, linux.Machine(host)...)
	if err != nil {
		return err
	}
	if err = os.Remove(rpc.Socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", rpc.Socket)
	if err != nil {
		return err
	}
	// Anyone may ask; what they may change is decided for each request.
	if err = os.Chmod(rpc.Socket, 0o666); err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { listener.Close() })
	err = rpc.Serve(listener, e, authorize)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func authorize(ctx context.Context, who peer.Peer) error {
	uid, err := strconv.Atoi(who.UID)
	if err != nil {
		return errors.New("unknown caller")
	}
	if uid == 0 {
		return nil
	}
	// Long enough to type a password.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return polkit.Check(ctx, who.PID, uid)
}
