// Package approve decides who may change the machine's settings, without polkit:
// root always; the person at the machine may make it sleep, restart or turn off; any
// other change needs an administrator's password (a member of the wheel group), which
// the interface asks for over its own connection and this checks with PAM. An
// approval holds for the same program for five minutes.
package approve

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What is the change asked for.
type What struct{ Op, Area, Action string }

// Ask puts a question to the person and gives the answer; ok is false when they give up.
type Ask func(question string) (answer []byte, ok bool)

// Caller is who asks: the user's ID and the process.
type Caller struct{ UID, PID int }

// keep is how long an approval holds for the program that obtained it.
const keep = 5 * time.Minute

// Approver keeps the approvals given. Its functions can be replaced in tests.
type Approver struct {
	Check  func(user string, password []byte) (said string, err error) // a password
	Admins func() ([]string, error)                                    // the administrators' names
	Name   func(uid int) (string, error)                               // a user's name
	Active func(uid int) bool                                          // whether the user is at the machine
	Start  func(pid int) (string, error)                               // when a process began, to tell it from a later one
	Now    func() time.Time

	mu   sync.Mutex
	kept map[string]time.Time
}

// New is an approver for this machine.
func New() *Approver {
	return &Approver{Check: check, Admins: admins, Name: name, Active: active, Start: start, Now: time.Now}
}

// Denied is the answer when nobody approved.
var Denied = errors.New("changing the machine's settings needs an administrator's approval")

// Approve says whether the caller may make the change, asking for a password if needed.
func (a *Approver) Approve(who Caller, w What, ask Ask) error {
	if who.UID == 0 {
		return nil
	}
	if power(w) && a.Active(who.UID) {
		return nil
	}
	began, err := a.Start(who.PID)
	if err != nil {
		return errors.New("the caller has ended")
	}
	key := fmt.Sprintf("%d %d %s", who.UID, who.PID, began)
	now := a.Now()
	a.mu.Lock()
	if until, ok := a.kept[key]; ok && now.Before(until) {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	self, err := a.Name(who.UID)
	if err != nil {
		return err
	}
	names, err := a.Admins()
	if err != nil {
		return err
	}
	// The person at the keyboard if they are an administrator, otherwise another one;
	// root's password is locked on most machines.
	names = slices.DeleteFunc(names, func(n string) bool { return n == "root" })
	if len(names) == 0 {
		return errors.New("no administrator can approve this")
	}
	admin := names[0]
	if slices.Contains(names, self) {
		admin = self
	}
	question := "Password for " + admin
	for range 3 {
		password, ok := ask(question)
		if !ok {
			clear(password)
			return Denied
		}
		said, err := a.Check(admin, password)
		clear(password)
		if err == nil {
			a.mu.Lock()
			if a.kept == nil {
				a.kept = map[string]time.Time{}
			}
			for k, until := range a.kept {
				if !now.Before(until) {
					delete(a.kept, k)
				}
			}
			a.kept[key] = now.Add(keep)
			a.mu.Unlock()
			return nil
		}
		// PAM's words say, for one, that too many wrong passwords locked the account.
		notes := []string{"That was not right."}
		for _, line := range strings.Split(said, "\n") {
			if line = strings.TrimSpace(line); line != "" && len(notes) < 5 {
				notes = append(notes, line)
			}
		}
		question = strings.Join(append(notes, "Password for "+admin), " ")
	}
	return Denied
}

// power is making the machine sleep, hibernate, restart or turn off.
func power(w What) bool {
	return w.Op == "apply" && w.Area == "power" && slices.Contains([]string{"sleep", "hibernate", "restart", "off"}, w.Action)
}

// admins are the members of the wheel group.
func admins() ([]string, error) {
	f, err := os.Open("/etc/group")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	in := bufio.NewScanner(f)
	for in.Scan() {
		fields := strings.Split(in.Text(), ":")
		if len(fields) == 4 && fields[0] == "wheel" {
			return strings.FieldsFunc(fields[3], func(r rune) bool { return r == ',' }), nil
		}
	}
	return nil, in.Err()
}

func name(uid int) (string, error) {
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return "", err
	}
	defer f.Close()
	in := bufio.NewScanner(f)
	for in.Scan() {
		fields := strings.Split(in.Text(), ":")
		if len(fields) > 2 && fields[2] == strconv.Itoa(uid) {
			return fields[0], nil
		}
	}
	return "", errors.New("unknown caller")
}

// active is whether the user has a session in front, at the machine's screen and
// keyboard, as logind sees it.
func active(uid int) bool {
	out, err := exec.Command("loginctl", "show-user", strconv.Itoa(uid), "--property=State", "--value").Output()
	return err == nil && strings.TrimSpace(string(out)) == "active"
}

// start is when a process began, field 22 of its stat; the name in parentheses may
// hold spaces.
func start(pid int) (string, error) {
	text, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(text[strings.LastIndexByte(string(text), ')')+1:]))
	if len(fields) < 20 {
		return "", errors.New("unreadable process information")
	}
	return fields[19], nil
}
