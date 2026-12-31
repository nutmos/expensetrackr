// Package posting resolves what a transaction refers to and posts planned
// transactions (docs/planned-transactions.md). The handlers, the background
// Job and the confirm endpoint share it. It runs no SQL of its own.
package posting

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// ErrNoFX is the error of a rate lookup without an exchange-rate service.
var ErrNoFX = fmt.Errorf("%w: no exchange-rate service configured", fx.ErrUnavailable)

// Attach resolves everything a validated transaction refers to, among
// userUID's records:
//
//   - balance_uid: must exist and be allowed for e.Type; sets e.Account;
//   - category_uid (if any): must exist and match the type (attachCategory);
//   - to_balance_uid (transfer, asset purchase, return on investment): must
//     exist and be allowed as destination; sets e.ToAccount;
//   - for a transfer, the cross-currency fields
//     (transaction.ConvertTransfer), which may call rate. prev is the stored
//     transaction being replaced or posted.
//
// It first resolves e's status and auto_post, which may depend on prev.
//
// A missing or unsuitable reference is a *validate.ValidationError on that
// field.
func Attach(ctx context.Context, st *store.Store, userUID string, e *transaction.Transaction, in transaction.CreateInput, prev *transaction.Transaction, rate transaction.RateFunc) error {
	e.ResolveStatus(in, prev)
	b, err := st.GetBalanceByUID(ctx, userUID, e.BalanceUID)
	if errors.Is(err, store.ErrNotFound) {
		return validate.NewFieldError("balance_uid", "does not match any balance")
	}
	if err != nil {
		return err
	}
	if err := e.AttachPaymentBalance(b); err != nil {
		return err
	}
	if err := attachCategory(ctx, st, userUID, e); err != nil {
		return err
	}
	if !e.Type.HasDestination() || e.ToBalanceUID == nil {
		e.ToBalanceUID, e.ToAccount = nil, nil
		return e.ConvertTransfer(in, b, balance.Balance{}, prev, rate)
	}
	to, err := st.GetBalanceByUID(ctx, userUID, *e.ToBalanceUID)
	if errors.Is(err, store.ErrNotFound) {
		return validate.NewFieldError("to_balance_uid", "does not match any balance")
	}
	if err != nil {
		return err
	}
	if err := e.AttachDestinationBalance(to); err != nil {
		return err
	}
	return e.ConvertTransfer(in, b, to, prev, rate)
}

// attachCategory resolves e.CategoryUID (if any) among userUID's categories
// and checks it matches the transaction type, and does the same for the
// category of every split. Only the uids are stored.
func attachCategory(ctx context.Context, st *store.Store, userUID string, e *transaction.Transaction) error {
	if len(e.Splits) > 0 {
		cats, err := st.ListCategories(ctx, userUID, "")
		if err != nil {
			return err
		}
		byUID := make(map[common_type.UID]category.Category, len(cats))
		for _, cat := range cats {
			byUID[cat.UID] = cat
		}
		if err := e.AttachSplitCategories(byUID); err != nil {
			return err
		}
	}
	if e.CategoryUID == nil {
		return nil
	}
	cat, err := st.GetCategoryByUID(ctx, userUID, *e.CategoryUID)
	if errors.Is(err, store.ErrNotFound) {
		return validate.NewFieldError("category_uid", "does not match any category")
	}
	if err != nil {
		return err
	}
	return e.AttachCategory(cat)
}

// Poster posts planned transactions.
type Poster struct {
	Store *store.Store
	// FX looks up the rate of a cross-currency transfer; nil means no rate
	// service.
	FX *fx.Client
}

// Post posts cur, a planned transaction of userUID as the caller read it,
// keeping everything about it but its status. spentAt, if not nil, becomes
// its spent_at. The balances and category are resolved again, and a market
// exchange rate is looked up (before the database transaction opens); a
// manual to_amount is kept.
//
// The write happens only if the row is still at cur.Version:
// store.ErrVersionConflict or store.ErrNotFound means it was edited, posted or
// deleted since, and nothing is written. A transaction that is not planned is
// returned unchanged.
func (p Poster) Post(ctx context.Context, userUID string, cur transaction.Transaction, spentAt *time.Time) (transaction.Transaction, error) {
	if cur.Status != transaction.Planned {
		return cur, nil
	}
	next := cur
	next.Status = transaction.Posted
	// Resolving writes the category uids; don't change the caller's splits.
	next.Splits = append([]transaction.Split(nil), cur.Splits...)
	if spentAt != nil {
		next.SpentTime = spentAt.Truncate(time.Second)
		next.SpentAt = next.SpentTime.Format(time.RFC3339)
	}
	var in transaction.CreateInput
	if cur.RateSource != nil && *cur.RateSource == transaction.RateSourceManual && cur.ToAmount != nil {
		in.ToAmount = money.DecimalInput(*cur.ToAmount)
	}
	err := Attach(ctx, p.Store, userUID, &next, in, &cur, func(from, to, date string, loc *time.Location) (fx.Quote, error) {
		if p.FX == nil {
			return fx.Quote{}, ErrNoFX
		}
		return p.FX.Rate(ctx, from, to, date, loc)
	})
	if err != nil {
		return transaction.Transaction{}, err
	}
	return p.Store.UpdateWith(ctx, userUID, cur.ID, store.WriteOptions{Version: cur.Version},
		func(transaction.Transaction) (transaction.Transaction, error) { return next, nil })
}
