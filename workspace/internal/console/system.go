//go:build linux

package console

import (
	"time"

	"goframework.io/desktop-ui/platform"
	paint2d "goframework.io/graphics-paint2d"
)

// Name is the window system's name, for desktop-ui's Options.Backend.
const Name = "console"

// System is the console's window system, for platform.Register: its first
// window fills the screen and is shown on it; a window opened after it
// (a menu, a tooltip) is drawn nowhere.
type System struct {
	output *Output
	shown  *Surface
}

// NewSystem is the window system of output.
func NewSystem(output *Output) *System { return &System{output: output} }

func (thisRef *System) Name() string              { return Name }
func (thisRef *System) Order() int                { return 1000 } // never chosen by itself
func (thisRef *System) Auto() bool                { return false }
func (thisRef *System) Backend() platform.Backend { return backend{thisRef} }

// Window is the surface on the screen, nil before it is made.
func (thisRef *System) Window() *Surface { return thisRef.shown }

type backend struct{ system *System }

func (thisRef backend) Name() string               { return Name }
func (thisRef backend) Caps() platform.BackendCaps { return 0 } // no desktop, nothing placed

func (thisRef backend) NewSurface(options platform.WindowOptions) (platform.Surface, error) {
	if thisRef.system.shown != nil || options.Popup {
		return platform.NewOffscreen(options), nil
	}
	width, height := thisRef.system.output.Size()
	options.Width, options.Height, options.Scale = width, height, 1
	options.Decorations = platform.DecorationsNone
	surface := &Surface{Offscreen: platform.NewOffscreen(options), output: thisRef.system.output, wake: make(chan struct{}, 1)}
	thisRef.system.shown = surface
	return surface, nil
}

// Surface is the window on the screen: desktop-ui's offscreen window,
// whose frames are shown by the Output, and which sleeps until it is
// woken (Application.Post wakes it).
type Surface struct {
	*platform.Offscreen
	output *Output
	wake   chan struct{}
}

func (thisRef *Surface) Present(dirty []paint2d.Rect) error {
	thisRef.Offscreen.Present(dirty)
	thisRef.output.Show(thisRef.Buffer(), dirty)
	return nil
}

func (thisRef *Surface) Resize(int, int) error { return nil } // it is the screen's size

// Inject gives the window an event, on the UI goroutine.
func (thisRef *Surface) Inject(event platform.Event) {
	thisRef.Offscreen.Inject(event)
	thisRef.Wake()
}

func (thisRef *Surface) Wake() {
	thisRef.Offscreen.Wake()
	select {
	case thisRef.wake <- struct{}{}:
	default:
	}
}

// Wait sleeps until woken or timeout (< 0: until woken).
func (thisRef *Surface) Wait(timeout time.Duration) bool {
	if timeout == 0 {
		return false
	}
	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-thisRef.wake:
		return true
	case <-timer:
		return false
	}
}
