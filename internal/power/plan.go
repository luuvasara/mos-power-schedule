package power

import (
	"strconv"
	"time"
)

// wakeMargin is the least time between switching off and waking. A shutdown takes
// a while, and an alarm that passes during it starts nothing.
const wakeMargin = 5 * time.Minute

// onDate is the moment the wall clock shows hh:mm on that date. A time that the
// spring change leaves out comes as much later as the clock was moved. A time
// that the autumn change gives twice is the first of the two.
func onDate(y int, m time.Month, d, hh, mm int, loc *time.Location) time.Time {
	wall := time.Date(y, m, d, hh, mm, 0, 0, time.UTC)
	_, before := wall.Add(-36 * time.Hour).In(loc).Zone()
	_, after := wall.Add(36 * time.Hour).In(loc).Zone()
	var first time.Time
	for _, off := range []int{before, after} {
		t := wall.Add(-time.Duration(off) * time.Second).In(loc)
		if t.Hour() == hh && t.Minute() == mm && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	if first.IsZero() {
		return wall.Add(-time.Duration(before) * time.Second).In(loc)
	}
	return first
}

// next is the first time after `after` that a day's chosen time comes, or zero.
func next(days map[string]Day, pick func(Day) string, after time.Time, loc *time.Location) time.Time {
	a := after.In(loc)
	for i := 0; i <= 8; i++ {
		day := time.Date(a.Year(), a.Month(), a.Day()+i, 12, 0, 0, 0, loc)
		s := pick(days[DayIDs[day.Weekday()]])
		if !clockTime.MatchString(s) {
			continue
		}
		hh, _ := strconv.Atoi(s[:2])
		mm, _ := strconv.Atoi(s[3:])
		if t := onDate(day.Year(), day.Month(), day.Day(), hh, mm, loc); t.After(after) {
			return t
		}
	}
	return time.Time{}
}

// NextOff is the next time to switch off after `after`, or zero.
func (c Config) NextOff(after time.Time, loc *time.Location) time.Time {
	if !c.Enabled {
		return time.Time{}
	}
	return next(c.Days, func(d Day) string { return d.Off }, after, loc)
}

// NextWake is the clock wake that belongs to switching off at `off`, or zero.
func (c Config) NextWake(off time.Time, loc *time.Location) time.Time {
	if !c.WakeClock || off.IsZero() {
		return time.Time{}
	}
	// A wake exactly the margin later counts; next looks for a time after.
	return next(c.Days, func(d Day) string { return d.Wake }, off.Add(wakeMargin-time.Second), loc)
}
