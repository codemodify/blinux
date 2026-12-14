package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/codemodify/baselinelinux/system-config/form"
	"github.com/codemodify/baselinelinux/system-config/settings"
	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
)

type window struct {
	distro  distro
	machine machine
	app     *ui.App
	root    *ui.Flex
	busy    bool
}

func (w *window) run(options ui.Options) error {
	w.app = ui.New(options)
	w.start()
	return w.app.Run(w.root)
}

func (w *window) start() {
	w.root = ui.Column(widgets.NewLabel("Looking at this machine…"))
	w.root.SetBorder(true, "Install "+w.distro.Name)
	w.root.SetPadding(ui.Edges{Left: 2, Right: 2, Top: 1})
	w.root.SetHeight(ui.Fill(1))
	// An installation that has begun must not be stopped by a key.
	w.app.AddCommand(ui.Command{Name: "install.quit", Title: "Quit", Keys: []string{"f10", "ctrl+q", "ctrl+c"}, Run: func() {
		if !w.busy {
			w.app.Quit()
		}
	}})
	w.app.Go(func(context.Context) {
		disks, keyboards, languages, zones, err := w.machine.choices()
		w.app.Do(func() {
			w.root.Clear()
			switch {
			case err != nil:
				w.say("The installer can not look at this machine: " + err.Error())
			case len(disks) == 0:
				w.say(fmt.Sprintf("There is no disk to install to. %s needs a disk of at least %d GiB that is not in use.", w.distro.Name, w.distro.minimumDisk()))
			default:
				w.questions(disks, keyboards, languages, zones)
			}
		})
	})
}

func (w *window) say(text string) {
	l := widgets.NewLabel(text)
	l.SetWrap(true)
	w.root.Add(l, widgets.NewButton("Quit to a terminal", w.app.Quit))
}

var validUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}$`)
var validHostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func (w *window) questions(disks, keyboards, languages, zones []settings.Option) {
	start := settings.Values{"keyboard": "us", "language": w.distro.Defaults.Language, "timezone": "UTC", "hostname": w.distro.Defaults.Hostname, "encrypt": settings.On}
	if len(disks) == 1 {
		start["disk"] = disks[0].Value
	}
	f := form.New([]settings.Field{
		{ID: "keyboard", Title: "Keyboard", Kind: settings.Choice, Required: true, Options: keyboards, Help: "Used at once, also for the password below"},
		{ID: "language", Title: "Language", Kind: settings.Choice, Required: true, Options: languages},
		{ID: "timezone", Title: "Time zone", Kind: settings.Choice, Required: true, Options: zones},
		{ID: "hostname", Title: "Name of this machine", Kind: settings.Text, Required: true},
		{ID: "user", Title: "Your user name", Kind: settings.Text, Required: true, Help: "Lowercase letters and digits. This user administers the machine"},
		{ID: "password", Title: "Password", Kind: settings.Secret, Required: true},
		{ID: "again", Title: "Password again", Kind: settings.Secret, Required: true},
		{ID: "disk", Title: "Disk", Kind: settings.Choice, Required: true, Options: disks, Help: "Everything on it is erased"},
		{ID: "encrypt", Title: "Encrypt the disk", Kind: settings.Choice, Required: true, Options: settings.Titled(settings.On, "Yes", settings.Off, "No"), Help: "Protects your files if the machine is lost. Asks for your password at each start; nobody can recover the files without it"},
	}, start)
	f.OnChoose = func(field, value string) {
		if field == "keyboard" {
			if err := w.machine.keyboard(value); err != nil {
				widgets.Notify(w.app, "This keyboard can not be used yet: "+err.Error(), widgets.Warning)
			}
		}
	}
	f.SetLabelWidth(24)
	f.SetButtons("Install…", "Quit")
	f.OnCancel(w.app.Quit)
	f.OnValidate(func(map[string]any) error {
		v := f.Settings()
		var problems []error
		if !validHostname.MatchString(v["hostname"]) {
			problems = append(problems, widgets.FieldError("hostname", errors.New("letters, digits and hyphens, and no hyphen at an end")))
		}
		if !validUser.MatchString(v["user"]) || v["user"] == "root" {
			problems = append(problems, widgets.FieldError("user", errors.New("start with a lowercase letter; then lowercase letters, digits, _ and -")))
		}
		if v["password"] != v["again"] {
			problems = append(problems, widgets.FieldError("again", errors.New("the passwords differ")))
		}
		return errors.Join(problems...)
	})
	f.OnSubmit(func(map[string]any) {
		v := f.Settings()
		disk, _ := settings.FindOption(disks, v["disk"])
		widgets.Confirm(w.app, "Erase this disk?", disk.Label()+"\n\nEverything on this disk is erased and "+w.distro.Name+" is installed. This can not be undone.",
			[]string{"Cancel", "Erase and install"}, func(i int) {
				if i == 1 {
					w.install(v)
				}
			}, widgets.DefaultButton(0))
	})
	f.SetHeight(ui.Fill(1))
	w.root.Add(f)
	ui.NodeOf(f.Items()[0].Field()).Focus()
}

func (w *window) install(v settings.Values) {
	w.busy = true
	progress := form.ShowProgress(w.app, "Installing. This takes some minutes", "Please wait")
	progress.Button.SetDisabled(true)
	progress.OnCancel(func() {})
	w.app.Go(func(context.Context) {
		err := w.machine.install(context.Background(), v, progress.Add)
		w.app.Do(func() {
			w.busy = false
			progress.Button.SetDisabled(false)
			progress.OnCancel(progress.Close)
			if err != nil {
				progress.Finish("The installation stopped")
				widgets.Alert(w.app, "The installation stopped", "The messages behind this window say why. Nothing starts from the disk yet; you can try again.", nil)
				return
			}
			progress.Finish("Installed")
			widgets.Confirm(w.app, "Installed", w.distro.Name+" is installed. Remove the installer medium when the machine restarts, then log in as "+v["user"]+".",
				[]string{"Later", "Restart now"}, func(i int) {
					if i == 1 {
						if err := w.machine.restart(); err != nil {
							widgets.Alert(w.app, "Restart", err.Error(), nil)
						}
					}
				}, widgets.PrimaryButton(1))
		})
	})
}
