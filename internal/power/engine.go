package power

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"
)

const (
	settle      = 10 * time.Minute // no switching off this soon after a start
	notHappened = 30 * time.Minute // still running so long after poweroff: it failed
	clockSet    = 3 * time.Minute  // after a start, until the time is likely set
	late        = 3 * time.Minute  // cron may come this late with no wait set
	jump        = 90 * time.Second // the clock moved against the uptime
	keepEvents  = 20
)

// built is a time the clock cannot honestly show before: the release.
var built = time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)

// Event is a line of the page's record.
type Event struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Record is the last time the server was switched off.
type Record struct {
	Off     time.Time `json:"off"`
	Woke    time.Time `json:"woke,omitzero"`
	Planned time.Time `json:"planned,omitzero"`
	Boot    string    `json:"boot"`
	Failed  bool      `json:"failed,omitempty"`
	Before  int64     `json:"before,omitempty"` // the clock alarm there was, for a shutdown that fails
}

// state is what must survive a restart. It is on the stick, and written only when
// something happens.
type state struct {
	Skip   time.Time         `json:"skip,omitzero"` // the switch-off left out
	Last   *Record           `json:"last,omitempty"`
	Events []Event           `json:"events,omitempty"`
	Cards  map[string]string `json:"cards,omitempty"` // wake-on-LAN before the plugin, by MAC
}

func (s *state) note(at time.Time, text string) {
	s.Events = append([]Event{{at, text}}, s.Events...)
	s.Events = s.Events[:min(len(s.Events), keepEvents)]
}

// plan is the coming night. It is in RAM: after a start it is made anew from now,
// so a time that passed while the server was off is never acted on.
type plan struct {
	Schedule string        `json:"schedule"`
	Off      time.Time     `json:"off"`
	Warned   bool          `json:"warned"`
	Told     bool          `json:"told"` // the failing wake was reported
	Waiting  []string      `json:"waiting"`
	Seen     time.Time     `json:"seen"` // wall clock and uptime of the last look
	Uptime   time.Duration `json:"uptime"`
}

// planKey changes when a time to switch off could have changed: the settings, or
// the zone they are read in.
func (e *Env) planKey(c Config) string {
	b, _ := os.ReadFile(e.Localtime)
	return fmt.Sprintf("%s %x", c.scheduleID(), sha256.Sum256(b))
}

// "Not tonight" holds for the night, also when its time is moved by some hours.
func skipped(skip, off time.Time) bool {
	return !skip.IsZero() && off.Sub(skip).Abs() < 6*time.Hour
}

// readState reads the record on the stick. A damaged one stops every switch-off.
func (e *Env) readState(s *state) error {
	if err := readJSON(e.stateFile(), s); err != nil {
		return fmt.Errorf("nothing is switched off until this file is mended or you delete it (ex. rm %s): %w", e.stateFile(), err)
	}
	return nil
}

// withState reads the record, lets f change it and writes it back, under a lock.
func (e *Env) withState(f func(*state) error) error {
	unlock, err := e.lock("state", true)
	if err != nil {
		return err
	}
	defer unlock()
	var s state
	if err := e.readState(&s); err != nil {
		return err
	}
	ferr := f(&s)
	return errors.Join(ferr, writeJSON(e.stateFile(), s))
}

func (e *Env) state() (state, error) {
	var s state
	return s, e.readState(&s)
}

// tell sends a notification and says whether MOS took it.
func (e *Env) tell(priority, message string) bool {
	err := e.Notify("Power Schedule", message, priority)
	if err != nil {
		fmt.Fprintln(os.Stderr, "no notification:", err)
	}
	return err == nil
}

// sayFault tells once when the settings or the record cannot be used, and once
// when they can again. The mark is in RAM and holds what was said.
func (e *Env) sayFault() {
	_, fault := Load(e.settings())
	if fault == nil {
		_, fault = e.state()
	}
	mark := filepath.Join(e.RunDir, "fault")
	said, err := os.ReadFile(mark)
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	// What MOS did not take is tried again at the next minute.
	switch {
	case fault != nil && string(said) != fault.Error():
		if e.tell("warning", "Power Schedule has stopped: "+fault.Error()) {
			err = os.WriteFile(mark, []byte(fault.Error()), 0o600)
		}
	case fault == nil && said != nil:
		if e.tell("normal", "Power Schedule can read its files again; the schedule runs as saved.") {
			err = os.Remove(mark)
		}
	default:
		return
	}
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, err)
	}
}

