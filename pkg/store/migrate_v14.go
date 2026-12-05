package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Migration 13 -> 14: a second exchange-rate source (docs/exchange-rates.md).
//
// Rates now come from Frankfurter (ECB) or, for the currencies the ECB does
// not publish, from the currency-api. The rate cache records where each
// rate came from (fx_rates.source; every rate cached so far came from
// Frankfurter), and a transfer converted at a currency-api rate is stored
// with rate_source 'currency_api', so the check on rate_source is widened.
func addRateSources(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{
		`ALTER TABLE fx_rates ADD COLUMN source text NOT NULL DEFAULT 'frankfurter'
			CONSTRAINT fx_rates_source_check CHECK (source IN ('frankfurter', 'currency_api'))`,
		`ALTER TABLE transactions DROP CONSTRAINT transactions_rate_source_check`,
		`ALTER TABLE transactions ADD CONSTRAINT transactions_rate_source_check
			CHECK (rate_source IN ('frankfurter', 'currency_api', 'manual'))`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("add rate sources: %w", err)
		}
	}
	return nil
}
