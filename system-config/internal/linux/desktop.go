package linux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/codemodify/baselinelinux/system-config/engine"
	"github.com/codemodify/baselinelinux/system-config/settings"
)

// desktop is the program that draws the screens and reads the mouse and keyboard.
// Screens and input belong to the person who is logged in, and only exist while
// their desktop runs.
type desktop interface {
	screens(ctx context.Context) ([]screen, error)
	input(ctx context.Context) (input, error)
	// idles reports whether it can lock and darken when nobody is there.
	idles() bool
	// animates reports whether it has effects, such as windows that fade in.
	animates() bool
	// show makes now so at once, and all of it at every later start.
	show(ctx context.Context, all, now wanted, replace bool) error
}

type screen struct {
	Name  string   // the socket: eDP-1, DP-2
	Model string   // the same wherever it is plugged in; "" when not known
	Modes []string // 1920x1080@60.00
	screenSetup
}

type screenSetup struct {
	On       bool    `json:"on"`
	Mode     string  `json:"mode"`
	Scale    float64 `json:"scale"`
	X        int     `json:"x"`
	Y        int     `json:"y"`
	Rotation int     `json:"rotation"` // quarter turns
}

// key names a screen in the saved settings.
func (s screen) key() string {
	if s.Model != "" {
		return "desc:" + s.Model
	}
	return s.Name
}

type input struct {
	Speed       float64 `json:"speed"` // -1 to 1
	Flat        bool    `json:"flat"`  // the same distance at any speed
	LeftHanded  bool    `json:"left_handed"`
	Natural     bool    `json:"natural"`
	PadTap      bool    `json:"pad_tap"`
	PadNatural  bool    `json:"pad_natural"`
	PadQuiet    bool    `json:"pad_quiet"` // off while typing
	RepeatRate  int     `json:"repeat_rate"`
	RepeatDelay int     `json:"repeat_delay"`
	NumLock     bool    `json:"num_lock"`
	// Languages can be typed in besides those of the machine's keyboard.
	Languages []string `json:"languages,omitempty"`

	touchpad bool
	known    []typed // the languages there are; none where the desktop has no choice
}

// typed is a language to type in, as the desktop calls it and as people do.
type typed struct{ ID, Name string }

// wanted is what was set with this tool. What was never set stays the desktop's.
type wanted struct {
	Screens map[string]screenSetup `json:"screens,omitempty"`
	Input   *input                 `json:"input,omitempty"`
	Idle    *idle                  `json:"idle,omitempty"`
	Effects *effects               `json:"effects,omitempty"`
}

// effects are how windows come and go. The cube turns between workspaces in the place of
// sliding.
type effects struct {
	Fade   bool `json:"fade"`   // windows that come are faded in
	Slide  bool `json:"slide"`  // workspaces slide sideways
	Cube   bool `json:"cube"`   // workspaces turn as the sides of a cube
	Wobbly bool `json:"wobbly"` // a window that is dragged wobbles
	// Vertical turns the cube up and down: the next workspace comes from below.
	Vertical bool `json:"vertical,omitempty"`
}

// usualEffects hold until something else is set; they are the desktop's own.
var usualEffects = effects{Fade: true, Slide: true}

// idle is what happens when nobody touches the machine, in minutes; 0 is never.
type idle struct {
	Lock int `json:"lock"`
	Dark int `json:"dark"`
}

// usualIdle holds until something else is set.
var usualIdle = idle{Lock: 10, Dark: 15}

func (h *Host) wantedFile() string { return filepath.Join(h.State, "desktop.json") }

func (h *Host) wanted() (wanted, error) {
	w := wanted{}
	text, err := os.ReadFile(h.wantedFile())
	if err == nil {
		if err = json.Unmarshal(text, &w); err != nil {
			return w, fmt.Errorf("%s: %w", h.wantedFile(), err)
		}
	} else if !os.IsNotExist(err) {
		return w, err
	}
	if w.Screens == nil {
		w.Screens = map[string]screenSetup{}
	}
	return w, nil
}

// want adds to what is saved, and shows what was added.
func (h *Host) want(ctx context.Context, d desktop, replace bool, now wanted) error {
	old, err := h.wanted()
	if err != nil {
		return err
	}
	w := wanted{Screens: maps.Clone(old.Screens), Input: old.Input, Idle: old.Idle, Effects: old.Effects}
	maps.Copy(w.Screens, now.Screens)
	if now.Input != nil {
		w.Input = now.Input
	}
	if now.Idle != nil {
		w.Idle = now.Idle
	}
	if now.Effects != nil {
		w.Effects = now.Effects
	}
	if err = d.show(ctx, w, now, replace); err != nil {
		var known *settings.Error
		if errors.As(err, &known) && known.Code == settings.ByHand {
			return err
		}
		// What was refused must not be tried again at the next start.
		return errors.Join(err, d.show(ctx, old, wanted{}, true))
	}
	text, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}
	return engine.WriteFile(h.wantedFile(), append(text, '\n'), 0o600)
}

// size is the screen's width and height as windows see it.
func (s screenSetup) size() (int, int) {
	var width, height int
	fmt.Sscanf(s.Mode, "%dx%d", &width, &height)
	if s.Rotation%2 == 1 {
		width, height = height, width
	}
	if s.Scale > 0 {
		width, height = int(float64(width)/s.Scale+0.5), int(float64(height)/s.Scale+0.5)
	}
	return width, height
}

// Scales are multiples of 1/120, the steps Wayland has.
const scaleStep = 120

// scales are those a resolution divides into whole points with. Others blur.
func scales(mode string) []int {
	var width, height int
	if n, _ := fmt.Sscanf(mode, "%dx%d", &width, &height); n != 2 {
		return []int{scaleStep}
	}
	var out []int
	for s := scaleStep; s <= 3*scaleStep; s++ {
		// Less than this is too small for the windows of a desktop.
		if width*scaleStep%s == 0 && height*scaleStep%s == 0 && (s == scaleStep || min(width, height)*scaleStep/s >= 480) {
			out = append(out, s)
		}
	}
	return out
}

func percent(scale int) string { return strconv.Itoa((scale*100 + scaleStep/2) / scaleStep) }

func steps(scale float64) int { return int(scale*scaleStep + 0.5) }

func nearest(all []int, scale float64) int {
	want := steps(scale)
	return slices.MinFunc(all, func(a, b int) int { return max(a-want, want-a) - max(b-want, want-b) })
}

// modeTitle writes 1920x1080@59.94 for people.
func modeTitle(mode string) string {
	size, rate, _ := strings.Cut(mode, "@")
	width, height, _ := strings.Cut(size, "x")
	return fmt.Sprintf("%s × %s, %s Hz", width, height, strings.TrimSuffix(strings.TrimRight(rate, "0"), "."))
}

// settled waits until the screens show what was asked. A screen that can not do
// it is left as it was, without an error from the desktop.
func settled(ctx context.Context, d desktop, w wanted) error {
	for try := 0; ; try++ {
		all, err := d.screens(ctx)
		if err != nil {
			return err
		}
		wrong := ""
		for _, s := range all {
			if asked, ok := w.Screens[s.key()]; ok && (asked.On != s.On || asked.On && (asked.Mode != s.Mode || math.Abs(asked.Scale-s.Scale) > 0.01)) {
				wrong = s.Name
			}
		}
		if wrong == "" {
			return nil
		}
		if try == settleTries {
			return settings.Errorf("", "%s did not accept this", wrong)
		}
		time.Sleep(settleWait)
	}
}

const settleTries = 20

var settleWait = 150 * time.Millisecond
