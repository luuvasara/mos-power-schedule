package power

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Clock is the hardware clock that can wake the machine.
type Clock struct {
	Present bool   `json:"present"`
	Wakeup  string `json:"wakeup,omitempty"`
	Offset  int64  `json:"offset"` // seconds it is ahead of the system clock (UTC)
	dir     string
}

func readNumber(file string) (int64, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return 0, nil
	}
	return strconv.ParseInt(s, 10, 64)
}

// Clock finds the first clock that has a wake alarm.
func (e *Env) Clock() Clock {
	dirs, _ := filepath.Glob(filepath.Join(e.Sys, "class/rtc/rtc*"))
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "wakealarm")); err != nil {
			continue
		}
		t, err := readNumber(filepath.Join(dir, "since_epoch"))
		if err != nil {
			continue
		}
		w, _ := os.ReadFile(filepath.Join(dir, "device/power/wakeup"))
		return Clock{Present: true, Wakeup: strings.TrimSpace(string(w)), Offset: t - e.Now().Unix(), dir: dir}
	}
	return Clock{}
}

func (k Clock) write(v int64) error {
	// The kernel refuses a new alarm while one is set, so it is cleared first.
	file := filepath.Join(k.dir, "wakealarm")
	if err := os.WriteFile(file, []byte("0\n"), 0o644); err != nil {
		return err
	}
	if v == 0 {
		return nil
	}
	return os.WriteFile(file, []byte(strconv.FormatInt(v, 10)+"\n"), 0o644)
}

// alarm is what the clock is set to now, or 0.
func (e *Env) alarm() int64 {
	k := e.Clock()
	if !k.Present {
		return 0
	}
	n, err := readNumber(filepath.Join(k.dir, "wakealarm"))
	if err != nil {
		return 0
	}
	return n
}

// SetAlarm sets the wake alarm and reads it back. It counts from the hardware
// clock itself, so a clock kept in local time or a little off does not matter.
// The returned function puts back what was there.
func (e *Env) SetAlarm(wake time.Time) (restore func() error, err error) {
	k := e.Clock()
	if !k.Present {
		return nil, errors.New("there is no hardware clock with a wake alarm")
	}
	// Such a clock keeps the alarm and never starts the machine.
	if k.Wakeup == "disabled" {
		return nil, errors.New("the system says the hardware clock may not wake this machine (power/wakeup is disabled)")
	}
	file := filepath.Join(k.dir, "wakealarm")
	old, err := readNumber(file)
	if err != nil {
		return nil, fmt.Errorf("the wake alarm cannot be read: %w", err)
	}
	now, err := readNumber(filepath.Join(k.dir, "since_epoch"))
	if err != nil {
		return nil, fmt.Errorf("the hardware clock cannot be read: %w", err)
	}
	restore = func() error {
		if old <= now {
			return k.write(0)
		}
		return k.write(old)
	}
	want := wake.Unix() + k.Offset
	if want <= now {
		return nil, errors.New("the wake time has already passed")
	}
	if err := k.write(want); err != nil {
		return nil, errors.Join(fmt.Errorf("the clock does not take the alarm (some boards only take one within a day): %w", err), restore())
	}
	got, err := readNumber(file)
	if err != nil || got < want-60 || got > want+60 {
		return nil, errors.Join(errors.New("the clock did not keep the alarm"), err, restore())
	}
	return restore, nil
}

// Card is a network card of the machine.
type Card struct {
	Name     string `json:"name"`
	MAC      string `json:"mac"`
	Supports bool   `json:"supports"`
	On       bool   `json:"on"`
	Problem  string `json:"problem,omitempty"`
	now      string // the wake-on-LAN letters in the card
}

var (
	ifName   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	supports = regexp.MustCompile(`(?m)^\s*Supports Wake-on:\s*([a-z]+)`)
	wakeOn   = regexp.MustCompile(`(?m)^\s*Wake-on:\s*([a-z]+)`)
)

func (e *Env) card(ctx context.Context, name, mac string) Card {
	c := Card{Name: name, MAC: mac}
	out, err := e.output(ctx, "ethtool", name)
	if err != nil {
		c.Problem = "The card cannot be asked (ethtool failed)."
		return c
	}
	if m := supports.FindStringSubmatch(out); m != nil {
		c.Supports = strings.Contains(m[1], "g")
	}
	if m := wakeOn.FindStringSubmatch(out); m != nil {
		c.now = m[1]
		c.On = strings.Contains(m[1], "g")
	}
	return c
}

// Cards are the wired cards with hardware behind them.
func (e *Env) Cards(ctx context.Context) ([]Card, error) {
	base := filepath.Join(e.Sys, "class/net")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	out := []Card{}
	for _, d := range entries {
		dir := filepath.Join(base, d.Name())
		if _, err := os.Stat(filepath.Join(dir, "device")); err != nil || !ifName.MatchString(d.Name()) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "wireless")); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if t, err := readNumber(filepath.Join(dir, "type")); err != nil || t != 1 {
			continue
		}
		mac, err := os.ReadFile(filepath.Join(dir, "address"))
		if err != nil {
			continue
		}
		out = append(out, e.card(ctx, d.Name(), strings.TrimSpace(string(mac))))
	}
	return out, nil
}

// SetCards switches wake-on-LAN on in the chosen cards and reads it back. A card
// that is no longer chosen gets back what it had before the plugin changed it.
// before is that record, by MAC address; save keeps it before a card is changed.
func (e *Env) SetCards(ctx context.Context, chosen []string, before map[string]string, save func() error) error {
	if len(chosen) == 0 && len(before) == 0 {
		return nil
	}
	cards, err := e.Cards(ctx)
	if err != nil {
		return fmt.Errorf("the network cards cannot be listed: %w", err)
	}
	var errs []error
	found := map[string]bool{}
	for _, c := range cards {
		found[c.MAC] = true
		old, changed := before[c.MAC]
		switch {
		case slices.Contains(chosen, c.MAC) && !c.On:
			if !changed {
				// What cannot be read cannot be put back, so it is not changed.
				var why string
				switch {
				case c.Problem != "":
					why = "%s cannot be asked about wake-on-LAN, so it is left as it is"
				case !c.Supports:
					why = "%s does not take wake-on-LAN"
				case c.now == "":
					why = "%s: what its wake-on-LAN is set to cannot be read, so it is left as it is"
				}
				if why != "" {
					errs = append(errs, fmt.Errorf(why, c.Name))
					continue
				}
				before[c.MAC] = c.now
				if err := save(); err != nil {
					delete(before, c.MAC)
					errs = append(errs, err)
					continue
				}
			}
			_, err := e.output(ctx, "ethtool", "-s", c.Name, "wol", "g")
			if err != nil || !e.card(ctx, c.Name, c.MAC).On {
				errs = append(errs, fmt.Errorf("%s does not take wake-on-LAN", c.Name))
			}
		case !slices.Contains(chosen, c.MAC) && changed:
			if regexp.MustCompile(`^[a-z]+$`).MatchString(old) {
				// Read back: the record goes only when the card really has it again.
				if _, err := e.output(ctx, "ethtool", "-s", c.Name, "wol", old); err != nil || e.card(ctx, c.Name, c.MAC).now != old {
					errs = append(errs, fmt.Errorf("%s: wake-on-LAN could not be put back", c.Name))
					continue
				}
			}
			delete(before, c.MAC)
		}
	}
	for _, mac := range chosen {
		if !found[mac] {
			errs = append(errs, fmt.Errorf("the chosen network card %s is not there", clean(mac)))
		}
	}
	return errors.Join(append(errs, save())...)
}
