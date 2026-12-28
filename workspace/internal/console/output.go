//go:build linux

package console

import (
	"time"

	"github.com/codemodify/blinux/display/kms"
	paint2d "goframework.io/graphics-paint2d"
)

// Output shows a window's frames on a screen: each frame is copied into
// one of two pictures in the card's memory, which takes turns on the
// screen (double buffering), with the pointer drawn over it. Its methods
// are for one goroutine, the UI's.
type Output struct {
	card     *kms.Card
	screen   *kms.Screen
	pictures [2]*kms.Picture
	back     int       // the picture the next frame goes into
	stale    [2][]rect // what each picture lacks of the last frame
	marks    [2]rect   // where the pointer is drawn in each picture
	frame    *paint2d.Image
	active   bool // the session is in front: the card is ours
	waiting  bool // a picture is on its way to the screen
	flipped  chan struct{}
	Broken   chan error // the card is gone
	pointer  struct{ x, y int }
	pointing bool // the pointer is shown
}

type rect struct{ x0, y0, x1, y1 int }

func (thisRef rect) empty() bool { return thisRef.x1 <= thisRef.x0 || thisRef.y1 <= thisRef.y0 }

// NewOutput shows pictures on screen, of card; active tells whether the
// session is in front now.
func NewOutput(card *kms.Card, screen *kms.Screen, active bool) (*Output, error) {
	outputs, err := NewOutputs(card, []*kms.Screen{screen}, active)
	if err != nil {
		return nil, err
	}
	return outputs[0], nil
}

// NewOutputs shows pictures on each of card's screens, an Output each: one
// reader of the card's flips tells each output its own.
func NewOutputs(card *kms.Card, screens []*kms.Screen, active bool) ([]*Output, error) {
	var outputs []*Output
	for _, screen := range screens {
		o := &Output{card: card, screen: screen, active: active, flipped: make(chan struct{}, 4), Broken: make(chan error, 1)}
		outputs = append(outputs, o)
		width, height := o.Size()
		for i := range o.pictures {
			picture, err := card.NewPicture(width, height)
			if err != nil {
				for _, each := range outputs {
					each.Close()
				}
				return nil, err
			}
			o.pictures[i] = picture
			o.stale[i] = []rect{{0, 0, width, height}}
		}
	}
	go func() {
		for {
			flips, err := card.Flips()
			if err != nil {
				for _, o := range outputs {
					select {
					case o.Broken <- err:
					default:
					}
				}
				return
			}
			for _, flip := range flips {
				for _, o := range outputs {
					if flip.Is(o.screen) {
						select {
						case o.flipped <- struct{}{}:
						default:
						}
					}
				}
			}
		}
	}()
	return outputs, nil
}

// Size is the screen's, in pixels.
func (thisRef *Output) Size() (width, height int) {
	return int(thisRef.screen.Mode.Width), int(thisRef.screen.Mode.Height)
}

// Show shows frame, whose areas dirty changed (none: all of it).
func (thisRef *Output) Show(frame *paint2d.Image, dirty []paint2d.Rect) {
	thisRef.frame = frame
	width, height := thisRef.Size()
	var changed []rect
	if len(dirty) == 0 {
		changed = []rect{{0, 0, width, height}}
	}
	for _, each := range dirty {
		x0, y0, x1, y1 := each.IntBounds()
		changed = append(changed, rect{max(x0, 0), max(y0, 0), min(x1, width), min(y1, height)})
	}
	thisRef.update(changed)
}

// Point shows the pointer at x, y; Hide hides it.
func (thisRef *Output) Point(x, y int) {
	thisRef.pointer.x, thisRef.pointer.y, thisRef.pointing = x, y, true
	thisRef.update(nil)
}

// Hide hides the pointer, as typing starts.
func (thisRef *Output) Hide() {
	if thisRef.pointing {
		thisRef.pointing = false
		thisRef.update(nil)
	}
}

// Pause notes that another console is in front: the card is not ours
// until Resume.
func (thisRef *Output) Pause() {
	thisRef.active, thisRef.waiting = false, false
}

