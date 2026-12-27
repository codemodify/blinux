package projects

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codemodify/blinux/workspace/layoutfile"
	"github.com/codemodify/blinux/workspace/wsapi"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newStore(t *testing.T) (*Store, string, *time.Time) {
	home := t.TempDir()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	store := New(Options{Home: home, State: filepath.Join(home, ".state", "projects.json"),
		Layouts: filepath.Join(home, ".config", "layouts"), Now: func() time.Time { return now }})
	return store, home, &now
}

func names(projects []wsapi.Project) []string {
	var out []string
	for _, project := range projects {
		out = append(out, project.Name)
	}
	return out
}

func TestSearchAndOrder(t *testing.T) {
	store, home, now := newStore(t)
	write(t, filepath.Join(home, "src", "beta", ".git", "HEAD"), "ref")
	write(t, filepath.Join(home, "src", "beta", "inner", ".git", "HEAD"), "ref") // under a project: not looked for
	write(t, filepath.Join(home, "Alpha", wsapi.ProjectFile), "window\n  run make\n")
	write(t, filepath.Join(home, "a", "b", "c", "d", "e", "deep", ".git", "HEAD"), "ref") // too deep
	write(t, filepath.Join(home, ".hidden", "p", ".git", "HEAD"), "ref")
	write(t, filepath.Join(home, "w", "node_modules", "p", ".git", "HEAD"), "ref")
	write(t, filepath.Join(home, ".git", "HEAD"), "ref") // the home folder itself is no project
	projects := store.List(context.Background(), nil)
	if got := names(projects); !slices.Equal(got, []string{"Alpha", "beta"}) {
		t.Fatalf("found %q", got)
	}
	alpha := projects[0]
	if !alpha.HasFile || alpha.Trusted || len(alpha.Runs) != 1 || alpha.Runs[0] != "make" {
		t.Fatalf("alpha %+v", alpha)
	}

	// opened ones first, the last opened first; the yes kept
	beta := filepath.Join(home, "src", "beta")
	store.Opened(beta, Read(beta), false)
	*now = now.Add(time.Minute)
	store.Opened(alpha.Folder, Read(alpha.Folder), true)
	other := t.TempDir() // opened once, outside the roots
	*now = now.Add(-time.Hour)
	store.Opened(other, Read(other), false)
	projects = store.List(context.Background(), map[string]string{beta: "s1"})
	if got := names(projects); !slices.Equal(got, []string{"Alpha", "beta", filepath.Base(other)}) {
		t.Fatalf("listed %q", got)
	}
	if !projects[0].Trusted || projects[1].Workspace != "s1" {
		t.Fatalf("listed %+v", projects)
	}

	// a changed file is asked about again; a new store reads the yeses back
	write(t, filepath.Join(alpha.Folder, wsapi.ProjectFile), "window\n  run make clean\n")
	again := New(store.options)
	if again.Trusted(alpha.Folder, Read(alpha.Folder)) {
		t.Fatal("a changed file is trusted")
	}
	write(t, filepath.Join(alpha.Folder, wsapi.ProjectFile), "window\n  run make\n")
	if !again.Trusted(alpha.Folder, Read(alpha.Folder)) {
		t.Fatal("the yes was not kept")
	}

	// a folder gone leaves the list
	os.RemoveAll(other)
	*now = now.Add(time.Hour)
	if got := names(again.List(context.Background(), nil)); slices.Contains(got, filepath.Base(other)) {
		t.Fatalf("a folder gone listed: %q", got)
	}
}

func TestBrokenFile(t *testing.T) {
	store, home, _ := newStore(t)
	write(t, filepath.Join(home, "p", wsapi.ProjectFile), "colour red\n")
	projects := store.List(context.Background(), nil)
	if len(projects) != 1 || !strings.Contains(projects[0].Problem, "unknown word") || projects[0].Trusted {
		t.Fatalf("%+v", projects)
	}
	folder := projects[0].Folder
	store.Opened(folder, Read(folder), true)
	if store.Trusted(folder, Read(folder)) {
		t.Fatal("a broken file is trusted")
	}
}

func TestLayouts(t *testing.T) {
	store, _, _ := newStore(t)
	if names, err := store.Layouts(); err != nil || len(names) != 0 {
		t.Fatalf("%q %v", names, err)
	}
	file := layoutfile.File{Name: "notes", Windows: []layoutfile.Window{{Name: "a", Run: "ls"}}}
	path, err := store.WriteLayout("notes", file)
	if err != nil || filepath.Base(path) != "notes.layout" {
		t.Fatalf("%s %v", path, err)
	}
	read, err := store.ReadLayout("notes")
	if err != nil || read.Name != "notes" || read.Windows[0].Run != "ls" {
		t.Fatalf("%+v %v", read, err)
	}
	if names, _ := store.Layouts(); !slices.Equal(names, []string{"notes"}) {
		t.Fatalf("%q", names)
	}
	for _, bad := range []string{"", "a/b", "..", ".hidden"} {
		if _, err := store.WriteLayout(bad, file); err == nil {
			t.Errorf("%q written", bad)
		}
	}
	if _, err := store.ReadLayout("none"); err != wsapi.ErrNoLayout {
		t.Fatalf("%v", err)
	}
}

func TestWriteProjectTrustsIt(t *testing.T) {
	store, home, _ := newStore(t)
	folder := filepath.Join(home, "p")
	os.MkdirAll(folder, 0o700)
	if _, err := store.WriteProject(folder, layoutfile.File{Windows: []layoutfile.Window{{Run: "make"}}}); err != nil {
		t.Fatal(err)
	}
	if !store.Trusted(folder, Read(folder)) {
		t.Fatal("a file the user saved asks again")
	}
}

// TestSetRoots: the settings' folders, under the home folder, are searched
// at once in place of the home folder; none: the home folder again.
func TestSetRoots(t *testing.T) {
	store, home, _ := newStore(t)
	write(t, filepath.Join(home, "src", "beta", ".git", "HEAD"), "ref")
	write(t, filepath.Join(home, "work", "gamma", ".git", "HEAD"), "ref")
	if got := names(store.List(context.Background(), nil)); !slices.Equal(got, []string{"beta", "gamma"}) {
		t.Fatalf("under home: %q", got)
	}
	store.SetRoots([]string{"~/work"})
	if got := names(store.List(context.Background(), nil)); !slices.Equal(got, []string{"gamma"}) {
		t.Fatalf("under ~/work: %q", got)
	}
	store.SetRoots([]string{"src"})
	if got := names(store.List(context.Background(), nil)); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("under src: %q", got)
	}
	store.SetRoots(nil)
	if got := names(store.List(context.Background(), nil)); len(got) != 2 {
		t.Fatalf("home again: %q", got)
	}
}