// plausible says why the clock cannot be right, or "".
func plausible(now time.Time, s state) string {
	if now.Before(built) {
		return "The system clock shows a date that is past; nothing is switched off until it is set."
	}
	if s.Last != nil && now.Before(s.Last.Off) {
		return "The system clock is behind the last time the server was switched off; nothing is switched off until it is right."
	}
	return ""
}

// after records how the last switch-off ended: the server started again, or it
// never went off.
func (e *Env) after(now time.Time) error {
	s, err := e.state()
	if err != nil || s.Last == nil || s.Last.Failed || !s.Last.Woke.IsZero() {
		return err
	}
	up, err := e.uptime()
	if err != nil {
		return err
	}
	loc, _ := e.location()
	started := now.Add(-up).Truncate(time.Second)
	switch boot := e.bootID(); {
	case boot != s.Last.Boot && up >= clockSet && plausible(now, s) == "":
		return e.withState(func(s *state) error {
			s.Last.Woke = started
			text := "Started again; no wake was planned."
			if !s.Last.Planned.IsZero() {
				text = "Started again; wake was planned for " + s.Last.Planned.In(loc).Format("Mon 15:04") + "."
			}
			s.note(started, text)
			return nil
		})
	case boot == s.Last.Boot && now.Sub(s.Last.Off) > notHappened:
		err := e.withState(func(s *state) error {
			s.Last.Failed = true
			s.note(now, "The server was told to switch off and did not.")
			return nil
		})
		e.tell("alert", "The server was told to switch off and did not. Look at the console.")
		if k := e.Clock(); k.Present {
			want := s.Last.Before
			if want <= now.Unix()+k.Offset {
				want = 0
			}
			err = errors.Join(err, k.write(want))
		}
		return err
	}
	return nil
}

