package sandbox

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// An app may read the desktop's appearance (dark or light, accent, contrast) and hear
// when it changes. The portal's other parts stay closed: it would take the app for one
// that runs outside a sandbox.
const portalName = "org.freedesktop.portal.Desktop"
const portalPath = "/org/freedesktop/portal/desktop"

var lookRules = []string{
	"--call=" + portalName + "=org.freedesktop.portal.Settings.*@" + portalPath,
	"--broadcast=" + portalName + "=org.freedesktop.portal.Settings.*@" + portalPath,
}

// An app that may use the screen may also put an icon in the desktop's tray. The
// desktop's tray calls the app back at its own address: an app has no bus name of
// its own to take for it.
var trayRules = []string{"--talk=org.kde.StatusNotifierWatcher"}

// An app that may use the screen may also see it: share it in a call, record it. The
// desktop keeps nobody from that. The portal answers through a request and a session
// of the app's own, and hands over the pictures itself, so no sound or camera comes
// along with them.
var shareRules = []string{
	"--call=" + portalName + "=org.freedesktop.portal.ScreenCast.*@" + portalPath,
	"--call=" + portalName + "=org.freedesktop.DBus.Properties.Get@" + portalPath,
	"--call=" + portalName + "=org.freedesktop.portal.Request.Close@" + portalPath + "/request/*",
	"--broadcast=" + portalName + "=org.freedesktop.portal.Request.Response@" + portalPath + "/request/*",
	"--call=" + portalName + "=org.freedesktop.portal.Session.Close@" + portalPath + "/session/*",
	"--broadcast=" + portalName + "=org.freedesktop.portal.Session.Closed@" + portalPath + "/session/*",
}

// prefersDark asks the desktop. Without an answer the app keeps its own look.
func prefersDark() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "busctl", "--user", "--timeout=2", "call", portalName, portalPath,
		"org.freedesktop.portal.Settings", "Read", "ss", "org.freedesktop.appearance", "color-scheme").Output()
	return err == nil && strings.HasSuffix(strings.TrimSpace(string(out)), " u 1")
}

// writeLook makes the settings folder for GTK 3, which only asks the desktop when it
// may use all of the portal.
func writeLook(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "gtk-3.0"), 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "gtk-3.0/settings.ini"), []byte("[Settings]\ngtk-application-prefer-dark-theme=1\n"), 0644)
}

// appID is a name that belongs to one app: at least three parts.
var appID = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*){2,}$`)

// ownNames are the bus names of a sandbox's apps. An app's entry carries its name, as
// the desktop's rules ask; those of the desktop itself are never given away.
func ownNames(entries []desktopEntry) []string {
	var names []string
	for _, e := range entries {
		id := strings.TrimSuffix(e.file, ".desktop")
		if !appID.MatchString(id) || strings.HasPrefix(strings.ToLower(id), "org.freedesktop.") {
			continue
		}
		names = append(names, id+".*")
	}
	return names
}

// usesGTK finds GTK in a sandbox. Its apps refuse to start on a bus where they can
// not take their name.
func usesGTK(path string) bool {
	root, err := os.OpenRoot(path)
	if err != nil {
		return false
	}
	defer root.Close()
	for _, pattern := range []string{"usr/lib/libgtk-3.so*", "usr/lib/libgtk-4.so*"} {
		if found, _ := fs.Glob(root.FS(), pattern); len(found) > 0 {
			return true
		}
	}
	return false
}