// Resume shows the last frame again, the session in front once more.
func (thisRef *Output) Resume() {
	thisRef.active, thisRef.waiting = true, false
	thisRef.screen.Forget() // set the screen up anew
	width, height := thisRef.Size()
	for i := range thisRef.stale {
		thisRef.stale[i] = []rect{{0, 0, width, height}}
	}
	thisRef.update(nil)
}

// update composes the back picture and shows it.
func (thisRef *Output) update(changed []rect) {
	for i := range thisRef.stale {
		thisRef.stale[i] = append(thisRef.stale[i], changed...)
	}
	if !thisRef.active || thisRef.frame == nil {
		return
	}
	if thisRef.waiting { // the picture shown last must reach the screen first
		select {
		case <-thisRef.flipped:
		case <-time.After(100 * time.Millisecond): // a flip lost: go on
		}
		thisRef.waiting = false
	}
	back := thisRef.back
	picture := thisRef.pictures[back]
	if !thisRef.marks[back].empty() {
		thisRef.stale[back] = append(thisRef.stale[back], thisRef.marks[back])
		thisRef.marks[back] = rect{}
	}
	for _, area := range thisRef.stale[back] {
		copyArea(picture, thisRef.frame, area)
	}
	thisRef.stale[back] = thisRef.stale[back][:0]
	if thisRef.pointing {
		thisRef.marks[back] = drawPointer(picture, thisRef.pointer.x, thisRef.pointer.y)
	}
	if err := thisRef.screen.Show(picture, -1); err != nil {
		return // shown with the next frame
	}
	thisRef.waiting = true
	thisRef.back ^= 1
}

// copyArea copies an area of frame (RGBA, premultiplied) into picture
// (XRGB8888: blue, green, red and a spare byte).
func copyArea(picture *kms.Picture, frame *paint2d.Image, area rect) {
	area.x1, area.y1 = min(area.x1, frame.Width, picture.Width), min(area.y1, frame.Height, picture.Height)
	if area.empty() {
		return
	}
	stride := frame.Stride
	if stride == 0 {
		stride = frame.Width * 4
	}
	for y := area.y0; y < area.y1; y++ {
		from := frame.Pix[y*stride+area.x0*4 : y*stride+area.x1*4]
		to := picture.Pix[y*picture.Stride+area.x0*4 : y*picture.Stride+area.x1*4]
		for i := 0; i+3 < len(from); i += 4 {
			to[i], to[i+1], to[i+2], to[i+3] = from[i+2], from[i+1], from[i], 0xff
		}
	}
}

// pointerShape is the arrow drawn for the pointer: # its outline, . its
// inside.
var pointerShape = []string{
	"#",
	"##",
	"#.#",
	"#..#",
	"#...#",
	"#....#",
	"#.....#",
	"#......#",
	"#.......#",
	"#........#",
	"#.....#####",
	"#..#..#",
	"#.# #..#",
	"##  #..#",
	"#    #..#",
	"     #..#",
	"      ##",
}

// drawPointer draws the arrow with its tip at x, y, and returns the area
// it covers.
func drawPointer(picture *kms.Picture, x, y int) rect {
	area := rect{x, y, x, y}
	for row, line := range pointerShape {
		for column, c := range line {
			px, py := x+column, y+row
			if c == ' ' || px < 0 || py < 0 || px >= picture.Width || py >= picture.Height {
				continue
			}
			value := byte(0)
			if c == '.' {
				value = 0xff
			}
			at := py*picture.Stride + px*4
			picture.Pix[at], picture.Pix[at+1], picture.Pix[at+2], picture.Pix[at+3] = value, value, value, 0xff
			area.x0, area.y0 = min(area.x0, px), min(area.y0, py)
			area.x1, area.y1 = max(area.x1, px+1), max(area.y1, py+1)
		}
	}
	return area
}

// Close frees the pictures; the screen goes dark until the console shows
// text again.
func (thisRef *Output) Close() {
	for _, picture := range thisRef.pictures {
		if picture != nil {
			picture.Close()
		}
	}
}
