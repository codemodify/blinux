// system-config shows and changes the settings of this machine from a terminal.
package main

import (
	"fmt"
	"os"

	"github.com/codemodify/baselinelinux/system-config/open"
	"goframework.io/cliflags"
)

type globalFlags struct {
	JSON    bool `flagName:"json" flagDescription:"Write JSON, for other programs"`
	Yes     bool `flagName:"yes" flagShortName:"y" flagDescription:"Do not ask for confirmation, and keep a change that could cut off access"`
	Replace bool `flagName:"replace" flagDescription:"Replace what someone changed outside this tool"`
}

type showFlags struct {
	What string `argName:"what" flagDescription:"An area, or area/section, or area/section/name"`
}
type watchFlags struct {
	What string `argName:"what" flagRequired:"true" flagDescription:"An area, or area/section, or area/section/name"`
}
type choicesFlags struct {
	What  string `argName:"what" flagRequired:"true" flagDescription:"An area, or area/section"`
	Field string `argName:"setting" flagRequired:"true" flagDescription:"The setting"`
}
type setFlags struct {
	What   string   `argName:"what" flagRequired:"true" flagDescription:"An area, or area/section, or area/section/name"`
	Values []string `argName:"values" flagRequired:"true" flagDescription:"setting=value, one or more. A password is asked for, or read from standard input with password=-"`
}
type doFlags struct {
	What   string   `argName:"what" flagRequired:"true" flagDescription:"An area, or area/section, or area/section/name"`
	Action string   `argName:"action" flagRequired:"true" flagDescription:"What to do; 'show' lists what is possible"`
	Values []string `argName:"values" flagDescription:"name=value, what the action needs to know"`
}
type undoFlags struct {
	ID string `argName:"number" flagDescription:"The change, from 'history'; the newest when left out"`
}
type fileFlags struct {
	File string `argName:"file" flagRequired:"true" flagDescription:"The saved setup"`
}

func commands() (*cliflags.Command, error) {
	root := &cliflags.Command{Name: "system-config", Description: "Show and change the settings of this machine", Flags: &globalFlags{},
		Examples: []string{"system-config show time", "system-config set time zone=Europe/Paris", "system-config do network/wifi/Home join", "system-config undo"},
		Handler:  with(func(c *cli, _ *cliflags.Invocation) error { return c.show("") })}
	err := root.AddCommand(
		&cliflags.Command{Name: "show", Description: "Show settings, and what can be done", Flags: &showFlags{},
			Handler: with(func(c *cli, i *cliflags.Invocation) error { return c.show(i.Flags.(*showFlags).What) })},
		&cliflags.Command{Name: "watch", Description: "Show settings, then each change to them, whoever makes it", Flags: &watchFlags{},
			Handler: with(func(c *cli, i *cliflags.Invocation) error { return c.watch(i.Flags.(*watchFlags).What) })},
		&cliflags.Command{Name: "choices", Description: "List the values a setting can have", Flags: &choicesFlags{},
			Handler: with(func(c *cli, i *cliflags.Invocation) error {
				f := i.Flags.(*choicesFlags)
				return c.choices(f.What, f.Field)
			})},
		&cliflags.Command{Name: "set", Description: "Change settings", Flags: &setFlags{},
			Handler: with(func(c *cli, i *cliflags.Invocation) error {
				f := i.Flags.(*setFlags)
				return c.change(f.What, "", f.Values)
			})},
		&cliflags.Command{Name: "do", Description: "Do something, such as joining a network", Flags: &doFlags{},
			Handler: with(func(c *cli, i *cliflags.Invocation) error {
				f := i.Flags.(*doFlags)
				return c.change(f.What, f.Action, f.Values)
			})},
		&cliflags.Command{Name: "keep", Description: "Keep a change that would otherwise be reversed",
			Handler: with(func(c *cli, _ *cliflags.Invocation) error { return c.service.Keep(c.ctx) })},
		&cliflags.Command{Name: "undo", Description: "Reverse a change", Flags: &undoFlags{},
			Handler: with(func(c *cli, i *cliflags.Invocation) error { return c.undo(i.Flags.(*undoFlags).ID) })},
		&cliflags.Command{Name: "history", Description: "List the changes that were made",
			Handler: with(func(c *cli, _ *cliflags.Invocation) error { return c.history() })},
		&cliflags.Command{Name: "export", Description: "Save this machine's setup to a file, without passwords", Flags: &fileFlags{},
			Handler: with(func(c *cli, i *cliflags.Invocation) error { return c.export(i.Flags.(*fileFlags).File) })},
		&cliflags.Command{Name: "import", Description: "Bring this machine to a saved setup", Flags: &fileFlags{},
			Handler: with(func(c *cli, i *cliflags.Invocation) error { return c.load(i.Flags.(*fileFlags).File) })},
	)
	return root, err
}

func with(run func(*cli, *cliflags.Invocation) error) func(*cliflags.Invocation) error {
	return func(i *cliflags.Invocation) error {
		c := newCLI(*i.Globals.(*globalFlags))
		service, err := open.Settings(c.password)
		if err != nil {
			return err
		}
		c.service = service
		return run(c, i)
	}
}

func main() {
	if err := cliflags.Execute(commands); err != nil {
		fmt.Fprintln(os.Stderr, "system-config:", printable(err.Error()))
		os.Exit(1)
	}
}
