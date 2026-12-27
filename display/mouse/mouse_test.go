//go:build linux

package mouse

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPointer: what a device is, from the kernel's capability bits.
func TestPointer(t *testing.T) {
	sysInput = t.TempDir()
	t.Cleanup(func() { sysInput = "/sys/class/input" })
	device := func(name string, caps map[string]string) {
		folder := filepath.Join(sysInput, name, "device", "capabilities")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		for what, bits := range caps {
			if err := os.WriteFile(filepath.Join(folder, what), []byte(bits+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The kernel writes the bits as hex words, the most significant first.
	device("event0", map[string]string{"rel": "1943", "key": "1f0000 0 0 0 0"}) // a mouse: REL_X, REL_Y, wheel; BTN_LEFT..
	device("event1", map[string]string{"abs": "3", "key": "6420 0 0 0 0 0"})    // a touchpad: ABS_X, ABS_Y; BTN_TOOL_FINGER, BTN_TOUCH
	device("event2", map[string]string{"abs": "3", "key": "70000 0 0 0 0"})     // a VM's pointer: ABS_X, ABS_Y; BTN_LEFT..
	device("event3", map[string]string{"key": "fffffffffffffffe 0"})            // a keyboard
	device("event4", map[string]string{"rel": "3"})                             // moves, with no button
	for name, want := range map[string]string{"event0": "relative", "event1": "touchpad", "event2": "absolute", "event3": "", "event4": "", "missing": ""} {
		got, ok := pointer(name)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", name, got, ok, want)
		}
	}
}

// TestRead: a device's events become reports: movement and the wheel at
// each SYN_REPORT, then its buttons; a touchpad's finger moves; a tablet's
// place across its range.
func TestRead(t *testing.T) {
	for _, each := range []struct {
		name   string
		device device
		events [][3]int32 // type, code, value
		want   []Event
	}{
		{"mouse", device{}, [][3]int32{
			{evRelType, relX, 5}, {evRelType, relY, -3}, {evKeyType, btnLeft, 1}, {evSyn, synReport, 0},
			{evRelType, relWheel, -1}, {evKeyType, btnLeft, 0}, {evSyn, synReport, 0},
		}, []Event{{DX: 5, DY: -3}, {Button: 1, Pressed: true}, {Wheel: -1}, {Button: 1}}},
		{"touchpad", device{touchpad: true}, [][3]int32{
			{evKeyType, btnTouch, 1}, {evAbsType, absX, 100}, {evAbsType, absY, 100}, {evSyn, synReport, 0},
			{evAbsType, absX, 110}, {evAbsType, absY, 105}, {evSyn, synReport, 0},
			{evKeyType, btnTouch, 0}, {evSyn, synReport, 0},
			{evKeyType, btnTouch, 1}, {evAbsType, absX, 500}, {evSyn, synReport, 0}, // a new touch: no jump
		}, []Event{{DX: 10, DY: 5}}},
		{"tablet", device{absolute: true, rangeX: [2]int32{0, 1000}, rangeY: [2]int32{0, 500}}, [][3]int32{
			{evAbsType, absX, 500}, {evAbsType, absY, 125}, {evSyn, synReport, 0},
			{evAbsType, absX, 1000}, {evSyn, synReport, 0}, // only X moved: Y kept
		}, []Event{{Absolute: true, X: 0.5, Y: 0.25}, {Absolute: true, X: 1, Y: 0.25}}},
	} {
		t.Run(each.name, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			mice := &Mice{Events: make(chan Event, 16)}
			d := each.device
			go mice.read(&d, reader, 0)
			buffer := make([]byte, 0, eventSize*len(each.events))
			for _, event := range each.events {
				one := make([]byte, eventSize)
				binary.LittleEndian.PutUint16(one[16:], uint16(event[0]))
				binary.LittleEndian.PutUint16(one[18:], uint16(event[1]))
				binary.LittleEndian.PutUint32(one[20:], uint32(event[2]))
				buffer = append(buffer, one...)
			}
			if _, err := writer.Write(buffer); err != nil {
				t.Fatal(err)
			}
			for i, want := range each.want {
				select {
				case got := <-mice.Events:
					if got != want {
						t.Fatalf("report %d: %+v, want %+v", i, got, want)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("report %d never came, want %+v", i, want)
				}
			}
			writer.Close()
			time.Sleep(50 * time.Millisecond)
			select {
			case extra := <-mice.Events:
				t.Fatalf("a report more: %+v", extra)
			default:
			}
			reader.Close()
		})
	}
}
