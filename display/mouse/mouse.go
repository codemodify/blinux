//go:build linux

package mouse

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// Event is one report of a pointing device.
type Event struct {
	// DX and DY are a movement in the device's units (a mouse, a
	// touchpad's finger), when Absolute is false.
	DX, DY float64
	// Absolute is a place, X and Y from 0 to 1 across the screen (a
	// tablet, a virtual machine's pointer).
	Absolute bool
	X, Y     float64
	// Button is 1 (left), 2 (middle) or 3 (right) when one was pressed
	// (Pressed) or let go; 0 for none.
	Button  int
	Pressed bool
	// Wheel is clicks of the wheel: up (away) above 0, down below.
	Wheel int
}

// Lender lends device files: seat.Seat's Take.
type Lender interface {
	Take(path string) (*os.File, bool, error)
}

// Mice are the pointing devices of the machine, read until Close.
type Mice struct {
	// Events are their reports, in order.
	Events chan Event

	lock    sync.Mutex
	devices map[[2]uint32]*device // by device number
	closed  bool
}

type device struct {
	path       string
	file       *os.File
	touchpad   bool
	absolute   bool
	rangeX     [2]int32
	rangeY     [2]int32
	generation int
}

// Linux's event codes (linux/input-event-codes.h).
const (
	evSyn                                  = 0
	synReport                              = 0
	relX, relY, relWheel                   = 0, 1, 8
	absX, absY                             = 0, 1
	btnLeft, btnRight, btnMiddle           = 0x110, 0x111, 0x112
	btnTouch, btnToolFinger                = 0x14a, 0x145
	evKeyType, evRelType, evAbsType        = 1, 2, 3 // EV_KEY, EV_REL, EV_ABS
	eventSize                              = 24      // struct input_event on 64-bit Linux
	eviocgabsBase                   uint32 = 2<<30 | 24<<16 | 'E'<<8 | 0x40
)

// sysInput is where the kernel tells what each input device can do.
var sysInput = "/sys/class/input"

// Open finds the pointing devices under /dev/input and reads them, each
// file lent by lend.
func Open(lend Lender) (*Mice, error) {
	m := &Mice{Events: make(chan Event, 256), devices: map[[2]uint32]*device{}}
	var failed error
	paths, _ := filepath.Glob("/dev/input/event*")
	for _, path := range paths {
		kind, ok := pointer(filepath.Base(path))
		if !ok {
			continue
		}
		file, _, err := lend.Take(path)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		d := &device{path: path, touchpad: kind == "touchpad", absolute: kind == "absolute"}
		number, _ := numberOf(path)
		m.devices[number] = d
		m.start(d, file)
	}
	if len(m.devices) == 0 {
		return m, errors.Join(errors.New("no mouse"), failed)
	}
	return m, nil
}

// Names are the devices read, and how they point.
func (thisRef *Mice) Names() []string {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	var names []string
	for _, d := range thisRef.devices {
		kind := "relative"
		if d.touchpad {
			kind = "touchpad"
		} else if d.absolute {
			kind = "absolute"
		}
		names = append(names, d.path+" ("+kind+")")
	}
	return names
}

// Has tells whether a device number is one of the mice.
func (thisRef *Mice) Has(major, minor uint32) bool {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	return thisRef.devices[[2]uint32{major, minor}] != nil
}

// Lent takes a device's file lent again (logind's ResumeDevice), or its
// loss (nil, PauseDevice).
func (thisRef *Mice) Lent(major, minor uint32, file *os.File) {
	thisRef.lock.Lock()
	d := thisRef.devices[[2]uint32{major, minor}]
	thisRef.lock.Unlock()
	if d == nil {
		if file != nil {
			file.Close()
		}
		return
	}
	if file == nil {
		thisRef.stop(d)
		return
	}
	thisRef.start(d, file)
}

func (thisRef *Mice) stop(d *device) {
	thisRef.lock.Lock()
	defer thisRef.lock.Unlock()
	if d.file != nil {
		d.file.Close()
		d.file = nil
	}
	d.generation++
}

func (thisRef *Mice) start(d *device, file *os.File) {
	thisRef.stop(d)
	thisRef.lock.Lock()
	if thisRef.closed {
		thisRef.lock.Unlock()
		file.Close()
		return
	}
	d.file = file
	generation := d.generation
	if d.absolute || d.touchpad {
		d.rangeX, d.rangeY = absRange(file, absX), absRange(file, absY)
	}
	thisRef.lock.Unlock()
	go thisRef.read(d, file, generation)
}

// Close stops reading.
func (thisRef *Mice) Close() {
	thisRef.lock.Lock()
	thisRef.closed = true
	devices := thisRef.devices
	thisRef.lock.Unlock()
	for _, d := range devices {
		thisRef.stop(d)
	}
}

