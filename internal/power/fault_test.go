package power

import (
	"os"
	"strings"
	"testing"
	"time"
)

// A damaged file stops the schedule: said once, and once when it is well again.
func TestDamagedFilesAreToldOnce(t *testing.T) {
	for _, name := range []string{"boot/settings.json", "boot/state.json"} {
		m := newMachine(t)
		count := func(part string) (n int) {
			for _, s := range m.notes {
				if strings.Contains(s, part) {
					n++
				}
			}
			return n
		}
		tick := func() { _ = m.e.Tick(ctx) }
		tick()
		if len(m.notes) != 0 {
			t.Fatalf("control: %q", m.notes)
		}
		m.file(name, "{")
		for range 5 {
			tick()
		}
		if len(m.notes) != 1 || count("warning: Power Schedule has stopped: ") != 1 || count("damaged") != 1 {
			t.Fatalf("%s: %q", name, m.notes)
		}
		if err := os.Remove(m.root + "/" + name); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			tick()
		}
		if len(m.notes) != 2 || count("can read its files again") != 1 {
			t.Fatalf("%s: well again: %q", name, m.notes)
		}
	}
}

// Two real readings of the clock, subtracted, must follow the clock: Go's monotonic
// reading does not move when the clock is set, so it may not be carried along.
func TestClockReadingsCarryNoMonotonicPart(t *testing.T) {
	e := &Env{Now: time.Now}
	if got := e.wall(); got != got.Round(0) {
		t.Errorf("monotonic reading kept: %v", got)
	}
}
