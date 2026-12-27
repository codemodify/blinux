package runner

import (
	"errors"
	"strings"
	"testing"
)

// fake is a program's runs and the keys pressed, in turn.
type fake struct {
	results []result
	keys    string
	runs    int
	out     strings.Builder
}

type result struct {
	code   int
	signal string
	err    error
}

func (thisRef *fake) options(keep, wait bool) Options {
	return Options{Command: []string{"make", "test"}, Keep: keep, Wait: wait, Out: &thisRef.out,
		Run: func([]string) (int, string, error) {
			r := thisRef.results[thisRef.runs]
			thisRef.runs++
			return r.code, r.signal, r.err
		},
		Key: func() byte {
			if thisRef.keys == "" {
				return 0
			}
			key := thisRef.keys[0]
			thisRef.keys = thisRef.keys[1:]
			return key
		}}
}

func TestRun(t *testing.T) {
	for _, each := range []struct {
		name       string
		keep, wait bool
		results    []result
		keys       string
		code, runs int
		says       []string
	}{
		{"ends well: the window goes", false, false, []result{{}}, "", 0, 1, nil},
		{"fails: told, Enter runs it again, then it ends well", false, false, []result{{code: 2}, {}}, "x\r", 0, 2, []string{"[failed: exit 2]", "failed (2)", "Enter runs it again"}},
		{"fails: q closes with its code", false, false, []result{{code: 3}}, "q", 3, 1, []string{"[failed: exit 3]"}},
		{"kept: ends well, still shown", true, false, []result{{}}, "q", 0, 1, []string{"[done: exit 0]"}},
		{"a signal", false, false, []result{{signal: "killed"}}, "q", 128, 1, []string{"[ended by a signal: killed]"}},
		{"not found", false, false, []result{{err: errors.New("no such program")}}, "\x04", 127, 1, []string{"[could not start: no such program]"}},
		{"after a restart: not run unasked", false, true, nil, "q", 0, 0, []string{"ran here before the restart"}},
		{"after a restart: Enter runs it", false, true, []result{{}}, "\r", 0, 1, []string{"ran here before the restart"}},
		{"the terminal gone", false, false, []result{{code: 1}}, "", 1, 1, nil},
	} {
		t.Run(each.name, func(t *testing.T) {
			f := &fake{results: each.results, keys: each.keys}
			options := f.options(each.keep, each.wait)
			var states []string
			options.Status = func(state, text string) { states = append(states, state+" "+text) }
			code := Run(options)
			if each.name == "fails: told, Enter runs it again, then it ends well" &&
				strings.Join(states, ",") != "working ,failed exit 2,working " {
				t.Errorf("states told: %q", states)
			}
			if code != each.code || f.runs != each.runs {
				t.Fatalf("code %d after %d runs, want %d after %d; said %q", code, f.runs, each.code, each.runs, f.out.String())
			}
			for _, want := range each.says {
				if !strings.Contains(f.out.String(), want) {
					t.Errorf("never said %q: %q", want, f.out.String())
				}
			}
		})
	}
}
