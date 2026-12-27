package screen

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/codemodify/blinux/workspace/wsapi"
	ui "goframework.io/terminal-ui"
)

// The side rail (Workspace ▸ Side rail; Settings.ShowRail): left of the
// desk, the workspaces and their windows with their states, the focused
// window's git branch, and the projects; a click on a line shows, focuses
// or opens it.

// railWidth is the rail's width, its border included.
const railWidth = 26

// rail is the side rail.
type rail struct {
	ui.Node
	screen   *Screen
	lines    []railLine // as last painted
	projects []wsapi.Project
	fetched  time.Time
}

// railLine is a line of the rail, and what a click on it does.
type railLine struct {
	text  string
	style ui.Style
	click func()
}

func (thisRef *rail) Measure(constraints ui.Constraints) ui.Size {
	return ui.Size{Width: min(railWidth, constraints.Max.Width), Height: constraints.Max.Height}
}

// build makes the rail's lines from the screen's state.
func (thisRef *rail) build(theme *ui.Theme) []railLine {
	s := thisRef.screen
	var lines []railLine
	head := func(text string) { lines = append(lines, railLine{text: text, style: theme.TitleFocused}) }
	head("Workspaces")
	for _, workspace := range s.state.Workspaces {
		id := workspace.ID
		style := theme.Text
		mark := "  "
		if id == s.state.Current {
			style, mark = theme.ControlFocused, "▸ "
		}
		lines = append(lines, railLine{text: mark + workspace.Name, style: style, click: func() {
			s.leaveHome()
			s.call(func(ctx context.Context) error { return s.options.Workspaces.Show(ctx, id) })
		}})
		for _, window := range workspace.Windows {
			window := window
			text := "    " + s.label(window)
			if window.Minimised {
				text = "    (" + s.label(window) + ")"
			}
			style := theme.Text
			if mark, markStyle, ok := stateMark(theme, window.State); ok {
				text = "   " + mark + strings.TrimPrefix(text, "    ")
				style = markStyle
			}
			if window.ID == workspace.Focus && id == s.state.Current {
				style = theme.SelectionFocused
			}
			lines = append(lines, railLine{text: text, style: style, click: func() { s.leaveHome(); s.focus(window.ID) }})
		}
	}
	if window, ok := s.focused(); ok {
		if p := s.panes[window.Session]; p != nil {
			if branch := gitBranch(s.windowFolder(window, p)); branch != "" {
				lines = append(lines, railLine{})
				head("Git")
				lines = append(lines, railLine{text: "  " + branch, style: theme.Text})
			}
		}
	}
	if len(thisRef.projects) > 0 {
		lines = append(lines, railLine{})
		head("Projects")
		for _, project := range thisRef.projects {
			project := project
			lines = append(lines, railLine{text: "  " + project.Name, style: theme.Text, click: func() { s.openProject(project) }})
		}
	}
	return lines
}

// Paint draws the lines, cut to the rail, and its border on the right.
func (thisRef *rail) Paint(painter *ui.Painter) {
	theme := painter.Theme()
	size := painter.Size()
	thisRef.fetch()
	thisRef.lines = thisRef.build(theme)
	room := size.Width - 1
	for y, line := range thisRef.lines {
		if y >= size.Height {
			break
		}
		text := line.text
		if painter.Width(text) > room {
			text = cut(painter, text, room)
		}
		if text != "" {
			painter.Text(0, y, text, line.style)
		}
	}
	for y := range size.Height {
		painter.Text(size.Width-1, y, "│", theme.Border)
	}
}

// fetch asks the daemon for the projects, now and then.
func (thisRef *rail) fetch() {
	if time.Since(thisRef.fetched) < 30*time.Second || thisRef.screen.options.Workspaces == nil {
		return
	}
	thisRef.fetched = time.Now()
	fetch(thisRef.screen, func(ctx context.Context) ([]wsapi.Project, error) {
		return thisRef.screen.options.Workspaces.Projects(ctx)
	}, func(projects []wsapi.Project) {
		if len(projects) > 8 {
			projects = projects[:8]
		}
		thisRef.projects = projects
		thisRef.Invalidate()
	})
}

func (thisRef *rail) Handle(event ui.Event) bool {
	mouse, ok := event.(ui.Mouse)
	if !ok || mouse.Action != ui.MousePress || mouse.Button != ui.MouseLeft {
		return false
	}
	if y := mouse.Point.Y; y >= 0 && y < len(thisRef.lines) && thisRef.lines[y].click != nil {
		thisRef.lines[y].click()
	}
	return true
}

// gitBranch is the branch of the git repository holding folder, its commit
// when none is checked out; "" outside one.
func gitBranch(folder string) string {
	for folder != "" {
		dot := filepath.Join(folder, ".git")
		if info, err := os.Stat(dot); err == nil {
			if !info.IsDir() { // a worktree: "gitdir: path"
				text, _ := os.ReadFile(dot)
				dot = strings.TrimSpace(strings.TrimPrefix(string(text), "gitdir:"))
				if !filepath.IsAbs(dot) {
					dot = filepath.Join(folder, dot)
				}
			}
			head, err := os.ReadFile(filepath.Join(dot, "HEAD"))
			if err != nil {
				return ""
			}
			text := strings.TrimSpace(string(head))
			if ref, ok := strings.CutPrefix(text, "ref: refs/heads/"); ok {
				return ref
			}
			return "at " + text[:min(len(text), 7)]
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			break
		}
		folder = parent
	}
	return ""
}

// toggleRail shows or hides the rail, kept in the settings.
func (thisRef *Screen) toggleRail() {
	thisRef.setSettings(func(s *wsapi.Settings) { s.ShowRail = !s.ShowRail })
}

// showRail puts the rail left of the desk, or takes it away, as the
// settings say.
func (thisRef *Screen) showRail() {
	wanted := thisRef.state.Settings.ShowRail
	has := len(thisRef.middle.Children()) == 2
	if wanted == has {
		if has {
			thisRef.rail.Invalidate()
		}
		return
	}
	thisRef.middle.Clear()
	if wanted {
		thisRef.middle.Add(thisRef.rail, thisRef.desk)
	} else {
		thisRef.middle.Add(thisRef.desk)
	}
}
