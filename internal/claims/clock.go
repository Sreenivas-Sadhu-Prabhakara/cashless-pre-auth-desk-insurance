package claims

import (
	"fmt"
	"strings"
	"time"
)

// IST is India Standard Time. India keeps one zone and no daylight saving, so a
// fixed offset is exact and the binary needs no time-zone database.
var IST = time.FixedZone("IST", 5*3600+30*60)

// futureSlack is how far ahead of the desk's own clock a typed event time may
// be before it is refused. It covers a wall clock a few minutes fast, not a
// booking for tomorrow.
const futureSlack = 5 * time.Minute

// ParseMoment reads a date and time as typed in a browser's datetime-local
// field ("2026-12-29T10:15", seconds optional), or a bare date, as India
// Standard Time. An empty string gives the zero time, which callers read as
// "now, at the moment this is saved".
func ParseMoment(text string) (time.Time, error) {
	s := strings.TrimSpace(text)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, IST); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(IST), nil
	}
	return time.Time{}, fmt.Errorf("%q is not a date and time (use 2026-12-29T10:15, India Standard Time)", text)
}

// ParseDay reads a calendar date, "2026-12-29".
func ParseDay(text string) (time.Time, error) {
	s := strings.TrimSpace(text)
	t, err := time.ParseInLocation("2006-01-02", s, IST)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a date (use 2026-12-29)", text)
	}
	return t, nil
}

// DayOf is the IST calendar date of a moment, at midnight.
func DayOf(t time.Time) time.Time {
	y, m, d := t.In(IST).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, IST)
}

// DaysBetween counts whole calendar days from a to b in IST (b later is positive).
func DaysBetween(a, b time.Time) int {
	return int(DayOf(b).Sub(DayOf(a)) / (24 * time.Hour)) // exact: a fixed zone has 24-hour days
}

// CeilMinutes is an elapsed duration in whole minutes, rounded up, so that
// 60 minutes and 30 seconds reads as 61 and never as a reassuring 60.
func CeilMinutes(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	m := int(d / time.Minute)
	if d%time.Minute != 0 {
		m++
	}
	return m
}

// FormatMoment writes a time for people: "2026-12-29 10:15 IST".
func FormatMoment(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(IST).Format("2006-01-02 15:04") + " IST"
}
