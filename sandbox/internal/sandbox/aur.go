package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Packages that Arch's repositories do not have are looked for in the AUR, as yay does,
// but they never reach the system: each is built in a sandbox of its own, made for the
// build and deleted after it, and only the packages built are installed, in the sandbox
// that asked for them. Their recipes are shown and accepted first: the AUR is anyone's.
// The sandbox remembers what came from the AUR, and update builds it again when the AUR
// has a newer version.

// aurBase is the AUR's address; tests change it.
var aurBase = "https://aur.archlinux.org"

// aurPackage is what the AUR says of a package (its RPC, version 5).
type aurPackage struct {
	Name         string
	PackageBase  string
	Version      string
	Description  string
	Maintainer   string
	NumVotes     int
	OutOfDate    *int64
	LastModified int64
	Depends      []string
	MakeDepends  []string
}

// aurInfo asks the AUR about packages by name; those it does not have are left out.
func aurInfo(names []string) (map[string]aurPackage, error) {
	found := map[string]aurPackage{}
	client := &http.Client{Timeout: 30 * time.Second}
	for len(names) > 0 {
		chunk := names[:min(len(names), 100)]
		names = names[len(chunk):]
		q := url.Values{}
		for _, n := range chunk {
			q.Add("arg[]", n)
		}
		resp, err := client.Get(aurBase + "/rpc/v5/info?" + q.Encode())
		if err != nil {
			return nil, fmt.Errorf("the AUR: %w", err)
		}
		var answer struct {
			Type    string
			Error   string
			Results []aurPackage
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&answer)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("the AUR: %w", err)
		}
		if answer.Type == "error" {
			return nil, fmt.Errorf("the AUR: %s", answer.Error)
		}
		for _, p := range answer.Results {
			if !packagePattern.MatchString(p.Name) || !packagePattern.MatchString(p.PackageBase) {
				return nil, fmt.Errorf("the AUR names a package %q of %q", p.Name, p.PackageBase)
			}
			found[p.Name] = p
		}
	}
	return found, nil
}

// depName is a dependency's package name, without its version ("foo>=1.2" is foo).
var depVersion = regexp.MustCompile(`[<>=].*$`)

func depName(d string) string { return depVersion.ReplaceAllString(strings.TrimSpace(d), "") }

// aurPlan is what the AUR gives for some packages.
type aurPlan struct {
	// build are the AUR's packages to build, each after those it needs.
	build []aurPackage
	// install are the AUR's packages the sandbox gets: those asked for and what they
	// need to run.
	install []string
	// official are the packages from Arch's repositories that the builds need.
	official []string
}

// resolveAUR splits packages into Arch's and the AUR's, and finds what the AUR's need,
// from the AUR too. A name the AUR does not have is taken for one of Arch's, which the
// package plan then finds or refuses.
func resolveAUR(pkgs []string, info func([]string) (map[string]aurPackage, error)) (official []string, plan aurPlan, err error) {
	known := map[string]aurPackage{}
	asked := map[string]bool{}
	ask := func(names []string) error {
		var fresh []string
		for _, n := range names {
			if !asked[n] {
				asked[n] = true
				fresh = append(fresh, n)
			}
		}
		if len(fresh) == 0 {
			return nil
		}
		found, err := info(fresh)
		for n, p := range found {
			known[n] = p
		}
		return err
	}
	if err = ask(pkgs); err != nil {
		return nil, plan, err
	}
	for _, p := range pkgs {
		if _, ok := known[p]; !ok {
			official = append(official, p)
		}
	}
	// Every AUR package reached, by what each needs to run and to be built.
	needs := map[string][]string{}   // an AUR package's AUR dependencies, to build
	runtime := map[string][]string{} // and to run
	officialSet := map[string]bool{}
	var walk, reached []string
	for _, p := range pkgs {
		if _, ok := known[p]; ok && !slices.Contains(walk, p) {
			walk = append(walk, p)
		}
	}
	for len(walk) > 0 {
		name := walk[0]
		walk = walk[1:]
		reached = append(reached, name)
		p := known[name]
		var deps, makeDeps []string
		for _, d := range p.Depends {
			deps = append(deps, depName(d))
		}
		for _, d := range p.MakeDepends {
			makeDeps = append(makeDeps, depName(d))
		}
		all := append(append([]string(nil), deps...), makeDeps...)
		if err = ask(all); err != nil {
			return nil, plan, err
		}
		for i, d := range all {
			dep, ok := known[d]
			if !ok {
				officialSet[d] = true
				continue
			}
			if !slices.Contains(needs[name], dep.Name) {
				needs[name] = append(needs[name], dep.Name)
			}
			if i < len(deps) && !slices.Contains(runtime[name], dep.Name) {
				runtime[name] = append(runtime[name], dep.Name)
			}
			if !slices.Contains(reached, dep.Name) && !slices.Contains(walk, dep.Name) {
				walk = append(walk, dep.Name)
			}
		}
	}
	runs := map[string]bool{}
	var mark func(string)
	mark = func(n string) {
		if runs[n] {
			return
		}
		runs[n] = true
		for _, d := range runtime[n] {
			mark(d)
		}
	}
	for _, p := range pkgs {
		if _, ok := known[p]; ok {
			mark(p)
		}
	}
	// Each after what it needs: a loop is refused.
	var order []aurPackage
	state := map[string]int{} // 1 visiting, 2 placed
	var place func(string) error
	place = func(name string) error {
		switch state[name] {
		case 1:
			return fmt.Errorf("the AUR's packages need each other in a loop, at %s", name)
		case 2:
			return nil
		}
		state[name] = 1
		for _, d := range needs[name] {
			if err := place(d); err != nil {
				return err
			}
		}
		state[name] = 2
		order = append(order, known[name])
		return nil
	}
	for _, n := range reached {
		if err = place(n); err != nil {
			return nil, plan, err
		}
	}
	plan.build = order
	for _, p := range order {
		if runs[p.Name] {
			plan.install = append(plan.install, p.Name)
		}
	}
	for d := range officialSet {
		plan.official = append(plan.official, d)
	}
	slices.Sort(plan.official)
	return official, plan, nil
}

