// Command terminal-workspace-environmentd is the Terminal Workspace's
// daemon: it owns the workspaces, their windows and their layouts, and
// serves them to the screens (terminal-workspace-environment) over
// goframework's application protocol on a Unix socket in the user's
// runtime folder, which only the user reaches. Every window is a terminald
// session: terminald runs the programs, this daemon says where their
// windows go. The desk is saved in the state folder and comes back after a
// restart, a logout or a reboot, its windows' programs started again.
//
//	terminal-workspace-environmentd            # serve (a screen starts it when it does not answer)
//	terminal-workspace-environmentd --version
//
// A second one for the same user says so and ends with 3
// (ensure.ExitAnother).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/codemodify/blinux/workspace/internal/hooks"
	"github.com/codemodify/blinux/workspace/internal/model"
	"github.com/codemodify/blinux/workspace/internal/projects"
	"github.com/codemodify/blinux/workspace/internal/settingsfile"
	"github.com/codemodify/blinux/workspace/internal/wslink"
	"github.com/codemodify/blinux/workspace/wsapi"
	"github.com/codemodify/terminal/link"
	"github.com/codemodify/terminal/termapi"
	app "goframework.io/app-as-service-w-plugins"
	"goframework.io/app-plugin/client/ensure"
	logconfig "goframework.io/logging-config"
	"goframework.io/vfs"
	disk "goframework.io/vfs-source-disk"
	statefile "goframework.io/vfs-statefile"
)

// Version is the release's date (yyyy.mm.dd), set at build.
var Version = "dev"

// Config is the daemon's configuration.
type Config struct {
	// Listen are the addresses it serves: its Unix socket by default.
	Listen []string `json:"listen"`
	// Terminald is terminald's address; "": its socket for this user.
	Terminald string `json:"terminald,omitempty"`
	// ProjectFolders are where projects are looked for (folders with a
	// git repository or a .terminal-workspace file); none: the home
	// folder.
	ProjectFolders []string `json:"projectFolders,omitempty"`
}

// deskName is the desk's file in the state folder; projectsName the
// projects opened and the project files said yes to.
const (
	deskName     = "desk.json"
	projectsName = "projects.json"
)

