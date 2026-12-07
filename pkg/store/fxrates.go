package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// FXLookup returns the cached rate for (base, quote) at the requested date
// ("latest" or YYYY-MM-DD): the rate text, the date it applies to, its
// source ("frankfurter" or "currency_api") and when the lookup was fetched.
// ok is false on a cache miss.
func (s *Store) FXLookup(ctx context.Context, base, quote, requested string) (rate, rateDate, source string, fetchedAt time.Time, ok bool, err error) {
	var date time.Time
	err = s.db.QueryRowContext(ctx, `
		SELECT r.rate, r.rate_date, r.source, l.fetched_at FROM fx_rate_lookups l
		JOIN fx_rates r ON r.base = l.base AND r.quote = l.quote AND r.rate_date = l.rate_date
		WHERE l.base = $1 AND l.quote = $2 AND l.requested_date = $3`, base, quote, requested).Scan(&rate, &date, &source, &fetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", time.Time{}, false, nil
	}
	if err != nil {
		return "", "", "", time.Time{}, false, fmt.Errorf("read fx cache: %w", err)
	}
	return rate, dateOnly(date), source, fetchedAt.UTC(), true, nil
}

// FXStore caches a fetched rate (from source) and the requested -> rate date
// mapping.
func (s *Store) FXStore(ctx context.Context, base, quote, requested, rateDate, rate, source string, fetchedAt time.Time) error {
	at := fetchedAt.UTC().Format(time.RFC3339)
	return s.inTx(ctx, "write fx cache", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO fx_rates (base, quote, rate_date, rate, source, fetched_at) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (base, quote, rate_date) DO UPDATE SET rate = excluded.rate, source = excluded.source, fetched_at = excluded.fetched_at`,
			base, quote, rateDate, rate, source, at); err != nil {
			return fmt.Errorf("write fx cache: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO fx_rate_lookups (base, quote, requested_date, rate_date, fetched_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (base, quote, requested_date) DO UPDATE SET rate_date = excluded.rate_date, fetched_at = excluded.fetched_at`,
			base, quote, requested, rateDate, at); err != nil {
			return fmt.Errorf("write fx cache: %w", err)
		}
		return nil
	})
}
