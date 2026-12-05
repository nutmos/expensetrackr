package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Migration 11 -> 12: an asset sale may have a principal of 0 (issue #257).
//
// When the principal of an asset was already recovered by earlier partial
// sales, its value can be 0 while it still earns; selling it then moves
// nothing off the asset and the whole proceeds are profit. Such a row is an
// asset_sale with amount_minor = 0 and a gain (gain_loss_minor > 0), so the
// account still receives more than 0. transactions_amount_minor_check is
// replaced; every existing row still satisfies it.
func allowZeroPrincipalSale(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `ALTER TABLE transactions
		DROP CONSTRAINT IF EXISTS transactions_amount_minor_check,
		ADD CONSTRAINT transactions_amount_minor_check CHECK (
			amount_minor > 0
			OR (type = 'beginning_balance' AND amount_minor = 0)
			OR (type = 'asset_sale' AND amount_minor = 0 AND COALESCE(gain_loss_minor, 0) > 0))`); err != nil {
		return fmt.Errorf("allow zero principal asset sale: %w", err)
	}
	return nil
}
