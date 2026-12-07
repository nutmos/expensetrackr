// Package timerange parses the time zones, dates and months clients send as
// filters and computes calendar boundaries (days, months) in a time zone. It
// has no HTTP dependency, so the API, the reports and the MCP client share it.
package timerange

import (
	"errors"
	"strings"
	"time"

	// IANA zone names (Asia/Bangkok) must load everywhere: the server image
	// (Alpine) ships no zoneinfo, so the database is embedded (~450 KB).
	_ "time/tzdata"
)

// MonthLayout is the layout of a month value, e.g. 2026-11.
const MonthLayout = "2006-01"

var (
	// ErrZone is returned by ParseZone for an unknown zone or offset.
	ErrZone = errors.New("must be an IANA time zone (e.g. Asia/Bangkok) or a UTC offset (e.g. +07:00)")
	// ErrBound is returned by ParseBound for a value that is neither a date
	// nor a date-time with an offset.
	ErrBound = errors.New("must be a date (YYYY-MM-DD) or an RFC 3339 / ISO 8601 date-time with a timezone offset, e.g. 2026-10-06 or 2026-10-06T21:06:00+08:00")
	// ErrMonth is returned by ParseMonth for a value that is not YYYY-MM.
	ErrMonth = errors.New("must be a month as YYYY-MM, e.g. 2026-11")
)

// ParseZone reads a time zone: "UTC", "Z", an offset ("+07:00", "-0530",
// "+07") or an IANA time zone name ("Asia/Bangkok"). "Local" is rejected: it
// would mean the server's zone, not the client's.
func ParseZone(raw string) (*time.Location, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ErrZone
	}
	if raw == "Z" || strings.EqualFold(raw, "UTC") {
		return time.UTC, nil
	}
	if raw[0] == '+' || raw[0] == '-' {
		for _, layout := range []string{"-07:00", "-0700", "-07"} {
			if t, err := time.Parse(layout, raw); err == nil {
				_, off := t.Zone()
				return time.FixedZone(raw, off), nil
			}
		}
	} else if loc, err := time.LoadLocation(raw); err == nil && raw != "Local" {
		return loc, nil
	}
	return nil, ErrZone
}

// ParseDay parses a plain date (YYYY-MM-DD, surrounding space ignored) as
// the start of that day in loc.
func ParseDay(raw string, loc *time.Location) (time.Time, error) {
	return time.ParseInLocation(time.DateOnly, strings.TrimSpace(raw), loc)
}

// ParseBound parses an inclusive range bound: a plain date (YYYY-MM-DD),
// meaning the whole day in loc, so its first instant, or its last with
// end, or an RFC 3339 date-time with an explicit offset, taken as is.
func ParseBound(raw string, loc *time.Location, end bool) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if d, err := ParseDay(raw, loc); err == nil {
		if end {
			return EndOfDay(d), nil
		}
		return d, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, ErrBound
	}
	return t, nil
}

// ParseMonth parses a month (YYYY-MM) as its first instant in loc.
func ParseMonth(raw string, loc *time.Location) (time.Time, error) {
	m, err := time.ParseInLocation(MonthLayout, strings.TrimSpace(raw), loc)
	if err != nil {
		return time.Time{}, ErrMonth
	}
	return m, nil
}

// StartOfDay is the first instant of t's day, in t's location.
func StartOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// NextDay is the first instant of the day after t's, in t's location.
func NextDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
}

// EndOfDay is the last instant of t's day, in t's location. A day is not
// always 24 hours (daylight saving time), so it is computed from the next
// day's start.
func EndOfDay(t time.Time) time.Time { return NextDay(t).Add(-time.Nanosecond) }

// StartOfMonth is the first instant of t's month, in t's location.
func StartOfMonth(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
}

// NextMonth is the first instant of the month after t's, in t's location.
func NextMonth(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
}

// EndOfMonth is the last instant of t's month, in t's location.
func EndOfMonth(t time.Time) time.Time { return NextMonth(t).Add(-time.Nanosecond) }
