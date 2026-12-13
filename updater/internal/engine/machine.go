package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// machineSettings are the answers a new installation starts with. Later they are
// changed with system-config.
type machineSettings struct{ Hostname, Language, Keyboard, Zone string }

var (
	validHostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	validKeyboard = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.+-]*$`)
	validZone     = regexp.MustCompile(`^[A-Za-z0-9+_-]+(/[A-Za-z0-9+_-]+)*$`)
)

// check runs before anything is erased. root is a system with the choices.
func (m machineSettings) check(root string) error {
	if !validHostname.MatchString(m.Hostname) {
		return errors.New("a machine name has 1 to 63 letters, digits and hyphens, and no hyphen at an end")
	}
	zone, err := os.Stat(filepath.Join(root, "usr/share/zoneinfo", m.Zone))
	if !validZone.MatchString(m.Zone) || err != nil || !zone.Mode().IsRegular() {
		return fmt.Errorf("unknown time zone %q", m.Zone)
	}
	if m.Language != "C.UTF-8" {
		supported, err := os.ReadFile(filepath.Join(root, "usr/share/i18n/SUPPORTED"))
		if err != nil {
			return err
		}
		if !strings.Contains("\n"+string(supported), "\n"+m.Language+" UTF-8") || strings.ContainsAny(m.Language, " \n") {
			return fmt.Errorf("unknown language %q", m.Language)
		}
	}
	found := false
	if validKeyboard.MatchString(m.Keyboard) {
		err = filepath.WalkDir(filepath.Join(root, "usr/share/kbd/keymaps"), func(_ string, d fs.DirEntry, err error) error {
			if err == nil && (d.Name() == m.Keyboard+".map.gz" || d.Name() == m.Keyboard+".map") {
				found = true
				return fs.SkipAll
			}
			return err
		})
	}
	if err != nil || !found {
		return fmt.Errorf("unknown keyboard layout %q", m.Keyboard)
	}
	return nil
}

func (m machineSettings) write(root string) error {
	for name, content := range map[string]string{
		"hostname": m.Hostname, "locale.conf": "LANG=" + m.Language, "vconsole.conf": "KEYMAP=" + m.Keyboard,
	} {
		if err := durableWrite(filepath.Join(root, "etc", name), []byte(content+"\n"), 0644); err != nil {
			return err
		}
	}
	link := filepath.Join(root, "etc/localtime")
	if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Symlink("../usr/share/zoneinfo/"+m.Zone, link)
}