// recipe is a package's PKGBUILD, as the AUR has it now.
func recipe(base string) (string, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(aurBase + "/cgit/aur.git/plain/PKGBUILD?h=" + url.QueryEscape(base))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the AUR's recipe of %s: %s", base, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(b), err
}

// showAUR shows what is to be built from the AUR, with each recipe, and asks.
func (m *Manager) showAUR(plan aurPlan) error {
	fmt.Fprintln(m.Out, "Not in Arch's repositories; found in the AUR, where anyone may publish:")
	shown := map[string]bool{}
	for _, p := range plan.build {
		state := ""
		if p.OutOfDate != nil {
			state = ", marked out of date"
		}
		maintainer := p.Maintainer
		if maintainer == "" {
			maintainer = "nobody (orphaned)"
		}
		fmt.Fprintf(m.Out, "\n  %s %s: %s\n  maintained by %s, %d votes, changed %s%s\n", p.Name, p.Version, p.Description,
			maintainer, p.NumVotes, time.Unix(p.LastModified, 0).UTC().Format("2 Jan 2006"), state)
		if shown[p.PackageBase] {
			continue
		}
		shown[p.PackageBase] = true
		text, err := recipe(p.PackageBase)
		if err != nil {
			return err
		}
		fmt.Fprintf(m.Out, "  Its recipe (%s/packages/%s):\n", aurBase, p.Name)
		for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
			fmt.Fprintln(m.Out, "  | "+line)
		}
	}
	fmt.Fprintln(m.Out, "\nThe recipes run in a sandbox made for the build, with the internet and nothing of yours, which is deleted after it.")
	return m.confirm("Build these from the AUR?")
}

