// Package projects is terminal-workspace-environmentd's list of projects
// and layouts: the folders to work in (those opened before, and those
// found with a git repository or a project file under the project
// folders), the project files the user said yes to, and the layouts the
// user saved.
//
// A project file runs commands, so it is only used once the user has said
// yes to it as it is: its contents' hash is kept, and a changed file is
// asked about again.
package projects

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/codemodify/blinux/workspace/layoutfile"
	"github.com/codemodify/blinux/workspace/wsapi"
	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
)

// Options are a Store's settings.
type Options struct {
	// Home is the user's home folder.
	Home string
	// Roots are the folders projects are looked for under; none: Home.
	Roots []string
	// State is the file the opened projects and the yeses are kept in.
	State string
	// Layouts is the folder of the user's layouts.
	Layouts string
	// Depth is how deep under a root a project is looked for; 0: 5 (as
	// ~/go/src/github.com/someone/project).
	Depth int
	// Now is the clock; nil: time.Now.
	Now func() time.Time
}

// Store is the projects and layouts.
type Store struct {
	options Options
	roots   []string // Options.Roots, or the settings' (SetRoots)
	lock    sync.Mutex
	kept    kept
	loaded  bool
	found   []string // the last search's folders
	when    time.Time
}

// kept is what the state file holds.
type kept struct {
	// Opened are the projects opened, by folder: when, last.
	Opened map[string]time.Time `json:"opened,omitempty"`
	// Trusted are the project files said yes to, by folder: their hash.
	Trusted map[string]string `json:"trusted,omitempty"`
}

// most bounds a search: folders looked into, and how long.
const (
	most     = 20000
	longest  = 3 * time.Second
	keepList = 15 * time.Second // a search is used again this long
	opened   = 50               // projects opened kept
)

// skipped are folders never looked into: their trees are big and hold no
// projects of the user's.
var skipped = []string{"node_modules", "vendor", "target", "build", "dist", "pkg", "venv", "__pycache__"}

// New makes a Store.
func New(options Options) *Store {
	if len(options.Roots) == 0 {
		options.Roots = []string{options.Home}
	}
	if options.Depth <= 0 {
		options.Depth = 5
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	return &Store{options: options, roots: options.Roots}
}

// SetRoots sets the folders projects are looked for under, as the
// settings name them ("~/src" under Home, a relative one too); none:
// Options.Roots again.
func (thisRef *Store) SetRoots(folders []string) {
	roots := thisRef.options.Roots
	if len(folders) > 0 {
		roots = nil
		for _, folder := range folders {
			switch {
			case folder == "~":
				folder = thisRef.options.Home
			case strings.HasPrefix(folder, "~/"):
				folder = filepath.Join(thisRef.options.Home, folder[2:])
			case !filepath.IsAbs(folder):
				folder = filepath.Join(thisRef.options.Home, folder)
			}
			roots = append(roots, filepath.Clean(folder))
		}
	}
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if !slices.Equal(roots, thisRef.roots) {
		thisRef.roots, thisRef.found, thisRef.when = roots, nil, time.Time{}
	}
}

// load reads the state file once; with the lock held.
func (thisRef *Store) load() {
	if thisRef.loaded {
		return
	}
	thisRef.loaded = true
	data, err := disk.ReadFile(thisRef.options.State)
	if err == nil {
		json.Unmarshal(data, &thisRef.kept)
	}
	if thisRef.kept.Opened == nil {
		thisRef.kept.Opened = map[string]time.Time{}
	}
	if thisRef.kept.Trusted == nil {
		thisRef.kept.Trusted = map[string]string{}
	}
}

// save writes the state file; with the lock held.
func (thisRef *Store) save() error {
	data, err := json.MarshalIndent(thisRef.kept, "", "\t")
	if err != nil {
		return err
	}
	return disk.WriteFile(thisRef.options.State, data, vfs.Mode(0o600))
}

// File is a project's file, read.
type File struct {
	Layout layoutfile.File
	// There tells that the folder has one.
	There bool
	// Hash is its contents' hash.
	Hash string
	// Problem is a file that cannot be read or parsed.
	Problem error
}

// Read reads a project's file.
func Read(folder string) File {
	data, err := disk.ReadFile(filepath.Join(folder, wsapi.ProjectFile))
	if errors.Is(err, vfs.ErrNotExist) {
		return File{}
	}
	if err != nil {
		return File{There: true, Problem: err}
	}
	sum := sha256.Sum256(data)
	file := File{There: true, Hash: hex.EncodeToString(sum[:])}
	file.Layout, file.Problem = layoutfile.Parse(data)
	return file
}

// Trusted tells whether the user said yes to a project's file as it is.
func (thisRef *Store) Trusted(folder string, file File) bool {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.load()
	return file.There && file.Problem == nil && thisRef.kept.Trusted[folder] == file.Hash
}

// Opened notes a project opened, and the user's yes to its file when
// trust is true.
func (thisRef *Store) Opened(folder string, file File, trust bool) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.load()
	thisRef.kept.Opened[folder] = thisRef.options.Now()
	if len(thisRef.kept.Opened) > opened { // the oldest go
		folders := make([]string, 0, len(thisRef.kept.Opened))
		for each := range thisRef.kept.Opened {
			folders = append(folders, each)
		}
		slices.SortFunc(folders, func(a, b string) int {
			return thisRef.kept.Opened[b].Compare(thisRef.kept.Opened[a])
		})
		for _, each := range folders[opened:] {
			delete(thisRef.kept.Opened, each)
		}
	}
	if trust && file.There && file.Problem == nil {
		thisRef.kept.Trusted[folder] = file.Hash
	}
	return thisRef.save()
}