// read turns a device's events into reports until its file goes.
func (thisRef *Mice) read(d *device, file *os.File, generation int) {
	buffer := make([]byte, eventSize*64)
	var report Event
	var buttons []Event
	moved, touching, last := false, false, [2]int32{}
	haveLast := [2]bool{}
	for {
		n, err := file.Read(buffer)
		if err != nil {
			return
		}
		thisRef.lock.Lock()
		current := d.generation == generation
		thisRef.lock.Unlock()
		if !current {
			return
		}
		for at := 0; at+eventSize <= n; at += eventSize {
			kind := binary.LittleEndian.Uint16(buffer[at+16:])
			code := binary.LittleEndian.Uint16(buffer[at+18:])
			value := int32(binary.LittleEndian.Uint32(buffer[at+20:]))
			switch kind {
			case evKeyType:
				switch code {
				case btnLeft, btnRight, btnMiddle:
					buttons = append(buttons, Event{Button: map[uint16]int{btnLeft: 1, btnMiddle: 2, btnRight: 3}[code], Pressed: value != 0})
				case btnTouch:
					touching = value != 0
					haveLast = [2]bool{}
				}
			case evRelType:
				switch code {
				case relX:
					report.DX += float64(value)
					moved = true
				case relY:
					report.DY += float64(value)
					moved = true
				case relWheel:
					report.Wheel += int(value)
				}
			case evAbsType:
				if code != absX && code != absY {
					continue
				}
				axis := int(code)
				if d.touchpad { // a finger's movement, not a place
					if touching && haveLast[axis] {
						if axis == 0 {
							report.DX += float64(value - last[0])
						} else {
							report.DY += float64(value - last[1])
						}
						moved = true
					}
					last[axis], haveLast[axis] = value, true
					continue
				}
				r := d.rangeX
				if axis == 1 {
					r = d.rangeY
				}
				place := 0.0
				if r[1] > r[0] {
					place = float64(value-r[0]) / float64(r[1]-r[0])
				}
				if axis == 0 {
					report.X = place
				} else {
					report.Y = place
				}
				report.Absolute, moved = true, true
			case evSyn:
				if code != synReport {
					continue
				}
				if moved || report.Wheel != 0 {
					thisRef.send(report)
				}
				for _, button := range buttons {
					thisRef.send(button)
				}
				x, y, absolute := report.X, report.Y, report.Absolute
				report, buttons, moved = Event{}, buttons[:0], false
				if absolute { // a tablet tells only the axis that moved
					report.X, report.Y = x, y
				}
			}
		}
	}
}

func (thisRef *Mice) send(event Event) {
	select {
	case thisRef.Events <- event:
	default: // nobody reads: the report is dropped, not the device
	}
}

// pointer tells whether an event device points, and how: "relative" (a
// mouse), "absolute" (a tablet, a virtual machine's pointer) or
// "touchpad"; from what the kernel says it can do.
func pointer(name string) (string, bool) {
	caps := func(what string) []uint64 {
		text, err := os.ReadFile(filepath.Join(sysInput, name, "device", "capabilities", what))
		if err != nil {
			return nil
		}
		words := strings.Fields(string(text))
		bits := make([]uint64, len(words))
		for i, word := range words { // the most significant word first
			bits[len(words)-1-i], _ = strconv.ParseUint(word, 16, 64)
		}
		return bits
	}
	has := func(bits []uint64, bit int) bool {
		return bit/64 < len(bits) && bits[bit/64]&(1<<(bit%64)) != 0
	}
	rel, abs, key := caps("rel"), caps("abs"), caps("key")
	switch {
	case has(rel, relX) && has(rel, relY) && has(key, btnLeft):
		return "relative", true
	case has(abs, absX) && has(abs, absY) && has(key, btnToolFinger):
		return "touchpad", true
	case has(abs, absX) && has(abs, absY) && (has(key, btnLeft) || has(key, btnTouch)):
		return "absolute", true
	}
	return "", false
}

// absRange is an absolute axis' least and most values.
func absRange(file *os.File, axis uint32) [2]int32 {
	var info [6]int32 // value, minimum, maximum, fuzz, flat, resolution
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), uintptr(eviocgabsBase+axis), uintptr(unsafe.Pointer(&info)))
	if errno != 0 {
		return [2]int32{0, 0}
	}
	return [2]int32{info[1], info[2]}
}

// numberOf is a device file's major and minor numbers.
func numberOf(path string) ([2]uint32, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return [2]uint32{}, err
	}
	dev := st.Rdev
	return [2]uint32{uint32((dev>>8)&0xfff | (dev>>32)&^0xfff), uint32(dev&0xff | (dev>>12)&^0xff)}, nil
}
