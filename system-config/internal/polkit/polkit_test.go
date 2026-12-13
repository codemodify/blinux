package polkit

import (
	"bufio"
	"net"
	"os"
	"strings"
	"testing"

	dbus "goframework.io/system-dbus"
)

func TestHelperConversation(t *testing.T) {
	for answer, want := range map[string]bool{"SUCCESS": true, "FAILURE": false} {
		ours, helper := net.Pipe()
		got := make(chan string, 1)
		go func() {
			in := bufio.NewReader(helper)
			name, _ := in.ReadString('\n')
			cookie, _ := in.ReadString('\n')
			helper.Write([]byte("PAM_TEXT_INFO hello\nPAM_PROMPT_ECHO_OFF Password: \n"))
			password, _ := in.ReadString('\n')
			got <- name + cookie + password
			helper.Write([]byte(answer + "\n"))
			helper.Close()
		}()
		right, notes, err := converse(ours, "ann", "cookie", []byte("pw"))
		if err != nil || right != want || len(notes) != 1 || notes[0] != "hello" || <-got != "ann\ncookie\npw\n" {
			t.Error(answer, right, err)
		}
	}
	ours, helper := net.Pipe()
	go func() { bufio.NewReader(helper).ReadString('\n'); helper.Close() }()
	if right, _, err := converse(ours, "ann", "cookie", nil); right || err == nil {
		t.Error("a helper that stops approves nothing")
	}
}

func TestProcessAndChoice(t *testing.T) {
	if s, err := process(os.Getpid(), os.Getuid()); err != nil || s.Kind != "unix-process" {
		t.Fatal(s, err)
	}
	id := func(uid int) identity {
		return identity{"unix-user", map[string]dbus.Variant{"uid": dbus.MakeVariant(uint32(uid))}}
	}
	if name, err := choose([]identity{id(0), id(os.Getuid())}, os.Getuid()); err != nil || name == "" || os.Getuid() != 0 && name == "root" {
		t.Fatal(name, err)
	}
	if _, err := choose(nil, 1); err == nil || !strings.Contains(err.Error(), "administrator") {
		t.Fatal(err)
	}
}