// Trust notes the user's yes to a project's file: one the user wrote by
// saving a workspace into it.
func (thisRef *Store) Trust(folder string, file File) error {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	thisRef.load()
	if !file.There || file.Problem != nil {
		return nil
	}
	thisRef.kept.Trusted[folder] = file.Hash
	return thisRef.save()
}

// List lists the projects: those opened before, the last first, then
// those found, by name. open names the workspace open for each folder.
func (thisRef *Store) List(ctx context.Context, open map[string]string) []wsapi.Project {
	thisRef.lock.Lock()
	thisRef.load()
	recent := make([]string, 0, len(thisRef.kept.Opened))
	when := map[string]time.Time{}
	for folder, at := range thisRef.kept.Opened {
		recent = append(recent, folder)
		when[folder] = at
	}
	found, fresh := thisRef.found, thisRef.options.Now().Sub(thisRef.when) < keepList
	thisRef.lock.Unlock()
	if !fresh {
		found = thisRef.search(ctx)
		thisRef.lock.Lock()
		thisRef.found, thisRef.when = found, thisRef.options.Now()
		thisRef.lock.Unlock()
	}
	slices.SortFunc(recent, func(a, b string) int { return when[b].Compare(when[a]) })
	byName := slices.Clone(found)
	slices.SortFunc(byName, func(a, b string) int {
		return strings.Compare(strings.ToLower(filepath.Base(a)), strings.ToLower(filepath.Base(b)))
	})
	var projects []wsapi.Project
	seen := map[string]bool{}
	for _, folder := range append(recent, byName...) {
		if seen[folder] {
			continue
		}
		seen[folder] = true
		if entry, err := disk.Open(folder); err != nil { // gone
			continue
		} else {
			entry.Close()
		}
		file := Read(folder)
		project := wsapi.Project{Name: filepath.Base(folder), Folder: folder, HasFile: file.There,
			Trusted: thisRef.Trusted(folder, file), Runs: file.Layout.Runs(), Workspace: open[folder],
			Opened: when[folder]}
		if file.Problem != nil {
			project.Problem = file.Problem.Error()
			project.Runs = nil
		}
		projects = append(projects, project)
	}
	return projects
}

// search looks for projects under the roots: folders with a git
// repository or a project file; it does not look under a project, a
// hidden folder or a skipped one, nor deeper than Depth.
func (thisRef *Store) search(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	var found []string
	looked := 0
	var walk func(folder string, depth int)
	walk = func(folder string, depth int) {
		if looked >= most || ctx.Err() != nil {
			return
		}
		looked++
		entries, err := disk.ReadDir(folder)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.Name == ".git" || entry.Name == wsapi.ProjectFile {
				if depth > 0 { // a root itself is no project
					found = append(found, folder)
					return
				}
			}
		}
		if depth >= thisRef.options.Depth {
			return
		}
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name, ".") || slices.Contains(skipped, entry.Name) {
				continue
			}
			walk(filepath.Join(folder, entry.Name), depth+1)
		}
	}
	thisRef.lock.Lock()
	roots := thisRef.roots
	thisRef.lock.Unlock()
	for _, root := range roots {
		walk(root, 0)
	}
	return found
}

// LayoutPath is the file of a layout of the user's; a name with a / in it,
// or none, is no layout's.
func (thisRef *Store) LayoutPath(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return "", errors.New("a layout's name is a file's name, with no / in it")
	}
	return filepath.Join(thisRef.options.Layouts, name+wsapi.LayoutExtension), nil
}

// Layouts lists the names of the user's layouts.
func (thisRef *Store) Layouts() ([]string, error) {
	entries, err := disk.ReadDir(thisRef.options.Layouts)
	if errors.Is(err, vfs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name, wsapi.LayoutExtension) {
			names = append(names, strings.TrimSuffix(entry.Name, wsapi.LayoutExtension))
		}
	}
	return names, nil
}

// ReadLayout reads a layout of the user's.
func (thisRef *Store) ReadLayout(name string) (layoutfile.File, error) {
	path, err := thisRef.LayoutPath(name)
	if err != nil {
		return layoutfile.File{}, err
	}
	data, err := disk.ReadFile(path)
	if errors.Is(err, vfs.ErrNotExist) {
		return layoutfile.File{}, wsapi.ErrNoLayout
	}
	if err != nil {
		return layoutfile.File{}, err
	}
	file, err := layoutfile.Parse(data)
	if err != nil {
		return layoutfile.File{}, errors.New(path + ": " + err.Error())
	}
	return file, nil
}

// WriteLayout writes a layout of the user's, and returns its path.
func (thisRef *Store) WriteLayout(name string, file layoutfile.File) (string, error) {
	path, err := thisRef.LayoutPath(name)
	if err != nil {
		return "", err
	}
	return path, disk.WriteFile(path, file.Text(), vfs.Mode(0o600))
}

// WriteProject writes a project's file, and says yes to it.
func (thisRef *Store) WriteProject(folder string, file layoutfile.File) (string, error) {
	path := filepath.Join(folder, wsapi.ProjectFile)
	if err := disk.WriteFile(path, file.Text(), vfs.Mode(0o644)); err != nil {
		return "", err
	}
	return path, thisRef.Trust(folder, Read(folder))
}

// Home is the user's home folder.
func (thisRef *Store) Home() string { return thisRef.options.Home }
