package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Migration 15 -> 16: planned transactions (issue #386,
// docs/planned-transactions.md).
//
// transactions.status is 'posted' (it happened) or 'planned' (it has not
// happened yet). A planned row's effect is not in its balances, so it never
// has balance_applied, and the types only the server records are never
// planned. transactions.auto_post says that a planned row is posted by the
// server on its date instead of by the user; a posted row never has it.
//
// Every existing row becomes 'posted', also one dated in the future: its
// effect is already in its balances. The new checks hold for all of them.
func addPlannedStatus(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `ALTER TABLE transactions
		ADD COLUMN status text NOT NULL DEFAULT 'posted'
			CONSTRAINT transactions_status_check CHECK (status IN ('posted', 'planned')),
		ADD COLUMN auto_post boolean NOT NULL DEFAULT false,
		ADD CONSTRAINT transactions_planned_check CHECK (
			status = 'posted'
			OR (NOT balance_applied AND type NOT IN ('balance_adjustment', 'beginning_balance'))),
		ADD CONSTRAINT transactions_auto_post_check CHECK (status = 'planned' OR NOT auto_post)`); err != nil {
		return fmt.Errorf("add planned status: %w", err)
	}
	// Finds the due rows of all users. It holds only planned rows, as
	// transactions_auto_post_check allows auto_post on no other, so posting a
	// row takes it out.
	if _, err := tx.ExecContext(ctx, `CREATE INDEX transactions_auto_post_idx ON transactions (spent_at_utc, id) WHERE auto_post`); err != nil {
		return fmt.Errorf("index auto_post: %w", err)
	}
	return nil
}