func main() {
	app.AnswerVersion(wsapi.Daemon, Version)
	places, err := disk.UserPlaces(wsapi.Name)
	if err != nil {
		fail(err)
	}
	lock, err := disk.Single(context.Background(), wsapi.Name)
	if errors.Is(err, vfs.ErrLocked) {
		fmt.Fprintln(os.Stderr, wsapi.Daemon+": another one runs for this user")
		os.Exit(ensure.ExitAnother)
	} else if err != nil {
		fail(err)
	}
	defer lock.Unlock()

	var desk *model.Model
	var clients *app.Clients
	var saver *statefile.Saver
	var terminald *link.Link
	var latest wsapi.State // the desk as last changed, for the saver
	var latestLock sync.Mutex
	var events *hooks.Hooks
	var hooksLog *os.File
	app.Run(app.App[Config]{
		Name:    wsapi.Daemon,
		Version: Version,
		Config:  Config{Listen: []string{wslink.SocketAddress(places.Runtime)}},
		Logging: logconfig.Config{Level: logconfig.Info},
		Start: func(ctx context.Context, a *app.Context[Config]) error {
			for _, folder := range []string{places.State, places.Runtime} {
				if err := disk.MkdirAll(folder, 0o700); err != nil {
					return err
				}
			}
			state, err := disk.Create(places.State, 0o700)
			if err != nil {
				return err
			}
			saved, err := statefile.Load[wsapi.State](ctx, state, deskName)
			if err != nil {
				a.Log.Errorf("the saved desk: %v (an empty desk is used)", err)
			}
			saver = statefile.NewSaver(state, deskName, func() wsapi.State { latestLock.Lock(); defer latestLock.Unlock(); return latest },
				statefile.Delay(500*time.Millisecond),
				statefile.OnError(func(err error) { a.Log.Errorf("saving the desk: %v", err) }))
			if err := disk.MkdirAll(places.Logs, 0o700); err == nil {
				hooksLog, _ = os.OpenFile(filepath.Join(places.Logs, "hooks.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			}
			var hooksOut io.Writer
			if hooksLog != nil {
				hooksOut = hooksLog
			}
			events = hooks.New(filepath.Join(places.Config, "hooks"), a.Log.Errorf, hooksOut)
			before := saved // the desk as it was: a restart is no window opened
			config := a.Config()
			terminald, err = link.New(link.Options{Name: wsapi.Daemon, Version: Version, Address: config.Terminald,
				Sessions: func(list []termapi.Session) { desk.SetSessions(list) },
				Connected: func(up bool) {
					if up {
						a.Log.Infof("terminald answers")
					} else {
						a.Log.Infof("terminald went: reconnecting")
					}
				},
			})
			if err != nil {
				return err
			}
			// published and saved under the model's lock: in order
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			store := projects.New(projects.Options{Home: home, Roots: config.ProjectFolders,
				State: filepath.Join(places.State, projectsName), Layouts: filepath.Join(places.Config, "layouts")})
			address := ""
			for _, each := range config.Listen {
				if strings.HasPrefix(each, "unix://") {
					address = each
					break
				}
			}
			desk = model.New(model.Options{Sessions: terminald.API, Initial: saved, Projects: store, Address: address, Runner: runnerPath(),
				Chosen: func(chosen wsapi.Chosen) {
					if clients != nil {
						if _, err := clients.SetState(wsapi.ChosenState, chosen); err != nil {
							a.Log.Errorf("telling the programs: %v", err)
						}
					}
				},
				Changed: func(state wsapi.State) {
					events.Changed(before, state)
					before = state
					latestLock.Lock()
					latest = state
					latestLock.Unlock()
					saver.Changed()
					if clients != nil {
						if _, err := clients.SetState(wsapi.WorkspacesState, state); err != nil {
							a.Log.Errorf("telling the screens: %v", err)
						}
					}
				},
				Errorf: func(format string, args ...any) { a.Log.Errorf(format, args...) },
				SaveSettings: func(settings wsapi.Settings) error {
					return saveSettings(filepath.Join(places.Config, wsapi.SettingsFile), settings)
				},
			})
			if err := followSettings(ctx, places.Config, desk, a.Log.Errorf); err != nil {
				return err
			}
			first, _ := desk.Get(ctx)
			clients = app.NewClients(app.ClientsConfig{
				Listen:       config.Listen,
				LocalSockets: true, // the socket's folder is the user's alone
			}, app.Implement[wsapi.Workspaces](desk, wsapi.Version), app.Implement[wsapi.Programs](desk.Programs(), wsapi.Version))
			if _, err := clients.SetState(wsapi.WorkspacesState, first); err != nil {
				return err
			}
			if _, err := clients.SetState(wsapi.ChosenState, wsapi.Chosen{}); err != nil {
				return err
			}
			if err := clients.Start(ctx, app.Info{Name: a.Name, Version: a.Version}, a.LogPipe()); err != nil {
				return err
			}
			terminald.Start()
			a.Log.Infof("serving the desk at %v", clients.Listening())
			return nil
		},
		Stop: func(ctx context.Context, a *app.Context[Config]) error {
			clients.Stop(ctx)
			terminald.Close() // the sessions run on
			events.Close()
			if hooksLog != nil {
				hooksLog.Close()
			}
			return saver.Close(ctx)
		},
	}, nil)
}

// followSettings applies the settings' file now and at each change, made
// by hand too; a file that is missing or no settings is the defaults.
func followSettings(ctx context.Context, folder string, desk *model.Model, errorf func(string, ...any)) error {
	return settingsfile.Follow(ctx, folder, desk.UseSettings, errorf)
}

// saveSettings writes the settings' file, as a person would read and edit it.
func saveSettings(path string, settings wsapi.Settings) error {
	text, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return disk.WriteFile(path, append(text, '\n'), vfs.Mode(0o600))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, wsapi.Daemon+":", err)
	os.Exit(1)
}

// runnerPath is the screen's program, beside the daemon's or on the PATH,
// which runs the windows' commands (--run); "" when there is none.
func runnerPath() string {
	if self, err := os.Executable(); err == nil {
		beside := filepath.Join(filepath.Dir(self), wsapi.Name)
		if info, err := os.Stat(beside); err == nil && !info.IsDir() {
			return beside
		}
	}
	path, _ := exec.LookPath(wsapi.Name)
	return path
}
