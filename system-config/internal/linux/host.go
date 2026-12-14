// Package linux provides the settings of a Linux machine with systemd, iwd,
// BlueZ, nftables and PipeWire.
package linux

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/settings"
	dbus "goframework.io/system-dbus"
)

// Host is the machine the parts read and change. Tests replace its parts.
type Host struct {
	Root  string // before every file name; "" on a real machine
	State string // the folder for the tool's own record
	// Run runs a program with input and returns what it wrote.
	Run func(ctx context.Context, input, name string, args ...string) (string, error)
	// Stream runs a program that takes minutes, its output going to out.
	Stream func(ctx context.Context, out io.Writer, name string, args ...string) error
	// Connect connects to the system bus.
	Connect func(ctx context.Context) (*dbus.Conn, error)

	mu   sync.Mutex
	conn *dbus.Conn
}

// NewHost is this machine. state holds the tool's own record.
func NewHost(state string) *Host {
	return &Host{State: state, Run: run, Stream: stream,
		Connect: func(ctx context.Context) (*dbus.Conn, error) { return dbus.ConnectSystemBus(ctx) }}
}

func environment() []string {
	env := []string{"LANG=C.UTF-8", "LC_ALL=C.UTF-8", "PATH=/usr/bin"}
	for _, name := range []string{"HOME", "USER", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "HYPRLAND_INSTANCE_SIGNATURE"} {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	return env
}

func run(ctx context.Context, input, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Env = environment()
	c.Stdin = strings.NewReader(input)
	var out, failure bytes.Buffer
	c.Stdout, c.Stderr = &out, &failure
	if err := c.Run(); err != nil {
		message := strings.TrimSpace(failure.String())
		if message == "" {
			message = strings.TrimSpace(out.String())
		}
		if message == "" || errors.Is(err, exec.ErrNotFound) {
			message = err.Error()
		}
		return "", fmt.Errorf("%s: %s", name, message)
	}
	return out.String(), nil
}

func stream(ctx context.Context, out io.Writer, name string, args ...string) error {
	c := exec.CommandContext(ctx, name, args...)
	c.Env = environment()
	tail := &lastLine{out: out}
	c.Stdout, c.Stderr = tail, tail
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %s", name, cmp.Or(tail.text(), err.Error()))
	}
	return nil
}

// lastLine passes output on and remembers the last line, which says why a
// program failed.
type lastLine struct {
	out  io.Writer
	tail []byte
}

func (l *lastLine) Write(b []byte) (int, error) {
	l.tail = append(l.tail, b...)
	if len(l.tail) > 4096 {
		l.tail = bytes.Clone(l.tail[len(l.tail)-4096:])
	}
	return l.out.Write(b)
}

func (l *lastLine) text() string {
	lines := strings.Split(strings.TrimSpace(string(l.tail)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func (h *Host) bus(ctx context.Context) (*dbus.Conn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conn != nil && h.conn.Err() == nil {
		return h.conn, nil
	}
	conn, err := h.Connect(ctx)
	if err != nil {
		return nil, fmt.Errorf("connecting to the system bus: %w", err)
	}
	h.conn = conn
	return conn, nil
}

const callTimeout = 20 * time.Second

// call calls a D-Bus method and stores its reply.
func (h *Host) call(ctx context.Context, service string, path dbus.ObjectPath, method string, args []any, results ...any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	conn, err := h.bus(ctx)
	if err != nil {
		return err
	}
	reply := conn.Object(service, path).Call(ctx, method, args...)
	if reply.Err != nil {
		return explain(reply.Err)
	}
	return reply.Store(results...)
}

func (h *Host) property(ctx context.Context, service string, path dbus.ObjectPath, name string, result any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	conn, err := h.bus(ctx)
	if err != nil {
		return err
	}
	v, err := conn.Object(service, path).GetProperty(ctx, name)
	if err != nil {
		return explain(err)
	}
	return v.Store(result)
}

func (h *Host) setProperty(ctx context.Context, service string, path dbus.ObjectPath, name string, value any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	conn, err := h.bus(ctx)
	if err != nil {
		return err
	}
	return explain(conn.Object(service, path).SetProperty(ctx, name, value))
}

// entries are the paths of what a folder holds.
func (h *Host) entries(dir string) []string {
	all, _ := os.ReadDir(h.path(dir))
	var out []string
	for _, e := range all {
		out = append(out, dir+"/"+e.Name())
	}
	return out
}

// objects is what a service's ObjectManager lists: path, interface, property.
type objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

func (h *Host) objects(ctx context.Context, service string) (objects, error) {
	var out objects
	err := h.call(ctx, service, "/", "org.freedesktop.DBus.ObjectManager.GetManagedObjects", nil, &out)
	return out, err
}

func value[T any](properties map[string]dbus.Variant, name string) T {
	var out T
	if v, ok := properties[name]; ok {
		_ = v.Store(&out)
	}
	return out
}

// explain keeps a D-Bus error's text without its technical name.
func explain(err error) error {
	var known *dbus.Error
	if errors.As(err, &known) && known.Message() != "" {
		return errors.New(known.Message())
	}
	return err
}

func (h *Host) path(name string) string { return filepath.Join("/", h.Root, name) }

func (h *Host) read(name string) string {
	b, _ := os.ReadFile(h.path(name))
	return string(b)
}

func (h *Host) exists(name string) bool { _, err := os.Stat(h.path(name)); return err == nil }

func (h *Host) write(name, content string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(h.path(name)), 0o755); err != nil {
		return err
	}
	return engine.WriteFile(h.path(name), []byte(content), mode)
}

// writeOwned writes a file that belongs to this tool as a whole. If someone else
// changed it since, replace is needed.
func (h *Host) writeOwned(name, content string, replace bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	record := filepath.Join(h.State, "files.json")
	sums := map[string]string{}
	if text, err := os.ReadFile(record); err == nil {
		if err = json.Unmarshal(text, &sums); err != nil {
			return fmt.Errorf("%s: %w", record, err)
		}
	}
	old, err := os.ReadFile(h.path(name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && sum(old) != sums[name] && string(old) != content && !replace {
		return byHand(name)
	}
	if err = h.write(name, content, 0o644); err != nil {
		return err
	}
	sums[name] = sum([]byte(content))
	text, err := json.MarshalIndent(sums, "", "  ")
	if err != nil {
		return err
	}
	return engine.WriteFile(record, append(text, '\n'), 0o600)
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func byHand(name string) error {
	return &settings.Error{Code: settings.ByHand, Message: "/" + strings.TrimPrefix(name, "/") + " was written or changed outside this tool"}
}

func single(values settings.Values, actions ...settings.Action) []settings.Record {
	return []settings.Record{{Values: values, Actions: actions}}
}

func wrongRequest(c settings.Change) error {
	return settings.Errorf("", "%s/%s can not be changed this way", c.Area, c.Section)
}
