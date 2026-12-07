package timerange

import (
	"errors"
	"testing"
	"time"
)

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestParseZone(t *testing.T) {
	cases := []struct {
		in     string
		offset int // seconds east of UTC at 2026-10-01 12:00 UTC
	}{
		{"UTC", 0},
		{"utc", 0},
		{"Z", 0},
		{" +07:00 ", 7 * 3600},
		{"-0530", -(5*3600 + 30*60)},
		{"+07", 7 * 3600},
		{"Asia/Bangkok", 7 * 3600},
		{"America/New_York", -4 * 3600},
	}
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range cases {
		loc, err := ParseZone(tc.in)
		if err != nil {
			t.Errorf("ParseZone(%q): %v", tc.in, err)
			continue
		}
		if _, off := at.In(loc).Zone(); off != tc.offset {
			t.Errorf("ParseZone(%q) offset = %d, want %d", tc.in, off, tc.offset)
		}
	}
	for _, in := range []string{"", "  ", "Local", "Nowhere/City", "+25:00", "+7:00x", "bangkok"} {
		if _, err := ParseZone(in); !errors.Is(err, ErrZone) {
			t.Errorf("ParseZone(%q) error = %v, want ErrZone", in, err)
		}
	}
}

func TestParseBound(t *testing.T) {
	bkk := mustZone(t, "Asia/Bangkok")
	cases := []struct {
		in   string
		loc  *time.Location
		end  bool
		want string
	}{
		{"2026-10-01", time.UTC, false, "2026-10-01T00:00:00Z"},
		{"2026-10-01", time.UTC, true, "2026-10-01T23:59:59.999999999Z"},
		{" 2026-10-01 ", bkk, false, "2026-10-01T00:00:00+07:00"},
		{"2026-10-01", bkk, true, "2026-10-01T23:59:59.999999999+07:00"},
		// A date-time keeps its own offset; loc and end do not apply.
		{"2026-10-01T09:30:00+08:00", bkk, true, "2026-10-01T09:30:00+08:00"},
		{"2026-10-01T09:30:00Z", bkk, false, "2026-10-01T09:30:00Z"},
	}
	for _, tc := range cases {
		got, err := ParseBound(tc.in, tc.loc, tc.end)
		if err != nil {
			t.Errorf("ParseBound(%q, %v, %v): %v", tc.in, tc.loc, tc.end, err)
			continue
		}
		if s := got.Format(time.RFC3339Nano); s != tc.want {
			t.Errorf("ParseBound(%q, %v, %v) = %s, want %s", tc.in, tc.loc, tc.end, s, tc.want)
		}
	}
	for _, in := range []string{"", "2026-13-01", "2026-10-01T09:30:00", "yesterday"} {
		if _, err := ParseBound(in, time.UTC, false); !errors.Is(err, ErrBound) {
			t.Errorf("ParseBound(%q) error = %v, want ErrBound", in, err)
		}
	}
}

func TestParseMonth(t *testing.T) {
	bkk := mustZone(t, "Asia/Bangkok")
	got, err := ParseMonth(" 2026-11 ", bkk)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 1, 0, 0, 0, 0, bkk); !got.Equal(want) || got.Location() != bkk {
		t.Errorf("ParseMonth = %v, want %v", got, want)
	}
	for _, in := range []string{"", "2026-13", "10-2026", "2026-11-01"} {
		if _, err := ParseMonth(in, time.UTC); !errors.Is(err, ErrMonth) {
			t.Errorf("ParseMonth(%q) error = %v, want ErrMonth", in, err)
		}
	}
}

func TestBoundaries(t *testing.T) {
	ny := mustZone(t, "America/New_York")
	// 2026-03-08 is 23 hours long in New York (DST starts), 2026-11-01 25.
	short := time.Date(2026, 3, 8, 15, 4, 5, 6, ny)
	long := time.Date(2026, 11, 1, 15, 4, 5, 6, ny)

	if got, want := EndOfDay(short).Sub(StartOfDay(short)), 23*time.Hour-time.Nanosecond; got != want {
		t.Errorf("short day length = %v, want %v", got, want)
	}
	if got, want := EndOfDay(long).Sub(StartOfDay(long)), 25*time.Hour-time.Nanosecond; got != want {
		t.Errorf("long day length = %v, want %v", got, want)
	}
	if got, want := NextDay(time.Date(2026, 12, 31, 8, 0, 0, 0, ny)), time.Date(2027, 1, 1, 0, 0, 0, 0, ny); !got.Equal(want) {
		t.Errorf("NextDay(Dec 31) = %v, want %v", got, want)
	}

	feb := time.Date(2028, 2, 14, 10, 0, 0, 0, time.UTC) // leap year
	if got, want := StartOfMonth(feb), time.Date(2028, 2, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("StartOfMonth = %v, want %v", got, want)
	}
	if got, want := EndOfMonth(feb), time.Date(2028, 2, 29, 23, 59, 59, 999999999, time.UTC); !got.Equal(want) {
		t.Errorf("EndOfMonth = %v, want %v", got, want)
	}
	if got, want := NextMonth(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("NextMonth(Dec) = %v, want %v", got, want)
	}
	if loc := EndOfDay(short).Location(); loc != ny {
		t.Errorf("EndOfDay location = %v, want %v", loc, ny)
	}
}
