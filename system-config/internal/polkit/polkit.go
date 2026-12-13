// Package polkit asks the system's policy service whether a caller may change
// settings, and on the caller's side answers its question for a password.
package polkit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"sync"

	dbus "goframework.io/system-dbus"
)

// Action is what policy/org.baselinelinux.system-config.policy describes.
const Action = "org.baselinelinux.system-config.change"

const (
	service   = "org.freedesktop.PolicyKit1"
	authority = dbus.ObjectPath("/org/freedesktop/PolicyKit1/Authority")
	methods   = service + ".Authority."
)

type subject struct {
	Kind    string
	Details map[string]dbus.Variant
}

// process names a process to the policy service. Its start time tells it from a
// later process with the same ID.
func process(pid, uid int) (subject, error) {
	text, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return subject{}, errors.New("the caller has ended")
	}
	// The name in parentheses may hold spaces; the start time is field 22.
	fields := strings.Fields(string(text[strings.LastIndexByte(string(text), ')')+1:]))
	if len(fields) < 20 {
		return subject{}, errors.New("unreadable process information")
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return subject{}, err
	}
	return subject{"unix-process", map[string]dbus.Variant{
		"pid": dbus.MakeVariant(uint32(pid)), "start-time": dbus.MakeVariant(start), "uid": dbus.MakeVariant(int32(uid))}}, nil
}

type result struct {
	Authorized bool
	Challenge  bool
	Details    map[string]string
}

// Check asks whether the process pid of the user uid may change settings. The
// person may be asked for a password meanwhile.
func Check(ctx context.Context, pid, uid int) error {
	who, err := process(pid, uid)
	if err != nil {
		return err
	}
	conn, err := dbus.ConnectSystemBus(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var answer result
	const allowInteraction = uint32(1)
	err = conn.Object(service, authority).Call(ctx, methods+"CheckAuthorization",
		who, Action, map[string]string{}, allowInteraction, "").Store(&answer)
	if err != nil {
		return fmt.Errorf("asking for permission: %w", err)
	}
	if !answer.Authorized {
		return errors.New("changing the machine's settings needs an administrator's approval")
	}
	return nil
}

// Ask shows a question and returns the answer; ok is false when the person gives up.
type Ask func(ctx context.Context, question string) (answer []byte, ok bool)

type identity struct {
	Kind    string
	Details map[string]dbus.Variant
}

// Agent answers the policy service's questions for this process, so that a
// terminal program asks for the password in its own way.
type Agent struct {
	conn *dbus.Conn
	self subject
	ask  Ask

	mu     sync.Mutex
	cancel map[string]context.CancelFunc // by cookie
}

const agentPath = dbus.ObjectPath("/org/baselinelinux/systemconfig/agent")

// Register starts answering. Close ends it.
func Register(ctx context.Context, ask Ask) (*Agent, error) {
	self, err := process(os.Getpid(), os.Getuid())
	if err != nil {
		return nil, err
	}
	conn, err := dbus.ConnectSystemBus(ctx)
	if err != nil {
		return nil, err
	}
	a := &Agent{conn: conn, self: self, ask: ask, cancel: map[string]context.CancelFunc{}}
	err = conn.Export(agentPath, dbus.Interface{Name: service + ".AuthenticationAgent", Methods: map[string]any{
		"BeginAuthentication": a.begin, "CancelAuthentication": a.end}})
	if err == nil {
		err = conn.Object(service, authority).Call(ctx, methods+"RegisterAuthenticationAgent", self, "C.UTF-8", string(agentPath)).Err
	}
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("preparing to ask for a password: %w", err)
	}
	return a, nil
}

func (a *Agent) Close() error { return a.conn.Close() }

func (a *Agent) end(cookie string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cancel := a.cancel[cookie]; cancel != nil {
		cancel()
	}
}

func (a *Agent) begin(ctx context.Context, message *dbus.Message, action, text, icon string, details map[string]string, cookie string, identities []identity) error {
	// Only the policy service may have a password asked for.
	owner, err := a.conn.GetNameOwner(ctx, service)
	if err != nil || message.Sender != owner {
		return errors.New("not the policy service")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.mu.Lock()
	a.cancel[cookie] = cancel
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.cancel, cookie); a.mu.Unlock() }()
	name, err := choose(identities, os.Getuid())
	if err != nil {
		return err
	}
	question := "Password for " + name
	for range 3 {
		password, ok := a.ask(ctx, question)
		if !ok || ctx.Err() != nil {
			clear(password)
			return &dbus.Error{Name: service + ".Error.Cancelled", Body: []any{"cancelled"}}
		}
		right, notes, err := verify(ctx, name, cookie, password)
		clear(password)
		if err != nil || right {
			return err
		}
		// The notes say, for one, that too many wrong passwords locked the account.
		question = strings.Join(append(append([]string{"That was not right."}, notes...), "Password for "+name), " ")
	}
	return nil // the policy service sees that nobody authenticated
}

// choose prefers the person at the keyboard, then any other administrator.
func choose(identities []identity, self int) (string, error) {
	var ids []int
	for _, i := range identities {
		var uid uint32
		if v, ok := i.Details["uid"]; ok && i.Kind == "unix-user" && v.Store(&uid) == nil {
			ids = append(ids, int(uid))
		}
	}
	slices.SortFunc(ids, func(x, y int) int {
		rank := func(uid int) int {
			switch uid {
			case self:
				return 0
			case 0: // root's password is locked on most machines
				return 2
			}
			return 1
		}
		return rank(x) - rank(y)
	})
	if len(ids) == 0 {
		return "", errors.New("no administrator can approve this")
	}
	u, err := user.LookupId(strconv.Itoa(ids[0]))
	if err != nil {
		return "", err
	}
	return u.Username, nil
}

// helperSocket is polkit's own program that checks passwords as root.
var helperSocket = "/run/polkit/agent-helper.socket"

// verify hands the password to polkit's helper, which tells the policy service.
func verify(ctx context.Context, name, cookie string, password []byte) (right bool, notes []string, err error) {
	var dialer net.Dialer
	c, err := dialer.DialContext(ctx, "unix", helperSocket)
	if err != nil {
		return false, notes, fmt.Errorf("polkit's password helper does not answer: %w", err)
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	return converse(c, name, cookie, password)
}

// converse speaks the helper's protocol, lines of text.
func converse(c io.ReadWriter, name, cookie string, password []byte) (right bool, notes []string, err error) {
	if _, err := fmt.Fprintf(c, "%s\n%s\n", name, cookie); err != nil {
		return false, notes, err
	}
	in := bufio.NewScanner(c)
	for in.Scan() {
		kind, text, _ := strings.Cut(in.Text(), " ")
		switch kind {
		case "PAM_PROMPT_ECHO_OFF", "PAM_PROMPT_ECHO_ON":
			line := append(slices.Clone(password), '\n')
			_, err := c.Write(line)
			clear(line)
			if err != nil {
				return false, notes, err
			}
		case "PAM_ERROR_MSG", "PAM_TEXT_INFO":
			if text = strings.TrimSpace(text); text != "" && len(notes) < 5 {
				notes = append(notes, text)
			}
		case "SUCCESS":
			return true, notes, nil
		case "FAILURE":
			return false, notes, nil
		}
	}
	if err := in.Err(); err != nil {
		return false, notes, err
	}
	return false, notes, errors.New("polkit's password helper stopped")
}
