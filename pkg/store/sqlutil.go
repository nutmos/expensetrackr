package store

import (
	"database/sql"
	"time"
)

// Conversions between Go values and nullable SQL columns, for every table.
//
// Arguments (writes): nil or "" become NULL. Results (scans): a NULL column
// becomes a nil pointer. Timestamps are stored as UTC RFC 3339 strings (ts).

// nullable is *p as a query argument, or NULL when p is nil.
func nullable[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// nullIfEmpty is s as a query argument, or NULL when s is "".
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ts formats a timestamp as stored and returned by the API: RFC 3339, UTC,
// whole seconds.
func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// nullTime is *t as a query argument formatted with ts, or NULL when t is
// nil.
func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// dateOnly formats a date column as YYYY-MM-DD.
func dateOnly(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// nullTS formats a nullable timestamptz like ts (RFC 3339, UTC, seconds);
// nil when NULL.
func nullTS(t sql.NullTime) *string {
	if !t.Valid {
		return nil
	}
	s := ts(t.Time)
	return &s
}

// timePtr is a nullable timestamptz as a *time.Time in UTC.
func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

// strPtr is a nullable text column as a *string.
func strPtr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	s := n.String
	return &s
}

// int64Ptr is a nullable bigint column as an *int64.
func int64Ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}
