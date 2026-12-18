package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The defaults a program set in the sandbox, as App Katalog does for an app the
// person made the default for its files, become the desktop's, for the entries the
// sandbox shows there. The desktop's other defaults are kept.

// sandboxDefaults reads [Default Applications] of the sandbox's mimeapps.list: each
// type's first entry.
func sandboxDefaults(home string) map[string]string {
	defaults := map[string]string{}
	root, err := os.OpenRoot(home)
	if err != nil {
		return defaults
	}
	defer root.Close()
	b, err := readWithin(root, ".config/mimeapps.list")
	if err != nil {
		return defaults
	}
	group := ""
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			group = line
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if group != "[Default Applications]" || !ok || strings.HasPrefix(line, "#") {
			continue
		}
		first, _, _ := strings.Cut(value, ";")
		if first = strings.TrimSpace(first); entryName.MatchString(first) {
			defaults[strings.TrimSpace(key)] = first
		}
	}
	return defaults
}

func configHome() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config"), nil
}

// editDefaults makes want's entries the defaults of their types in the mimeapps.list at
// path, first in each list, and takes every other entry whose name starts with mine
// away from the defaults.
func editDefaults(path, mine string, want map[string]string) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(b) == 0 && len(want) == 0 {
		return nil
	}
	left := map[string]string{}
	for k, v := range want {
		left[k] = v
	}
	var lines, out []string
	if len(b) > 0 {
		lines = strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	}
	group, found := "", false
	add := func() {
		if group != "[Default Applications]" {
			return
		}
		found = true
		types := make([]string, 0, len(left))
		for k := range left {
			types = append(types, k)
		}
		slices.Sort(types)
		for _, k := range types {
			out = append(out, k+"="+left[k]+";")
		}
		clear(left)
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			// New defaults go after the group's last line that is not blank.
			blank := 0
			for blank < len(out) && strings.TrimSpace(out[len(out)-1-blank]) == "" {
				blank++
			}
			tail := slices.Clone(out[len(out)-blank:])
			out = out[:len(out)-blank]
			add()
			out = append(out, tail...)
			group = trimmed
			out = append(out, line)
			continue
		}
		key, value, ok := strings.Cut(trimmed, "=")
		if group != "[Default Applications]" || !ok || strings.HasPrefix(trimmed, "#") {
			out = append(out, line)
			continue
		}
		key = strings.TrimSpace(key)
		var kept []string
		if e, ok := left[key]; ok {
			kept = append(kept, e)
			delete(left, key)
		}
		for _, each := range strings.Split(value, ";") {
			if each = strings.TrimSpace(each); each != "" && !strings.HasPrefix(each, mine) {
				kept = append(kept, each)
			}
		}
		if len(kept) > 0 {
			out = append(out, key+"="+strings.Join(kept, ";")+";")
		}
	}
	add()
	if !found && len(left) > 0 {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		group = "[Default Applications]"
		out = append(out, group)
		add()
	}
	text := strings.Join(out, "\n") + "\n"
	if text == string(b) || len(b) == 0 && len(out) == 0 {
		return nil
	}
	if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := path + ".tmp-" + token()
	if err = os.WriteFile(tmp, []byte(text), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
