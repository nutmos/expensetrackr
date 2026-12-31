package store

import (
	"context"
	"database/sql"
	"fmt"
	"math/big"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// adjustment describes the Balance Adjustment implied by a manual edit.
type adjustment struct {
	field     string // "balance" (asset) or "debt" (liability)
	old, new  int64  // minor units at the balance's scale
	amount    int64  // |new - old| > 0
	direction transaction.Direction
}

// adjustmentFor returns the adjustment a manual edit from cur to next implies,
// or ok=false when there is none:
//
//   - the edited amount is balance for an asset and debt for a liability; a
//     limit change is not money moving and is never an adjustment;
//   - no change in that amount (e.g. a rename or a limit-only edit): none;
//   - a currency change in the same edit: none (the old and new amounts are in
//     different currencies; this is only possible while no transaction
//     references the balance, see ErrBalanceInUse).
//
// cur can still be at another scale than next when its amount has decimals
// that the currency no longer allows (see currentScale). It is then cut to
// next's scale, which is off by less than one minor unit.
//
// A missing amount counts as 0.
func adjustmentFor(cur, next balance.Balance) (adjustment, bool) {
	if cur.Currency != next.Currency {
		return adjustment{}, false
	}
	a := adjustment{field: "balance"}
	oldP, newP := cur.BalanceMinor, next.BalanceMinor
	if cur.Type.IsLiability() {
		a.field, oldP, newP = "debt", cur.DebtMinor, next.DebtMinor
	}
	if oldP != nil {
		old := money.RescaleMinor(big.NewInt(*oldP), cur.Scale, next.Scale)
		if !old.IsInt64() {
			return adjustment{}, false
		}
		a.old = old.Int64()
	}
	if newP != nil {
		a.new = *newP
	}
	if a.new > a.old {
		a.amount, a.direction = a.new-a.old, transaction.Increase
	} else if a.new < a.old {
		a.amount, a.direction = a.old-a.new, transaction.Decrease
	} else {
		return adjustment{}, false
	}
	return a, true
}

// recordBalanceAdjustment inserts the balance_adjustment transaction for a
// manual edit from cur to next (if any), inside the caller's database
// transaction. The edit already set the new value, so the row's effect is
// not applied again; it is stored as applied (balance_applied = true), so a
// later edit or delete of the adjustment moves the balance by the difference. spentAt comes from the store clock (with its local UTC offset).
func recordBalanceAdjustment(ctx context.Context, tx *sql.Tx, userUID string, cur, next balance.Balance, createdAt string, spentAt time.Time) error {
	a, ok := adjustmentFor(cur, next)
	if !ok {
		return nil
	}
	uid, err := common_type.NewUID()
	if err != nil {
		return err
	}
	at := spentAt.Truncate(time.Second)
	note := fmt.Sprintf("Manual edit of %s: %s → %s", a.field,
		money.FormatAmount(a.old, next.Scale), money.FormatAmount(a.new, next.Scale))
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, account, spent_at, spent_at_utc, note, created_at, version, balance_applied, adjustment_direction)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 1, true, $13)`,
		uid, userUID, string(transaction.BalanceAdjustment), a.amount, next.Scale, next.Currency, cur.UID, next.Name,
		at.Format(time.RFC3339), at.UTC(), note, createdAt, string(a.direction)); err != nil {
		return fmt.Errorf("record balance adjustment: %w", err)
	}
	// A beginning balance dated in the future comes back to the adjustment.
	return pullBeginningBalances(ctx, tx, userUID, transaction.Transaction{
		Type: transaction.BalanceAdjustment, BalanceUID: cur.UID, SpentAt: at.Format(time.RFC3339), SpentTime: at,
	}, createdAt)
}
