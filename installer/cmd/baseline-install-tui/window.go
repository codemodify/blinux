package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/codemodify/baselinelinux/installer/install"
	"github.com/codemodify/baselinelinux/system-config/form"
	"github.com/codemodify/baselinelinux/system-config/settings"
	ui "goframework.io/terminal-ui"
	widgets "goframework.io/terminal-ui-widgets"
)

type window struct {
	distro  install.Distro
	machine install.Machine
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
		c, err := w.machine.Choices()
		w.app.Do(func() {
			w.root.Clear()
			switch {
			case err != nil:
				w.say("The installer can not look at this machine: " + err.Error())
			case len(c.Disks) == 0:
				w.say(fmt.Sprintf("There is no disk to install to. %s needs a disk of at least %d GiB that is not in use.", w.distro.Name, w.distro.MinimumDisk()))
			default:
				w.questions(c)
			}
		})
	})
}

func (w *window) say(text string) {
	l := widgets.NewLabel(text)
	l.SetWrap(true)
	w.root.Add(l, widgets.NewButton("Quit to a terminal", w.app.Quit))
}

func (w *window) questions(c install.Choices) {
	f := form.New(install.Questions(w.distro, c))
	f.OnChoose = func(field, value string) {
		if field == "keyboard" {
			if err := w.machine.Keyboard(value); err != nil {
				widgets.Notify(w.app, "This keyboard can not be used yet: "+err.Error(), widgets.Warning)
			}
		}
	}
	f.SetLabelWidth(24)
	f.SetButtons("Install…", "Quit")
	f.OnCancel(w.app.Quit)
	f.OnValidate(func(map[string]any) error {
		var problems []error
		for _, p := range install.Check(f.Settings()) {
			var known *settings.Error
			if errors.As(p, &known) {
				problems = append(problems, widgets.FieldError(known.Field, errors.New(known.Message)))
			}
		}
		return errors.Join(problems...)
	})
	f.OnSubmit(func(map[string]any) {
		v := f.Settings()
		disk, _ := settings.FindOption(c.Disks, v["disk"])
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
		err := w.machine.Install(context.Background(), v, progress.Add)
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
						if err := w.machine.Restart(); err != nil {
							widgets.Alert(w.app, "Restart", err.Error(), nil)
						}
					}
				}, widgets.PrimaryButton(1))
		})
	})
}
