package sandbox

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func fakeAUR(t *testing.T, pkgs ...aurPackage) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var out []aurPackage
		for _, n := range r.URL.Query()["arg[]"] {
			for _, p := range pkgs {
				if p.Name == n {
					out = append(out, p)
				}
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"type": "multiinfo", "results": out})
	}))
	t.Cleanup(srv.Close)
	old := aurBase
	aurBase = srv.URL
	t.Cleanup(func() { aurBase = old })
}

func TestResolveAUR(t *testing.T) {
	fakeAUR(t,
		aurPackage{Name: "app", PackageBase: "app", Version: "1-1", Depends: []string{"glibc", "lib>=2"}, MakeDepends: []string{"tool", "npm"}},
		aurPackage{Name: "lib", PackageBase: "lib", Version: "2-1", Depends: []string{"deep"}},
		aurPackage{Name: "deep", PackageBase: "deep", Version: "1-1"},
		aurPackage{Name: "tool", PackageBase: "tool", Version: "1-1", Depends: []string{"lib"}},
	)
	official, plan, err := resolveAUR([]string{"firefox", "app"}, aurInfo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(official, []string{"firefox"}) {
		t.Fatalf("official %v", official)
	}
	var order []string
	for _, p := range plan.build {
		order = append(order, p.Name)
	}
	at := func(n string) int { return slices.Index(order, n) }
	if len(order) != 4 || at("deep") > at("lib") || at("lib") > at("tool") || at("tool") > at("app") {
		t.Fatalf("build order %v", order)
	}
	slices.Sort(plan.install)
	if !slices.Equal(plan.install, []string{"app", "deep", "lib"}) { // tool only builds
		t.Fatalf("install %v", plan.install)
	}
	if !slices.Equal(plan.official, []string{"glibc", "npm"}) {
		t.Fatalf("build needs %v", plan.official)
	}
}

func TestResolveAURNone(t *testing.T) {
	fakeAUR(t)
	official, plan, err := resolveAUR([]string{"firefox"}, aurInfo)
	if err != nil || len(plan.build) != 0 || !slices.Equal(official, []string{"firefox"}) {
		t.Fatal(official, plan, err)
	}
}

func TestResolveAURLoop(t *testing.T) {
	fakeAUR(t,
		aurPackage{Name: "a", PackageBase: "a", Version: "1", Depends: []string{"b"}},
		aurPackage{Name: "b", PackageBase: "b", Version: "1", MakeDepends: []string{"a"}},
	)
	if _, _, err := resolveAUR([]string{"a"}, aurInfo); err == nil {
		t.Fatal("a loop was accepted")
	}
}

func TestResolveAURBadName(t *testing.T) {
	fakeAUR(t, aurPackage{Name: "a", PackageBase: "../x", Version: "1"})
	if _, _, err := resolveAUR([]string{"a"}, aurInfo); err == nil {
		t.Fatal("a bad package base was accepted")
	}
}

func TestPackageFileName(t *testing.T) {
	for file, want := range map[string]string{
		"claude-desktop-bin-1.0.1-2-x86_64.pkg.tar.zst": "claude-desktop-bin",
		"lib-2:1.0-1-any.pkg.tar.zst":                   "lib",
		"x.pkg.tar.zst":                                 "",
	} {
		if got := packageFileName(file); got != want {
			t.Errorf("%s: %q", file, got)
		}
	}
	if vercmp("1.10-1", "1.9-1") <= 0 || vercmp("1-1", "1-1") != 0 {
		t.Error("vercmp")
	}
}