// Tick is run by cron every minute and does whatever is due.
func (e *Env) Tick(ctx context.Context) error {
	unlock, err := e.lock("tick", false)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil // the last one is still at work
	}
	if err != nil {
		return err
	}
	defer unlock()

	e.sayFault()
	now := e.wall()
	if err := e.after(now); err != nil {
		return err
	}
	// While the settings or the record cannot be used somebody has to look: the
	// plan is dropped, so that a time passing meanwhile is not acted on later.
	c, err := Load(e.settings())
	if err != nil {
		return errors.Join(err, removePlan(e))
	}
	s, err := e.state()
	if err != nil {
		return errors.Join(err, removePlan(e))
	}
	if !c.Enabled || plausible(now, s) != "" {
		return removePlan(e)
	}
	up, err := e.uptime()
	if err != nil {
		return err
	}
	loc, _ := e.location()
	var p plan
	if err := readJSON(e.planFile(), &p); err != nil {
		p = plan{} // ours, in RAM: made anew
	}
	// A clock that was just set (NTP after a start) gives a new plan from now on.
	moved := !p.Seen.IsZero() && (now.Sub(p.Seen)-(up-p.Uptime)).Abs() > jump
	p.Seen, p.Uptime = now, up
	if moved || p.Schedule != e.planKey(c) || p.Off.IsZero() {
		p = plan{Schedule: e.planKey(c), Off: c.NextOff(now, loc), Seen: now, Uptime: up}
	}
	defer func() {
		if err := writeJSON(e.planFile(), p); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	if p.Off.IsZero() {
		return nil
	}
	nextNight := func() {
		p.Off, p.Warned, p.Told, p.Waiting = c.NextOff(later(now, p.Off), loc), false, false, nil
	}
	left := skipped(s.Skip, p.Off)
	if now.Before(p.Off) {
		if !left && !p.Warned && c.WarnMinutes > 0 && !now.Before(p.Off.Add(-time.Duration(c.WarnMinutes)*time.Minute)) {
			// Not taken: tried again next minute.
			p.Warned = e.tell("normal", "The server switches off at "+p.Off.In(loc).Format("15:04")+
				". To leave it on tonight, press Not tonight on the Power Schedule page.")
		}
		return nil
	}
	if left {
		nextNight()
		return nil
	}
	wake := c.NextWake(p.Off, loc)
	wait := time.Duration(c.WaitMinutes) * time.Minute
	gaveUp := func(why string) error {
		text := "Stayed on: " + why
		if len(p.Waiting) > 0 {
			text += " " + strings.Join(p.Waiting, " ")
		}
		nextNight()
		e.tell("warning", text)
		return e.withState(func(s *state) error { s.note(now, text); return nil })
	}
	// Cron is never on the dot, so the margin has a minute of slack.
	wakeCame := func(at time.Time) bool { return !wake.IsZero() && !at.Before(wake.Add(time.Minute-wakeMargin)) }
	waitedOut := func(at time.Time) bool { return at.Sub(p.Off) > max(wait, late) }
	if wakeCame(now) {
		return gaveUp("the wake time came while waiting.")
	}
	if waitedOut(now) {
		return gaveUp(fmt.Sprintf("still not free after %d minutes.", c.WaitMinutes))
	}
	texts := func(h []Hold) (out []string) {
		for _, x := range h {
			out = append(out, x.Text)
		}
		return out
	}
	hold := func(why []string) error {
		p.Waiting = why
		if c.WaitMinutes == 0 {
			return gaveUp("something was going on at the time to switch off.")
		}
		return nil
	}
	var holding []Hold
	if up < settle {
		holding = append(holding, Hold{"start", "The server started less than 10 minutes ago."})
	}
	if holding = append(holding, e.Holding(ctx, c)...); len(holding) > 0 {
		return hold(texts(holding))
	}

	// Wake first: a server that cannot be woken as asked stays on.
	before := e.alarm()
	restore, err := e.prepareWake(ctx, c, wake)
	if err != nil {
		why := "The wake cannot be set: " + strings.ReplaceAll(err.Error(), "\n", "; ") + "."
		if !p.Told {
			p.Told = e.tell("warning", why+" The server stays on while that is so.")
		}
		return hold([]string{why})
	}
	// The checks and the alarm took a while: look again, at everything.
	if holding = e.Holding(ctx, c); len(holding) > 0 {
		return errors.Join(restore(), hold(texts(holding)))
	}
	// That took time too, so the clock is read again. A deadline that passed, or a
	// clock that was set, is dealt with at the next minute.
	after, err := e.uptime()
	if err != nil {
		return errors.Join(err, restore())
	}
	then := e.wall()
	if wakeCame(then) || waitedOut(then) || (then.Sub(now)-(after-up)).Abs() > jump {
		return restore()
	}
	went := false
	err = e.withState(func(s *state) error {
		// Under the lock of "Not tonight", read again what may have changed.
		c2, err := Load(e.settings())
		// Anything saved meanwhile: the next minute starts over with it.
		if err != nil || !reflect.DeepEqual(c2, c) || e.planKey(c2) != p.Schedule || skipped(s.Skip, p.Off) {
			return err
		}
		if e.Poweroff == nil {
			return errors.New("no way to switch off")
		}
		previous := s.Last
		s.Last = &Record{Off: now.Truncate(time.Second), Planned: wake, Boot: e.bootID(), Before: before}
		text := "Switched off; no clock wake was set."
		if !wake.IsZero() {
			text = "Switched off; clock alarm set for " + wake.In(loc).Format("Mon 2 Jan 15:04") + "."
		}
		s.note(now, text)
		// The record is on the stick before the power goes.
		if err := writeJSON(e.stateFile(), *s); err != nil {
			s.Last, s.Events = previous, s.Events[1:]
			return err
		}
		if err := e.Poweroff(); err != nil {
			s.Last, s.Events = previous, s.Events[1:]
			s.note(now, "Stayed on: the shutdown could not be started.")
			return fmt.Errorf("the shutdown could not be started: %w", err)
		}
		went = true
		return nil
	})
	if !went {
		err = errors.Join(err, restore())
		if err != nil {
			e.tell("alert", "The server stays on: "+err.Error())
		}
	}
	if went || err != nil {
		nextNight()
	}
	return err
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func removePlan(e *Env) error {
	if err := os.Remove(e.planFile()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// prepareWake sets the chosen cards and the clock alarm; restore takes the alarm
// back if the server stays on after all.
func (e *Env) prepareWake(ctx context.Context, c Config, wake time.Time) (restore func() error, err error) {
	if err := e.applyCards(ctx, c); err != nil {
		return nil, err
	}
	if !c.WakeClock {
		return func() error { return nil }, nil
	}
	if wake.IsZero() {
		return nil, errors.New("there is no wake time after this switch-off")
	}
	return e.SetAlarm(wake)
}

// applyCards applies the wake-on-LAN choice and keeps what the cards had before.
func (e *Env) applyCards(ctx context.Context, c Config) error {
	unlock, err := e.lock("cards", true)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := e.state()
	if err != nil {
		return err
	}
	before := s.Cards
	if before == nil {
		before = map[string]string{}
	}
	return e.SetCards(ctx, c.WakeCards, before, func() error {
		return e.withState(func(s *state) error { s.Cards = before; return nil })
	})
}
