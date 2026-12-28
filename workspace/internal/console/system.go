//go:build linux

package console

import (
	"time"

	"goframework.io/desktop-ui/platform"
	paint2d "goframework.io/graphics-paint2d"
)

// Name is the window system's name, for desktop-ui's Options.Backend.
const Name = "console"

// System is the console's window system, for platform.Register: each
// window opened fills a screen, the first window the first output's, the
// next the next's; a window opened past them (a menu, a tooltip) is drawn
// nowhere.
type System struct {
	outputs []*Output
	shown   []*Surface
}

// NewSystem is the window system of outputs, a screen each.
func NewSystem(outputs ...*Output) *System { return &System{outputs: outputs} }

func (thisRef *System) Name() string              { return Name }
func (thisRef *System) Order() int                { return 1000 } // never chosen by itself
func (thisRef *System) Auto() bool                { return false }
func (thisRef *System) Backend() platform.Backend { return backend{thisRef} }

// Window is the surface on the first screen, nil before it is made.
func (thisRef *System) Window() *Surface {
	if len(thisRef.shown) == 0 {
		return nil
	}
	return thisRef.shown[0]
}

// Windows are the surfaces on the screens, in the outputs' order.
func (thisRef *System) Windows() []*Surface { return thisRef.shown }

type backend struct{ system *System }

func (thisRef backend) Name() string               { return Name }
func (thisRef backend) Caps() platform.BackendCaps { return 0 } // no desktop, nothing placed

func (thisRef backend) NewSurface(options platform.WindowOptions) (platform.Surface, error) {
	system := thisRef.system
	if len(system.shown) >= len(system.outputs) || options.Popup {
		return platform.NewOffscreen(options), nil
	}
	output := system.outputs[len(system.shown)]
	width, height := output.Size()
	options.Width, options.Height, options.Scale = width, height, 1
	options.Decorations = platform.DecorationsNone
	surface := &Surface{Offscreen: platform.NewOffscreen(options), output: output, wake: make(chan struct{}, 1)}
	system.shown = append(system.shown, surface)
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
