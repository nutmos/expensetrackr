package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Migration 11 -> 12: close the account on the last debt repayment (issue
// #260).
//
// transactions.close_account records that a repay_debt was the last
// repayment of its debt: the store hid the repaid balance (to_balance_uid)
// when the transaction was saved. It is set only on a repay_debt. No
// existing row has it, so the new check holds without changing data.
func addCloseAccount(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `ALTER TABLE transactions
		ADD COLUMN close_account boolean NOT NULL DEFAULT false,
		ADD CONSTRAINT transactions_close_account_check CHECK (type = 'repay_debt' OR NOT close_account)`); err != nil {
		return fmt.Errorf("add close_account: %w", err)
	}
	return nil
}
