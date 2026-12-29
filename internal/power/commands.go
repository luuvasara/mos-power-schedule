package power

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"
)

// Next is the coming switch-off, as the page shows it.
type Next struct {
	Off          time.Time `json:"off,omitzero"`
	Wake         time.Time `json:"wake,omitzero"`
	Skipped      bool      `json:"skipped"`
	WaitingUntil time.Time `json:"waiting_until,omitzero"`
}

// Status is everything the page shows. It changes nothing.
type Status struct {
	Now        time.Time `json:"now"`
	Zone       string    `json:"zone"`
	Message    string    `json:"message,omitempty"`
	Clock      Clock     `json:"clock"`
	Cards      []Card    `json:"cards"`
	Containers []string  `json:"containers"`
	Next       Next      `json:"next"`
	Holding    []Hold    `json:"holding"`
	Last       *Record   `json:"last,omitempty"`
	Events     []Event   `json:"events"`
}

// upcoming is the switch-off "Not tonight" means: the one being waited for, or
// the next by the settings.
func (e *Env) upcoming(c Config, loc *time.Location) (time.Time, plan) {
	now := e.Now()
	var p plan
	if err := readJSON(e.planFile(), &p); err == nil && p.Schedule == e.planKey(c) && !p.Off.IsZero() {
		// A time that has come stays the one meant until the minute's run is done
		// with it: that run may be preparing the switch-off right now.
		if len(p.Waiting) > 0 || now.Sub(p.Off) <= max(time.Duration(c.WaitMinutes)*time.Minute, late) {
			return p.Off.In(loc), p
		}
	}
	return c.NextOff(now, loc), plan{}
}

func (e *Env) Status(ctx context.Context) (Status, error) {
	loc, zone := e.location()
	now := e.Now().In(loc).Truncate(time.Second)
	r := Status{Now: now, Zone: zone, Clock: e.Clock(), Containers: []string{}, Holding: []Hold{}, Events: []Event{}}
	c, err := Load(e.settings())
	if err != nil {
		r.Message = err.Error()
	}
	s, err := e.state()
	if err != nil {
		r.Message = err.Error()
	}
	if why := plausible(now, s); why != "" {
		r.Message = why
	}
	if r.Cards, err = e.Cards(ctx); err != nil {
		r.Cards = []Card{}
	}
	if names, err := e.RunningContainers(ctx); err == nil {
		r.Containers = append(r.Containers, names...)
		slices.Sort(r.Containers)
	}
	if s.Last != nil {
		l := *s.Last
		l.Off, l.Woke, l.Planned = inZone(l.Off, loc), inZone(l.Woke, loc), inZone(l.Planned, loc)
		r.Last = &l
	}
	for _, v := range s.Events {
		r.Events = append(r.Events, Event{v.At.In(loc), v.Text})
	}
	if r.Message == "" && c.Enabled {
		off, p := e.upcoming(c, loc)
		r.Next = Next{Off: off, Wake: c.NextWake(off, loc), Skipped: skipped(s.Skip, off)}
		if len(p.Waiting) > 0 {
			r.Next.WaitingUntil = off.Add(time.Duration(c.WaitMinutes) * time.Minute)
		}
	}
	r.Holding = e.Holding(ctx, c)
	return r, nil
}

func inZone(t time.Time, loc *time.Location) time.Time {
	if t.IsZero() {
		return t
	}
	return t.In(loc)
}

// Skip leaves out the coming switch-off, or takes that back.
func (e *Env) Skip(skip bool) error {
	c, err := Load(e.settings())
	if err != nil {
		return err
	}
	loc, _ := e.location()
	return e.withState(func(s *state) error {
		if !skip {
			s.Skip = time.Time{}
			return nil
		}
		if s.Last != nil && s.Last.Boot == e.bootID() && !s.Last.Failed && s.Last.Woke.IsZero() {
			return errors.New("too late: the server is already switching off")
		}
		off, _ := e.upcoming(c, loc)
		if off.IsZero() {
			return errors.New("no switch-off is planned")
		}
		s.Skip = off
		return nil
	})
}

// Apply makes saved settings take effect: the cards at once, the times at the
// next minute.
func (e *Env) Apply(ctx context.Context) error {
	c, err := Load(e.settings())
	if err != nil {
		return err
	}
	// MOS writes the settings without flushing them: a power cut must not bring
	// back the times there were before.
	if err := flushPath(e.settings()); err == nil {
		if err := flushPath(e.Dir); err != nil {
			return fmt.Errorf("the settings are not safe on the stick yet: %w", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the settings are not safe on the stick yet: %w", err)
	}
	return e.applyCards(ctx, c)
}

// Try sets the alarm for the next wake time, reads it back and puts the old one
// back. It never switches off.
func (e *Env) Try() (string, error) {
	c, err := Load(e.settings())
	if err != nil {
		return "", err
	}
	loc, _ := e.location()
	now := e.Now()
	c.WakeClock = true
	wake := next(c.Days, func(d Day) string { return d.Wake }, now.Add(wakeMargin), loc)
	if wake.IsZero() {
		wake = now.Add(24 * time.Hour)
	}
	// Not while a switch-off is being prepared: it has its own alarm in the clock.
	unlock, err := e.lock("tick", true)
	if err != nil {
		return "", err
	}
	defer unlock()
	restore, err := e.SetAlarm(wake)
	if err != nil {
		return "", err
	}
	if err := restore(); err != nil {
		return "", errors.Join(errors.New("the alarm was kept, but what was there before could not be put back"), err)
	}
	return "The system kept an alarm for " + wake.In(loc).Format("Mon 2 Jan 15:04") +
		" and it was put back. Nothing was switched off. Whether the board starts on it only a real try shows.", nil
}

// Remove gives the cards back what they had. The alarm is only ever set on the
// way down, so there is none to take back.
func (e *Env) Remove(ctx context.Context) error {
	// Not while a switch-off is being prepared: it would set the cards again.
	unlock, err := e.lock("tick", true)
	if err != nil {
		return err
	}
	defer unlock()
	return e.applyCards(ctx, Config{})
}
