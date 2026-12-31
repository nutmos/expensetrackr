package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// applyBalanceEffects moves balances for a transaction write, inside the
// caller's database transaction tx:
//
//   - old (update/delete): its effect is reversed, if it ever applied one
//     (old.AdjustsBalances).
//   - next (create/update): its effect is applied (if next.AdjustsBalances;
//     a planned transaction is only checked).
//     Every balance it references must exist and use the transaction's
//     currency, else a *validate.ValidationError on balance_uid /
//     to_balance_uid is returned. A cross-currency transfer moves the
//     destination by to_amount in to_currency (see docs/exchange-rates.md);
//     reversal always uses the stored values, never a fresh rate.
//
// Deltas are summed per balance, so each touched balance is written once
// (version +1, updated_at = now); a balance whose net change is zero (e.g. an
// edit of the note only) is not written at all. A reversed balance that no
// longer exists (deleted) is skipped. See transaction.Effects for the sign
// rules; a balance adjustment's effect (Effect.ByAmount) is converted to a
// value change with the locked balance's kind.
func applyBalanceEffects(ctx context.Context, tx *sql.Tx, userUID string, old, next *transaction.Transaction, now string) error {
	var olds []*transaction.Transaction
	if old != nil {
		olds = []*transaction.Transaction{old}
	}
	return applyEffects(ctx, tx, userUID, olds, next, now)
}

// reverseBalanceEffects reverses the effects of several removed transactions
// at once (see applyBalanceEffects), summed per balance so each touched
// balance is written once. Balances that no longer exist are skipped.
func reverseBalanceEffects(ctx context.Context, tx *sql.Tx, userUID string, olds []*transaction.Transaction, now string) error {
	return applyEffects(ctx, tx, userUID, olds, nil, now)
}

// applyEffects is applyBalanceEffects for any number of reversed
// transactions (olds) and at most one applied one (next).
func applyEffects(ctx context.Context, tx *sql.Tx, userUID string, olds []*transaction.Transaction, next *transaction.Transaction, now string) error {
	// The caller already holds these locks (it takes them before touching any
	// transaction row; see inTx), so this never waits: it reads the rows as
	// they are now. They can't change until this transaction ends, so the
	// absolute writes below lose no concurrent update.
	locked, err := lockBalances(ctx, tx, userUID, append(olds[:len(olds):len(olds)], next)...)
	if err != nil {
		return err
	}
	deltas := map[string]int64{}
	var order []string
	reversedCurrency := map[string]string{}
	overflow := false // a sum of many reversals that does not fit in int64
	add := func(uid string, d int64) {
		if _, ok := deltas[uid]; !ok {
			order = append(order, uid)
		}
		sum, ok := addInt64(deltas[uid], d)
		if !ok {
			overflow = true
		}
		deltas[uid] = sum
	}
	for _, old := range olds {
		if old == nil || !old.AdjustsBalances {
			continue
		}
		for _, ef := range old.Effects() {
			uid := string(ef.BalanceUID)
			b, ok := locked[uid]
			if !ok {
				continue // balance deleted since: nothing left to adjust
			}
			if err := checkScale(b, *old, ef); err != nil {
				return err
			}
			add(uid, -ef.ValueDelta(b.Type.IsLiability()))
			reversedCurrency[uid] = effectCurrency(*old, ef)
		}
	}
	if next != nil {
		for _, ef := range next.Effects() {
			uid := string(ef.BalanceUID)
			b, ok := locked[uid]
			if !ok {
				return validate.NewFieldError(ef.Field, "does not match any balance")
			}
			if want := effectCurrency(*next, ef); b.Currency != want {
				msg := fmt.Sprintf("balance %q is in %s but the transaction is in %s; the currencies must match", b.Name, b.Currency, want)
				if ef.Field == transaction.FieldToBalanceUID && next.Type == transaction.Transfer {
					msg = fmt.Sprintf("balance %q is in %s but to_currency is %s", b.Name, b.Currency, want)
				}
				return validate.NewFieldError(ef.Field, msg)
			}
			if err := checkScale(b, *next, ef); err != nil {
				return err
			}
			if next.AdjustsBalances {
				add(uid, ef.ValueDelta(b.Type.IsLiability()))
			}
		}
	}
	if overflow {
		return validate.NewFieldError("amount", "the combined change is out of range")
	}
	for _, uid := range order {
		d := deltas[uid]
		if d == 0 {
			continue
		}
		b, ok := locked[uid]
		if !ok {
			continue // balance deleted since: nothing left to adjust
		}
		if cur, ok := reversedCurrency[uid]; ok && cur != b.Currency {
			// Prevented by UpdateBalanceWith (currency is fixed while
			// transactions reference a balance); never mix minor units.
			return fmt.Errorf("balance %s is in %s but its transaction was recorded in %s; refusing to adjust", uid, b.Currency, cur)
		}
		if err := b.ApplyValueDelta(d); err != nil {
			if errors.Is(err, balance.ErrOverflow) {
				return validate.NewFieldError("amount", fmt.Sprintf("would put balance %q out of range", b.Name))
			}
			return err
		}
		if _, err := tx.ExecContext(ctx,
			// b may have been read at another scale than it is stored at
			// (see currentScale), so every amount is written with the scale.
			`UPDATE balances SET amount_scale = $1, balance_minor = $2, debt_minor = $3, limit_minor = $4, version = version + 1, updated_at = $5 WHERE id = $6`,
			b.Scale, nullable(b.BalanceMinor), nullable(b.DebtMinor), nullable(b.LimitMinor), now, b.ID); err != nil {
			return fmt.Errorf("adjust balance %s: %w", uid, err)
		}
	}
	return nil
}

