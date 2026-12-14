package linux

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	. "github.com/codemodify/baselinelinux/system-config/settings"
)

const kitchen = "ipps://Kitchen%20Printer%20(test)._ipps._tcp.local/"

// What lpstat says about a printer, shortened.
func lpstat(first string) string {
	return "system default destination: Kitchen\ndevice for Kitchen: " + kitchen + "\ndevice for Den: ipp://192.0.2.7/ipp/print\nprinter Kitchen " + first +
		"\n\tForm mounted:\n\tDescription: Kitchen Printer (test)\n\tAlerts: none\n\tUsers allowed:\n\t\t(all)\n" +
		"printer Den is idle.  enabled since Mon 14 Dec 2026\n\tForm mounted:\n\tDescription: Den\n\tForms allowed:\n\t\t(none)\n" +
		"Kitchen-2               root              1024   Mon 14 Dec 2026\n\tStatus: waits\n\tqueued for Kitchen\n"
}

func TestPrinters(t *testing.T) {
	const ask, search = "lpstat -d -v -l -p -o", "lpinfo -l --include-schemes driverless --timeout 10 -v"
	answers := map[string]string{
		ask:    lpstat("now printing Kitchen-2.  enabled since Mon 14 Dec 2026\n\tThe printer may not exist or is unavailable at this time."),
		search: "Device: uri = " + kitchen + "\n        class = network\n        info = Example Printer (driverless)\n        make-and-model = Example Printer\nDevice: uri = ipp\n        class = network\n"}
	h, calls := host(t, nil, answers)
	p := printers{h, &foundPrinters{}}
	read := func() map[string]Section {
		t.Helper()
		all, err := p.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Section{}
		for _, s := range all {
			out[s.ID] = s
		}
		return out
	}
	r := read()["printers"].Records
	if len(r) != 2 || r[0].Title != "Kitchen Printer (test)" || r[0].Values["jobs"] != "1" || r[1].Values["state"] != "ready" ||
		r[0].Values["state"] != "printing: The printer may not exist or is unavailable at this time, the usual one" {
		t.Fatal(r)
	}
	answers[ask] = lpstat("disabled since Mon 14 Dec 2026 -\n\treason unknown")
	r = read()["printers"].Records
	if r[0].Values["state"] != "stopped, the usual one" || !slices.ContainsFunc(r[0].Actions, func(a Action) bool { return a.ID == "resume" }) {
		t.Fatal(r)
	}
	// A printer that is there already is not offered again.
	if err := apply(t, p, Request{Section: "printers", Action: "search"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := read()["found"]; ok {
		t.Fatal("found again")
	}
	answers[ask] = ""
	if f := read()["found"].Records; len(f) != 1 || f[0].Title != "Kitchen Printer (test)" || f[0].Values["model"] != "Example Printer" {
		t.Fatal(f)
	}
	*calls = nil
	undo, err := p.Apply(ctx, Change{Request: Request{Section: "found", Key: kitchen, Action: "add"}})
	if err != nil || undo.Key != "Kitchen_Printer_test" || undo.Action != "remove" {
		t.Fatal(undo, err)
	}
	if n := len(*calls); (*calls)[n-1] != "lpadmin -d Kitchen_Printer_test" || !strings.Contains((*calls)[n-2], "-v "+kitchen+" -m everywhere") {
		t.Fatalf("%q", *calls)
	}
	// Removing can be undone with the address it had.
	answers[ask] = lpstat("is idle.")
	undo, err = p.Apply(ctx, Change{Request: Request{Section: "printers", Key: "Kitchen", Action: "remove"}})
	if err != nil {
		t.Fatal(err)
	}
	if address, err := printerAddress(undo.Values["address"]); err != nil || address != kitchen {
		t.Fatal(address, err)
	}
	if err = apply(t, p, Request{Section: "network", Values: Values{"find": On}}); err != nil {
		t.Fatal(err)
	}
	if last := *calls; last[len(last)-1] != "systemctl enable --now avahi-daemon.service" || !strings.Contains(last[len(last)-2], "udp dport 5353 ip daddr 224.0.0.251 accept") {
		t.Fatalf("%q", last)
	}
	if v := read()["network"].Records[0].Values["find"]; v != On {
		t.Fatal("not remembered")
	}
}

func TestNoPrinters(t *testing.T) {
	h, _ := host(t, nil, nil)
	h.Run = fails("lpstat: No destinations added.")
	if s, err := (printers{h, &foundPrinters{}}).Read(ctx); err != nil || len(s[0].Records) != 0 {
		t.Fatal(s, err)
	}
	h.Run = fails("lpstat: Bad file descriptor")
	if _, err := (printers{h, &foundPrinters{}}).Read(ctx); err == nil {
		t.Fatal("a print service that does not answer looks like no printers")
	}
}

func TestPrinterAddress(t *testing.T) {
	for given, want := range map[string]string{"192.0.2.7": "ipp://192.0.2.7/ipp/print", "2001:db8::7": "ipp://[2001:db8::7]/ipp/print",
		"ipps://den.example/print": "ipps://den.example/print", "": "", "a b": "", "file:///etc/shadow": "", "ipp://": "", "socket://x": ""} {
		if got, err := printerAddress(given); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", given, got, err)
		}
	}
	for title, want := range map[string]string{"Büro / 2. Stock": "B_ro_2_Stock", "漢字": "Printer", "Den": "Den_2", "-x": "x"} {
		if got := free(title, []printer{{name: "den"}}); got != want {
			t.Errorf("%q: %q", title, got)
		}
	}
}

func fails(message string) func(context.Context, string, string, ...string) (string, error) {
	return func(context.Context, string, string, ...string) (string, error) { return "", errors.New(message) }
}
