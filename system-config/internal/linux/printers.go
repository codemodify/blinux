package linux

import (
	"cmp"
	"context"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

// printers are those CUPS prints on. They are used without a driver, over IPP, which
// printers speak since about 2012, on the network and on USB.
type printers struct {
	h     *Host
	found *foundPrinters
}

// foundPrinters is the answer to the last search.
type foundPrinters struct {
	mu  sync.Mutex
	all []foundPrinter
}

type foundPrinter struct{ address, name, model string }

func (printers) About() Area {
	return Area{ID: "printers", Title: "Printers", Help: "Printers on the network and on USB"}
}

type printer struct{ name, title, address, state, reason string }

// list parses lpstat, and returns the printers, the usual one and the waiting jobs.
func (p printers) list(ctx context.Context) (all []printer, usual string, jobs map[string]int, err error) {
	jobs = map[string]int{}
	out, err := p.h.Run(ctx, "", "lpstat", "-d", "-v", "-l", "-p", "-o")
	if err != nil {
		if strings.Contains(err.Error(), "No destinations") {
			return nil, "", jobs, nil
		}
		return nil, "", nil, err
	}
	address := map[string]string{}
	var now *printer
	first := false // whether this line follows a printer's own
	for _, line := range strings.Split(out, "\n") {
		after := first
		first = false
		if text, ok := strings.CutPrefix(line, "system default destination: "); ok {
			usual = strings.TrimSpace(text)
		} else if text, ok := strings.CutPrefix(line, "device for "); ok {
			name, uri, _ := strings.Cut(text, ": ")
			address[name] = uri
		} else if text, ok := strings.CutPrefix(line, "printer "); ok {
			name, text, _ := strings.Cut(text, " ")
			state := "ready"
			switch {
			case strings.HasPrefix(text, "now printing"):
				state = "printing"
			case strings.HasPrefix(text, "disabled"):
				state = "stopped"
			}
			all = append(all, printer{name: name, title: name, state: state})
			now, first = &all[len(all)-1], true
		} else if strings.HasPrefix(line, "\t") && now != nil {
			text = strings.TrimSpace(line)
			if about, ok := strings.CutPrefix(text, "Description:"); ok {
				now.title = cmp.Or(strings.TrimSpace(about), now.name)
			} else if after && text != "Printing." && text != "reason unknown" && !strings.HasSuffix(text, ":") {
				now.reason = strings.TrimSuffix(text, ".") // what it waits for
			}
		} else if job, _, ok := strings.Cut(line, " "); ok {
			if i := strings.LastIndexByte(job, '-'); i > 0 {
				jobs[job[:i]]++
			}
		}
	}
	for i := range all {
		all[i].address = address[all[i].name]
	}
	return all, usual, jobs, nil
}

func (p printers) Read(ctx context.Context) ([]Section, error) {
	all, usual, jobs, err := p.list(ctx)
	if err != nil {
		return nil, err
	}
	s := Section{ID: "printers", Title: "Printers", List: true, Fields: []Field{
		fact("state", "State"), fact("jobs", "Waiting to print"), fact("address", "Address")},
		Actions: []Action{
			{ID: "search", Title: "Search for printers", Help: "Takes 10 seconds"},
			{ID: "add", Title: "Add by address", Fields: []Field{
				{ID: "title", Title: "Name", Kind: Text, Required: true},
				{ID: "address", Title: "Address", Help: "The printer's name or number on the network, such as 192.168.1.20", Kind: Text, Required: true}}}}}
	have := map[string]bool{}
	for _, one := range all {
		have[one.address] = true
		r := Record{Key: one.name, Title: one.title, Values: Values{"state": one.state, "jobs": "", "address": one.address}}
		if one.reason != "" {
			r.Values["state"] += ": " + one.reason
		}
		if one.name == usual {
			r.Values["state"] += ", the usual one"
		} else {
			r.Actions = append(r.Actions, Action{ID: "default", Title: "Use as the usual one"})
		}
		if one.state == "stopped" {
			r.Actions = append(r.Actions, Action{ID: "resume", Title: "Print again"})
		}
		if n := jobs[one.name]; n > 0 {
			r.Values["jobs"] = strconv.Itoa(n)
			r.Actions = append(r.Actions, Action{ID: "cancel", Title: "Cancel what waits", Confirm: "Cancel everything that waits for " + one.title + "?"})
		}
		r.Actions = append(r.Actions, Action{ID: "test", Title: "Print a test page"}, Action{ID: "remove", Title: "Remove"})
		s.Records = append(s.Records, r)
	}
	rules, err := firewall{p.h}.rules()
	if err != nil {
		return nil, err
	}
	out := []Section{s}
	found := Section{ID: "found", Title: "Found", List: true, Fields: []Field{fact("model", "Model")}}
	p.found.mu.Lock()
	for _, f := range p.found.all {
		if !have[f.address] {
			found.Records = append(found.Records, Record{Key: f.address, Title: f.name, Values: Values{"model": f.model}, Actions: []Action{{ID: "add", Title: "Add"}}})
		}
	}
	p.found.mu.Unlock()
	if len(found.Records) > 0 {
		out = append(out, found)
	}
	return append(out, Section{ID: "network", Title: "On the network", Export: true, Fields: []Field{{ID: "find", Title: "Find printers on this network",
		Help: "Listens to what devices nearby say about themselves, and lets the firewall pass that. Not needed for USB", Kind: Switch}},
		Records: single(Values{"find": SwitchValue(rules.Discovery)})}), nil
}

var notInName = regexp.MustCompile(`[^A-Za-z0-9]+`)

// free is a name for CUPS that no printer has yet.
func free(title string, all []printer) string {
	base := strings.Trim(notInName.ReplaceAllString(title, "_"), "_")
	base = cmp.Or(base[:min(len(base), 60)], "Printer")
	name := base
	for n := 2; slices.ContainsFunc(all, func(one printer) bool { return strings.EqualFold(one.name, name) }); n++ {
		name = base + "_" + strconv.Itoa(n)
	}
	return name
}

var validPrinter = regexp.MustCompile(`^ipps?://[^/\s]+(/\S*)?$`)

// printerAddress completes what a person types.
func printerAddress(s string) (string, error) {
	if !strings.Contains(s, "://") {
		if strings.Count(s, ":") > 1 && !strings.HasPrefix(s, "[") {
			s = "[" + s + "]" // an IPv6 address
		}
		s = "ipp://" + s + "/ipp/print"
	}
	if !validPrinter.MatchString(s) {
		return "", Errorf("address", "write a name or number such as 192.168.1.20, or an address that starts with ipp:// or ipps://")
	}
	return s, nil
}

func (p printers) add(ctx context.Context, title, address string) (*Request, error) {
	all, _, _, err := p.list(ctx)
	if err != nil {
		return nil, err
	}
	name := free(title, all)
	// Asks the printer what it can do, so it must be on. A fault later keeps the jobs.
	if _, err = p.h.Run(ctx, "", "lpadmin", "-p", name, "-D", title, "-v", address, "-m", "everywhere",
		"-o", "printer-is-shared=false", "-o", "printer-error-policy=retry-job", "-E"); err != nil {
		// Half a printer may be left.
		_, _ = p.h.Run(ctx, "", "lpadmin", "-x", name)
		return nil, Errorf("address", "the printer does not answer, or needs a driver: %v", err)
	}
	if len(all) == 0 {
		_, err = p.h.Run(ctx, "", "lpadmin", "-d", name)
	}
	return &Request{Area: "printers", Section: "printers", Key: name, Action: "remove"}, err
}

func (p printers) search(ctx context.Context) error {
	out, err := p.h.Run(ctx, "", "lpinfo", "-l", "--include-schemes", "driverless", "--timeout", "10", "-v")
	if err != nil {
		return err
	}
	var all []foundPrinter
	for _, device := range strings.Split(out, "Device: ") {
		v := map[string]string{}
		for _, line := range strings.Split(device, "\n") {
			key, value, _ := strings.Cut(line, "=")
			v[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
		if !validPrinter.MatchString(v["uri"]) {
			continue
		}
		// The address holds the name its owner gave it: ipps://Kitchen%20Printer._ipps._tcp.local/
		_, name, _ := strings.Cut(v["uri"], "://")
		name, _, named := strings.Cut(name, "._ipp")
		if plain, err := url.PathUnescape(name); err == nil && named {
			name = plain
		} else {
			name = cmp.Or(v["make-and-model"], name)
		}
		all = append(all, foundPrinter{v["uri"], name, v["make-and-model"]})
	}
	p.found.mu.Lock()
	p.found.all = all
	p.found.mu.Unlock()
	return nil
}

// find turns the listening on or off, for this and every later start.
func (p printers) find(ctx context.Context, on bool) error {
	f := firewall{p.h}
	rules, err := f.rules()
	if err != nil {
		return err
	}
	rules.Discovery = on
	if err = f.put(ctx, rules); err != nil {
		return err
	}
	if on {
		_, err = p.h.Run(ctx, "", "systemctl", "enable", "--now", "avahi-daemon.service")
		return err
	}
	// A printer on USB may still need it, so it only stops at the next start.
	_, err = p.h.Run(ctx, "", "systemctl", "disable", "avahi-daemon.service")
	return err
}

const testPage = "/usr/share/cups/data/default-testpage.pdf"

func (p printers) Apply(ctx context.Context, c Change) (*Request, error) {
	run := func(name string, args ...string) error {
		_, err := p.h.Run(ctx, "", name, args...)
		return err
	}
	again := func(key, action string, v Values) *Request {
		return &Request{Area: "printers", Section: "printers", Key: key, Action: action, Values: v}
	}
	switch c.Section + " " + c.Action {
	case "network ":
		return nil, p.find(ctx, c.Values["find"] == On)
	case "found add":
		p.found.mu.Lock()
		i := slices.IndexFunc(p.found.all, func(f foundPrinter) bool { return f.address == c.Key })
		var f foundPrinter
		if i >= 0 {
			f = p.found.all[i]
		}
		p.found.mu.Unlock()
		if i < 0 {
			return nil, wrongRequest(c)
		}
		return p.add(ctx, f.name, f.address)
	case "printers search":
		return nil, p.search(ctx)
	case "printers add":
		address, err := printerAddress(strings.TrimSpace(c.Values["address"]))
		if err != nil {
			return nil, err
		}
		return p.add(ctx, c.Values["title"], address)
	}
	all, usual, _, err := p.list(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(one printer) bool { return one.name == c.Key })
	if i < 0 || c.Section != "printers" {
		return nil, wrongRequest(c)
	}
	switch c.Action {
	case "default":
		if err = run("lpadmin", "-d", c.Key); err != nil || usual == "" {
			return nil, err
		}
		return again(usual, "default", nil), nil
	case "resume":
		return nil, run("cupsenable", c.Key)
	case "cancel":
		return nil, run("cancel", "-a", c.Key)
	case "test":
		return nil, run("lp", "-d", c.Key, testPage)
	case "remove":
		return again("", "add", Values{"title": all[i].title, "address": all[i].address}), run("lpadmin", "-x", c.Key)
	}
	return nil, wrongRequest(c)
}
