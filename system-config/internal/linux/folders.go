package linux

import (
	"errors"
	"os"
	"path/filepath"
)

// folders are the well-known folders a person gets at their first login, and the
// standard file that tells programs where they are (user-dirs.dirs, which
// xdg-user-dirs would otherwise write). The desktop, templates and public folders
// point at the home itself, which the standard reads as having none.
var folders = []struct{ key, name string }{
	{"DESKTOP", ""}, {"DOWNLOAD", "Downloads"}, {"TEMPLATES", ""}, {"PUBLICSHARE", ""},
	{"DOCUMENTS", "Documents"}, {"MUSIC", "Music"}, {"PICTURES", "Pictures"}, {"VIDEOS", "Videos"},
}

// Folders makes the well-known folders and the file naming them, once: when the file
// is already there, whatever the person chose is left alone.
func Folders(home, config string) error {
	file := filepath.Join(config, "user-dirs.dirs")
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	text := "# The well-known folders, written once by system-config. Change a line to move one.\n"
	for _, f := range folders {
		value := "$HOME"
		if f.name != "" {
			value += "/" + f.name
			if err := os.MkdirAll(filepath.Join(home, f.name), 0o755); err != nil {
				return err
			}
		}
		text += "XDG_" + f.key + "_DIR=\"" + value + "\"\n"
	}
	if err := os.MkdirAll(config, 0o700); err != nil {
		return err
	}
	tmp := file + ".new"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}