// checkScale refuses to add an effect of e to b when their minor units have
// different scales. They are both read at the currency's current scale, so
// this happens only when one of them could not be converted exactly.
func checkScale(b balance.Balance, e transaction.Transaction, ef transaction.Effect) error {
	if scale := effectScale(e, ef); scale != b.Scale {
		return validate.NewFieldError(ef.Field, fmt.Sprintf(
			"balance %q is stored with %d decimals of %s but the transaction with %d; edit the one with more decimals so that both have the number %s uses now",
			b.Name, b.Scale, b.Currency, scale, b.Currency))
	}
	return nil
}

func effectCurrency(e transaction.Transaction, ef transaction.Effect) string {
	if ef.Currency != "" {
		return ef.Currency
	}
	return e.Currency
}

// lockBalances takes row locks (SELECT ... FOR UPDATE) on the user's
// balances referenced by txs, in uid order, and returns them by uid. That
// includes a linked asset whose value the transaction does not move (return
// on investment): its beginning balance may move (pullBeginningBalances).
// Missing balances are simply absent; the caller reports them.
func lockBalances(ctx context.Context, tx *sql.Tx, userUID string, txs ...*transaction.Transaction) (map[string]balance.Balance, error) {
	var uids []string
	for _, e := range txs {
		if e != nil {
			uids = append(uids, balanceRefs(*e)...)
		}
	}
	return lockBalanceUIDs(ctx, tx, userUID, uids)
}

// balanceRefs returns the uids of the balances e references.
func balanceRefs(e transaction.Transaction) []string {
	uids := []string{string(e.BalanceUID)}
	if e.ToBalanceUID != nil {
		uids = append(uids, string(*e.ToBalanceUID))
	}
	return uids
}

// lockBalanceUIDs takes row locks on the user's balances with the given uids
// (duplicates allowed), in uid order, and returns them by uid. Missing
// balances are simply absent.
func lockBalanceUIDs(ctx context.Context, tx *sql.Tx, userUID string, list []string) (map[string]balance.Balance, error) {
	seen := map[string]bool{}
	var uids []string
	for _, u := range list {
		if !seen[u] {
			seen[u] = true
			uids = append(uids, u)
		}
	}
	out := map[string]balance.Balance{}
	if len(uids) == 0 {
		return out, nil
	}
	sort.Strings(uids)
	rows, err := tx.QueryContext(ctx,
		`SELECT `+balanceCols+` FROM balances WHERE user_uid = $1 AND uid = ANY($2::uuid[]) ORDER BY uid FOR UPDATE`, userUID, uids)
	if err != nil {
		return nil, fmt.Errorf("lock balances: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		b, err := scanBalance(rows)
		if err != nil {
			return nil, fmt.Errorf("lock balances: %w", err)
		}
		out[string(b.UID)] = b
	}
	return out, rows.Err()
}

func balanceByUIDTx(ctx context.Context, tx *sql.Tx, userUID, uid string) (balance.Balance, error) {
	b, err := scanBalance(tx.QueryRowContext(ctx, `SELECT `+balanceCols+` FROM balances WHERE uid = $1 AND user_uid = $2`, uid, userUID))
	if errors.Is(err, sql.ErrNoRows) {
		return balance.Balance{}, ErrNotFound
	}
	return b, err
}

// addInt64 returns a+b and whether it did not overflow.
func addInt64(a, b int64) (int64, bool) {
	s := a + b
	if (b > 0 && s < a) || (b < 0 && s > a) {
		return 0, false
	}
	return s, true
}
