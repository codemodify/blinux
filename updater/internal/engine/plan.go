package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ownRepository holds Baseline's and a spinoff's signed packages. It is a local
// folder on the data partition until these packages have a download address.
const ownRepository = Data + "/repository"

// extraPackages is the administrator's list of additional Arch packages that are
// built into every new system, for software that cannot run in a sandbox.
const extraPackages = "/etc/baseline/extra-packages.txt"

var validPackage = regexp.MustCompile(`^[a-z0-9@_+][a-z0-9@._+-]*$`)

func packageSeeds() ([]string, error) {
	d, err := readDistro("/" + distroFile)
	if err != nil {
		return nil, err
	}
	return packageSeedsFrom(d.ID, extraPackages)
}

// packageSeedsFrom names what a system contains: the package "baseline" or that
// of a spinoff, whose dependencies are the whole system, and the administrator's additions.
func packageSeedsFrom(system, extra string) ([]string, error) {
	pkgs := []string{system}
	b, err := os.ReadFile(extra)
	if errors.Is(err, os.ErrNotExist) {
		return pkgs, nil
	}
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{system: true}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		if line == "" || seen[line] {
			continue
		}
		if !validPackage.MatchString(line) {
			return nil, fmt.Errorf("%s: %q is not a package name", extra, line)
		}
		seen[line] = true
		pkgs = append(pkgs, line)
	}
	return pkgs, nil
}

// plannedPackages reads names and versions from package file names, which have
// the form name-version-release-architecture.pkg.tar.*.
func plannedPackages(archives []string) (map[string]string, error) {
	planned := map[string]string{}
	for _, archive := range archives {
		base := filepath.Base(archive)
		stem, _, ok := strings.Cut(base, ".pkg.tar.")
		parts := strings.Split(stem, "-")
		if !ok || len(parts) < 4 {
			return nil, fmt.Errorf("unexpected package file name %s", base)
		}
		n := len(parts)
		name := strings.Join(parts[:n-3], "-")
		if planned[name] != "" {
			return nil, fmt.Errorf("package %s was selected twice", name)
		}
		planned[name] = parts[n-3] + "-" + parts[n-2]
	}
	return planned, nil
}

func samePackages(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for name, version := range a {
		if b[name] != version {
			return false
		}
	}
	return true
}

var errNothingNew = errors.New("nothing to update")

// checkPlan decides whether a package set is worth building. rejected is the set
// the user went back from, if any: it is not offered again until it changes.
func checkPlan(selected, rejected, planned map[string]string, compare func(a, b string) (int, error)) error {
	if samePackages(selected, planned) {
		return fmt.Errorf("%w: this system already has the latest packages", errNothingNew)
	}
	if rejected != nil && samePackages(rejected, planned) {
		return fmt.Errorf("%w: the latest packages are the ones you went back from; they are offered again when one of them changes", errNothingNew)
	}
	for _, name := range sortedKeys(planned) {
		version, old := planned[name], selected[name]
		if old == "" || old == version {
			continue
		}
		n, err := compare(version, old)
		if err != nil {
			return err
		}
		if n < 0 {
			return fmt.Errorf("repository would downgrade %s from %s to %s; choose a current coherent Arch source", name, old, version)
		}
	}
	return nil
}

func compareVersions(a, b string) (int, error) {
	out, err := output("vercmp", a, b)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}
