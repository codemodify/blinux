// Package pam checks a person's password through the system's PAM: the
// lock screens' way (the Terminal Workspace's, clinux's). libpam is loaded
// while the program runs (goframework's system-native-dl), so a program
// built without cgo checks passwords too, and one where libpam is missing
// says so. The password is handed to PAM and not kept.
package pam

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	dl "goframework.io/system-native-dl"
)

// What PAM asks for, and its answers, from its C header.
const (
	pamHidden = 1 // a password
	pamAsked  = 2 // something that may be seen
	pamError  = 3
	pamInfo   = 4

	pamConversation = 19
)

// conversation is struct pam_conv, message struct pam_message, reply struct pam_response.
type (
	conversation struct{ talk, data uintptr }
	message      struct {
		style int32
		text  uintptr
	}
	reply struct {
		text uintptr
		code int32
	}
)

// at is memory of C.
func at[T any](p uintptr) *T { return (*T)(*(*unsafe.Pointer)(unsafe.Pointer(&p))) }

// The conversation PAM calls back is made once: the framework keeps at most 1024 such
// callbacks for the life of a program. Each check running has its own talk, found by
// the number PAM hands back (the conversation's data): a password and a finger are
// checked at once.
var (
	talkOnce sync.Once
	pamTalk  uintptr
	talkErr  error
	calloc   uintptr

	talksMu sync.Mutex
	talks   = map[uintptr]*pamTalkState{}
	lastID  uintptr
)

// pamTalkState is one check's: the password it gives, and what PAM says.
type pamTalkState struct {
	asked []byte
	words []string
	heard func(string) // told each thing PAM says, as it says it; may be nil
}

func conversationOnce() {
	libc, err := dl.Open("libc.so.6")
	if err != nil {
		talkErr = err
		return
	}
	if calloc = libc.Symbol("calloc"); calloc == 0 {
		talkErr = errors.New("the C library has no calloc")
		return
	}
	pamTalk, talkErr = dl.NewCallback(func(a *dl.CallbackArgs) {
		n, messages, replies := int(int32(a.Ints[0])), a.Ints[1], a.Ints[2]
		a.R1 = pamConversation
		talksMu.Lock()
		t := talks[a.Ints[3]]
		talksMu.Unlock()
		if n <= 0 || n > 32 || t == nil {
			return
		}
		all := dl.Call(calloc, uintptr(n), unsafe.Sizeof(reply{})) // PAM frees it, and the texts
		if all == 0 {
			return
		}
		for i := range uintptr(n) {
			m := at[message](*at[uintptr](messages + i*unsafe.Sizeof(uintptr(0))))
			switch m.style {
			case pamHidden, pamAsked:
				text := dl.Call(calloc, uintptr(len(t.asked)+1), 1)
				if text == 0 {
					return
				}
				copy(dl.Bytes(text, len(t.asked)), t.asked)
				at[reply](all + i*unsafe.Sizeof(reply{})).text = text
			case pamError, pamInfo:
				said := strings.TrimSpace(dl.GoString(m.text))
				t.words = append(t.words, said)
				if t.heard != nil {
					t.heard(said)
				}
			}
		}
		*at[uintptr](replies) = all
		a.R1 = 0
	})
}

// Check says whether password is user's, through service, a file in
// pam.d (its auth and account lines), and what PAM had to say on the way;
// heard, when not nil, is told each thing PAM says as it says it ("Place
// your finger on the reader").
func Check(service, user string, password []byte, heard func(string)) (said string, err error) {
	pam, err := dl.Open("libpam.so.0", "libpam.so")
	if err != nil {
		return "", fmt.Errorf("passwords cannot be checked: %w", err)
	}
	call := map[string]uintptr{}
	for _, name := range []string{"pam_start", "pam_authenticate", "pam_acct_mgmt", "pam_end", "pam_strerror"} {
		if call[name] = pam.Symbol(name); call[name] == 0 {
			return "", errors.New("libpam has no " + name)
		}
	}
	if talkOnce.Do(conversationOnce); talkErr != nil {
		return "", talkErr
	}
	t := &pamTalkState{asked: password, heard: heard}
	talksMu.Lock()
	lastID++
	id := lastID
	talks[id] = t
	talksMu.Unlock()
	defer func() {
		talksMu.Lock()
		delete(talks, id)
		talksMu.Unlock()
	}()

	runtime.LockOSThread() // PAM keeps things by thread
	defer runtime.UnlockOSThread()
	conv := &conversation{talk: pamTalk, data: id}
	handle := new(uintptr)
	var pin runtime.Pinner
	defer pin.Unpin()
	name, who := dl.CString(service), dl.CString(user)
	pin.Pin(conv)
	pin.Pin(handle)
	pin.Pin(name)
	pin.Pin(who)
	ptr := func(p unsafe.Pointer) uintptr { return uintptr(p) }
	if r := int32(dl.Call(call["pam_start"], ptr(unsafe.Pointer(name)), ptr(unsafe.Pointer(who)), ptr(unsafe.Pointer(conv)), ptr(unsafe.Pointer(handle)))); r != 0 {
		return "", fmt.Errorf("%w (%d)", ErrNoStart, r)
	}
	r := int32(dl.Call(call["pam_authenticate"], *handle, 0))
	if r == 0 {
		r = int32(dl.Call(call["pam_acct_mgmt"], *handle, 0))
	}
	if r != 0 {
		err = errors.New(dl.GoString(dl.Call(call["pam_strerror"], *handle, uintptr(r))))
	}
	dl.Call(call["pam_end"], *handle, uintptr(r))
	runtime.KeepAlive(conv)
	return strings.Join(t.words, "\n"), err
}

// ErrNoStart is PAM not starting: no such service, or PAM broken.
var ErrNoStart = errors.New("PAM does not start")

// Usable tells whether passwords can be checked through service: its file
// is in pam.d and PAM starts with it (a wrong password for nobody is
// tried: an answer either way means it works). A lock that cannot be
// opened again must not be shut: ask this first.
func Usable(service string) error {
	if _, err := os.Stat("/etc/pam.d/" + service); err != nil {
		if _, err := os.Stat("/usr/lib/pam.d/" + service); err != nil {
			return fmt.Errorf("passwords cannot be checked: no %s in pam.d", service)
		}
	}
	_, err := Check(service, "nobody", []byte("x"), nil)
	if err != nil && (errors.Is(err, ErrNoStart) || strings.HasPrefix(err.Error(), "passwords cannot") || strings.HasPrefix(err.Error(), "libpam has no")) {
		return err
	}
	return nil
}
