package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Migration 10 -> 11: split transactions (issue #237).
//
// transactions.splits holds the parts of a split expense or income, as a
// jsonb array of 2 or more objects {"amount_minor", "category_uid", "note"}
// (amounts in the transaction currency at amount_scale; see
// transaction.Split). NULL means the transaction is not split. A split
// transaction has no category_uid of its own (each split has one) and its
// amount_minor is the sum of the splits (checked by the store). No existing
// row is split, so the new checks hold without changing data.
func addSplits(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `ALTER TABLE transactions
		ADD COLUMN splits jsonb CHECK (jsonb_typeof(splits) = 'array' AND jsonb_array_length(splits) >= 2),
		ADD CONSTRAINT transactions_split_rules_check CHECK (
			splits IS NULL OR (type IN ('expense', 'income') AND category_uid IS NULL))`); err != nil {
		return fmt.Errorf("add splits: %w", err)
	}
	// Category filters and reference counts look splits up by containment
	// (splits @> '[{"category_uid": "..."}]').
	if _, err := tx.ExecContext(ctx, `CREATE INDEX transactions_splits_idx ON transactions USING gin (splits jsonb_path_ops) WHERE splits IS NOT NULL`); err != nil {
		return fmt.Errorf("index splits: %w", err)
	}
	return nil
}
