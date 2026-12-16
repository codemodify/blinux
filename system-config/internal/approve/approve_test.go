package approve

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func fake() (*Approver, *[]string, *time.Time) {
	now := time.Unix(1000, 0)
	var checked []string
	a := &Approver{
		Check: func(user string, password []byte) (string, error) {
			checked = append(checked, user+":"+string(password))
			if user == "ann" && string(password) == "right" {
				return "", nil
			}
			return "The account is locked due to 3 failed logins.", errors.New("Authentication failure")
		},
		Admins: func() ([]string, error) { return []string{"root", "ann"}, nil },
		Name: func(uid int) (string, error) {
			return map[int]string{1000: "ann", 1001: "eve"}[uid], nil
		},
		Active: func(uid int) bool { return uid == 1001 },
		Start:  func(pid int) (string, error) { return "77", nil },
		Now:    func() time.Time { return now },
	}
	return a, &checked, &now
}

func answers(list ...string) (Ask, *[]string) {
	var asked []string
	return func(q string) ([]byte, bool) {
		asked = append(asked, q)
		if len(list) == 0 {
			return nil, false
		}
		a := list[0]
		list = list[1:]
		return []byte(a), true
	}, &asked
}

func TestApprove(t *testing.T) {
	a, checked, now := fake()
	change := What{Op: "apply", Area: "clock"}

	if err := a.Approve(Caller{UID: 0, PID: 1}, change, nil); err != nil {
		t.Fatal("root:", err)
	}

	// The person at the machine turns it off without a password; a change of
	// another kind is not power.
	if err := a.Approve(Caller{UID: 1001, PID: 5}, What{Op: "apply", Area: "power", Action: "off"}, nil); err != nil {
		t.Fatal("off:", err)
	}

	// An administrator gives their own password, and is not asked again for a while.
	ask, asked := answers("wrong", "right")
	if err := a.Approve(Caller{UID: 1000, PID: 9}, change, ask); err != nil {
		t.Fatal("ann:", err)
	}
	if len(*asked) != 2 || (*asked)[0] != "Password for ann" || !strings.HasPrefix((*asked)[1], "That was not right. The account is locked") {
		t.Fatalf("asked %q", *asked)
	}
	ask, asked = answers()
	if err := a.Approve(Caller{UID: 1000, PID: 9}, change, ask); err != nil || len(*asked) != 0 {
		t.Fatalf("kept: %v %q", err, *asked)
	}
	*now = now.Add(keep)
	if err := a.Approve(Caller{UID: 1000, PID: 9}, change, ask); !errors.Is(err, Denied) || len(*asked) != 1 {
		t.Fatalf("after five minutes: %v %q", err, *asked)
	}

	// Someone else needs an administrator's password; three wrong ones are enough.
	ask, asked = answers("a", "b", "c", "d")
	*checked = nil
	if err := a.Approve(Caller{UID: 1001, PID: 6}, change, ask); !errors.Is(err, Denied) {
		t.Fatal("eve:", err)
	}
	if len(*checked) != 3 || (*checked)[0] != "ann:a" || (*asked)[0] != "Password for ann" {
		t.Fatalf("checked %q, asked %q", *checked, *asked)
	}
}