// buildAUR builds the AUR's packages in a sandbox of its own, and gives the package
// files the sandbox that asked gets, in a folder that done removes.
func (m *Manager) buildAUR(plan aurPlan) (files []string, done func(), err error) {
	quiet := *m
	quiet.Yes = true // the person has agreed to the build already
	builder := "aur-build-" + token()[:8]
	out, err := os.MkdirTemp(filepath.Join(m.Store, ".work"), "aur-")
	if err != nil {
		if err = os.MkdirAll(filepath.Join(m.Store, ".work"), 0o700); err == nil {
			out, err = os.MkdirTemp(filepath.Join(m.Store, ".work"), "aur-")
		}
		if err != nil {
			return nil, nil, err
		}
	}
	done = func() { os.RemoveAll(out) }
	fmt.Fprintf(m.Out, "Making the build sandbox %s...\n", builder)
	tools := append([]string{"base-devel", "git"}, plan.official...)
	err = quiet.changeWith(builder, "new", tools, nil, func(_ Plan, meta *Metadata) (string, error) {
		p, err := accessPermissions([]string{"internet"})
		meta.Permissions = p
		return "Make the build sandbox?", err
	})
	if err != nil {
		done()
		return nil, nil, fmt.Errorf("the build sandbox: %w", err)
	}
	defer func() {
		if e := quiet.delete(builder); e != nil {
			fmt.Fprintln(m.Out, "The build sandbox", builder, "is left:", e)
		}
	}()
	home := m.home(builder)
	built := map[string]string{} // package name: its file
	for i, p := range plan.build {
		if built[p.Name] != "" {
			continue
		}
		fmt.Fprintf(m.Out, "Building %s %s from the AUR...\n", p.PackageBase, p.Version)
		script := `set -e
base="$1"; dir="$HOME/aur/$base"
rm -rf "$dir"; mkdir -p "$HOME/aur"
git clone --depth 1 "$2/$base.git" "$dir"
cd "$dir"
# The keys its sources are signed with, as the recipe names them.
keys=$(bash -c 'source ./PKGBUILD >/dev/null 2>&1; printf "%s\n" "${validpgpkeys[@]}"')
for key in $keys; do gpg --batch --keyserver hkps://keys.openpgp.org --recv-keys "$key" || true; done
# The sandbox's user namespace has no root: changing a file's owner to root is refused as
# invalid, which fakeroot takes for an error. It keeps owners in its own records instead.
export FAKEROOTDONTTRYCHOWN=1
makepkg -f --noconfirm --nocheck`
		if err = quiet.run(builder, []string{"bash", "-c", script, "aur-build", p.PackageBase, aurBase}, false); err != nil {
			return nil, done, fmt.Errorf("building %s: %w", p.PackageBase, err)
		}
		made, _ := filepath.Glob(filepath.Join(home, "aur", p.PackageBase, "*.pkg.tar.zst"))
		for _, f := range made {
			built[packageFileName(filepath.Base(f))] = f
		}
		if built[p.Name] == "" {
			return nil, done, fmt.Errorf("building %s made no package %s", p.PackageBase, p.Name)
		}
		// What later builds need goes into the build sandbox.
		var needed []string
		for _, later := range plan.build[i+1:] {
			for _, d := range append(append([]string(nil), later.Depends...), later.MakeDepends...) {
				if f := built[depName(d)]; f != "" && !slices.Contains(needed, f) {
					needed = append(needed, f)
				}
			}
		}
		if len(needed) > 0 {
			if err = quiet.installFiles(builder, needed); err != nil {
				return nil, done, fmt.Errorf("installing %s for the next builds: %w", p.Name, err)
			}
		}
	}
	for _, name := range plan.install {
		dst := filepath.Join(out, filepath.Base(built[name]))
		if err = copyFile(built[name], dst, 0o600); err != nil {
			return nil, done, err
		}
		files = append(files, dst)
	}
	return files, done, nil
}

// packageFileName is the package's name in a package file's name:
// NAME-VERSION-RELEASE-ARCH.pkg.tar.zst.
func packageFileName(file string) string {
	parts := strings.Split(strings.TrimSuffix(file, ".pkg.tar.zst"), "-")
	if len(parts) < 4 {
		return ""
	}
	return strings.Join(parts[:len(parts)-3], "-")
}

// withAUR finds the packages of a change that only the AUR has, builds them after asking,
// and makes the change with Arch's packages and the files built; the sandbox then
// remembers which came from the AUR.
func (m *Manager) withAUR(name, op string, pkgs []string, review func(Plan, *Metadata) (string, error)) error {
	official, plan, err := resolveAUR(pkgs, aurInfo)
	if err != nil {
		var dns interface{ Timeout() bool }
		if errors.As(err, &dns) {
			fmt.Fprintln(m.Out, "The AUR cannot be reached; only Arch's repositories are used:", err)
			return m.changeWith(name, op, pkgs, nil, review)
		}
		return err
	}
	if len(plan.build) == 0 {
		return m.changeWith(name, op, pkgs, nil, review)
	}
	if err = m.showAUR(plan); err != nil {
		return err
	}
	files, done, err := m.buildAUR(plan)
	if done != nil {
		defer done()
	}
	if err != nil {
		return err
	}
	versions := map[string]string{}
	for _, p := range plan.build {
		if slices.Contains(plan.install, p.Name) {
			versions[p.Name] = p.Version
		}
	}
	return m.changeWith(name, op, official, files, func(p Plan, meta *Metadata) (string, error) {
		question, err := review(p, meta)
		if meta.AUR == nil {
			meta.AUR = map[string]string{}
		}
		for n, v := range versions {
			meta.AUR[n] = v
		}
		return question, err
	})
}

// updateAUR builds again what a sandbox has from the AUR, where the AUR has newer.
func (m *Manager) updateAUR(name string) error {
	meta, err := m.read(name)
	if err != nil || len(meta.AUR) == 0 {
		return err
	}
	var names []string
	for n := range meta.AUR {
		names = append(names, n)
	}
	slices.Sort(names)
	found, err := aurInfo(names)
	if err != nil {
		return err
	}
	var newer []string
	for _, n := range names {
		if p, ok := found[n]; ok && vercmp(p.Version, meta.AUR[n]) > 0 {
			newer = append(newer, n)
			fmt.Fprintf(m.Out, "%s: %s in the AUR, %s here\n", n, p.Version, meta.AUR[n])
		}
	}
	if len(newer) == 0 {
		fmt.Fprintln(m.Out, "What came from the AUR is up to date.")
		return nil
	}
	return m.withAUR(name, "install", newer, func(p Plan, _ *Metadata) (string, error) {
		m.showPlan(name, p)
		return "Apply this complete package plan?", nil
	})
}
