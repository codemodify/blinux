package screen

import (
	"fmt"
	"slices"
	"strings"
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

// sample is a reading: the CPUs' busy share and the memory used, in
// percent; -1 where unknown.
type sample struct{ cpu, memory int }

// read returns a reading.
func (thisRef *loadReader) read() sample {
	got := sample{-1, -1}
	if cpu, err := metrics.CPU(); err == nil {
		if thisRef.have {
			if usage, err := cpu.Since(thisRef.cpu); err == nil {
				got.cpu = int(100*usage.Total.Busy() + 0.5)
			}
		}
		thisRef.cpu, thisRef.have = cpu, true
	}
	if memory, err := metrics.Memory(); err == nil && memory.Total > 0 {
		got.memory = int(100*float64(memory.Used)/float64(memory.Total) + 0.5)
	}
	return got
}

// words are the bar's words for a reading: "cpu 12% · mem 41%", or ""
// where unknown.
func (thisRef sample) words() string {
	var parts []string
	if thisRef.cpu >= 0 {
		parts = append(parts, fmt.Sprintf("cpu %d%%", thisRef.cpu))
	}
	if thisRef.memory >= 0 {
		parts = append(parts, fmt.Sprintf("mem %d%%", thisRef.memory))
	}
	return strings.Join(parts, " · ")
}

// mostSamples is how many readings the home screen's graphs keep: a tile's
// width.
const mostSamples = 30

// spark draws percents as a line of bars, ▁ to █; unknown ones blank.
func spark(percents []int) string {
	bars := []rune("▁▂▃▄▅▆▇█")
	var out strings.Builder
	for _, percent := range percents {
		if percent < 0 {
			out.WriteByte(' ')
			continue
		}
		out.WriteRune(bars[min(percent*len(bars)/101, len(bars)-1)])
	}
	return out.String()
}

// loadLines are the home screen's Load tile: a graph of the last readings
// of each, and the last; nil when nothing is known.
func (thisRef *Screen) loadLines() []string {
	var cpu, memory []int
	for _, each := range thisRef.samples {
		cpu, memory = append(cpu, each.cpu), append(memory, each.memory)
	}
	var lines []string
	if len(cpu) > 0 && slices.Max(cpu) >= 0 {
		lines = append(lines, fmt.Sprintf("cpu %3d%% %s", max(cpu[len(cpu)-1], 0), spark(cpu)))
	}
	if len(memory) > 0 && slices.Max(memory) >= 0 {
		lines = append(lines, fmt.Sprintf("mem %3d%% %s", max(memory[len(memory)-1], 0), spark(memory)))
	}
	return lines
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
			got := reader.read()
			thisRef.app.Do(func() {
				thisRef.samples = append(thisRef.samples, got)
				if len(thisRef.samples) > mostSamples {
					thisRef.samples = thisRef.samples[len(thisRef.samples)-mostSamples:]
				}
				if thisRef.home {
					thisRef.desk.Invalidate()
				}
				if text := got.words(); text != thisRef.load {
					thisRef.load = text
					thisRef.bar.Invalidate()
				}
			})
		}()
	}
	update()
	thisRef.app.Every(loadEvery, update)
}
