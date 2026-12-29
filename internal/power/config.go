// Package power switches the server off at set times and wakes it again.
package power

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
)

// Day is the two times of one weekday, "HH:MM" or empty.
type Day struct {
	Off  string `json:"off"`
	Wake string `json:"wake"`
}

// Config is the settings file the page writes.
type Config struct {
	Enabled     bool            `json:"enabled"`
	Days        map[string]Day  `json:"days"`
	WakeClock   bool            `json:"wake_clock"`
	WakeCards   []string        `json:"wake_cards"` // MAC addresses
	WarnMinutes int             `json:"warn_minutes"`
	WaitMinutes int             `json:"wait_minutes"`
	Reasons     map[string]bool `json:"reasons"`
	Containers  []string        `json:"containers"`
}

// DayIDs are the keys of Days, Sunday first as time.Weekday counts.
var DayIDs = [7]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Defaults switches nothing off and waits for every reason.
func Defaults() Config {
	return Config{WakeClock: true, WarnMinutes: 10, WaitMinutes: 120}
}

// Waits says whether a reason is on. One that is not in the file is on.
func (c Config) Waits(id string) bool {
	on, ok := c.Reasons[id]
	return !ok || on
}

// Load reads the settings. No file is the defaults; a file that cannot be used is
// an error, and then nothing is switched off.
func Load(file string) (Config, error) {
	c := Defaults()
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("the settings cannot be read, so nothing is switched off: %w", err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Defaults(), fmt.Errorf("the settings file is damaged, so nothing is switched off; save the page again: %w", err)
	}
	if err := c.check(); err != nil {
		return c, fmt.Errorf("nothing is switched off: %w", err)
	}
	return c, nil
}

func (c Config) check() error {
	var off, wake bool
	for id, d := range c.Days {
		if !slices.Contains(DayIDs[:], id) {
			return fmt.Errorf("%q is not a weekday of the settings (ex. mon)", clean(id))
		}
		for _, t := range []string{d.Off, d.Wake} {
			if t != "" && !clockTime.MatchString(t) {
				return fmt.Errorf("%q is not a time like 23:00", clean(t))
			}
		}
		off = off || d.Off != ""
		wake = wake || d.Wake != ""
	}
	if c.WarnMinutes < 0 || c.WarnMinutes > 60 {
		return errors.New("the warning comes 0 to 60 minutes before")
	}
	if c.WaitMinutes < 0 || c.WaitMinutes > 720 {
		return errors.New("the longest wait is 0 to 720 minutes")
	}
	if c.Enabled && !off {
		return errors.New("the schedule is on but no day has a time to switch off")
	}
	if c.Enabled && c.WakeClock && !wake {
		return errors.New("wake by clock is on but no day has a wake time; set one, or switch wake by clock off")
	}
	return nil
}

// scheduleID changes when the times to switch off could have changed.
func (c Config) scheduleID() string {
	b, _ := json.Marshal(struct {
		E bool
		D map[string]Day
	}{c.Enabled, c.Days})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
