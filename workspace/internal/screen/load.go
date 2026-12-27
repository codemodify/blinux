package screen

import (
	"fmt"
	"time"

	metrics "goframework.io/system-metrics-all"
	spec "goframework.io/system-metrics-spec"
)

// The machine's load on the top bar: the CPUs' busy share and the memory
// used, read every few seconds while shown (Settings.HideLoad hides it);
// nothing where the system does not tell them.

// loadEvery is how often the load is read.
const loadEvery = 3 * time.Second

// loadReader reads the load; the CPUs' share needs two readings.
type loadReader struct {
	cpu  spec.CPU
	have bool
}

// read returns the bar's words: "cpu 12% · mem 41%", or "" where unknown.
func (thisRef *loadReader) read() string {
	text := ""
	if cpu, err := metrics.CPU(); err == nil {
		if thisRef.have {
			if usage, err := cpu.Since(thisRef.cpu); err == nil {
				text = fmt.Sprintf("cpu %d%%", int(100*usage.Total.Busy()+0.5))
			}
		}
		thisRef.cpu, thisRef.have = cpu, true
	}
	if memory, err := metrics.Memory(); err == nil && memory.Total > 0 {
		if text != "" {
			text += " · "
		}
		text += fmt.Sprintf("mem %d%%", int(100*float64(memory.Used)/float64(memory.Total)+0.5))
	}
	return text
}

// followLoad reads the load on the screen's clock while it is shown.
func (thisRef *Screen) followLoad() {
	reader := &loadReader{}
	update := func() {
		if thisRef.state.Settings.HideLoad || thisRef.locked() {
			thisRef.load = ""
			return
		}
		go func() {
			text := reader.read()
			thisRef.app.Do(func() {
				if text != thisRef.load {
					thisRef.load = text
					thisRef.bar.Invalidate()
				}
			})
		}()
	}
	update()
	thisRef.app.Every(loadEvery, update)
}
