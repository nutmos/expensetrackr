package store

import (
	"context"
	"errors"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// rescaleRows rewrites every KWD amount in the database, written with 3
// decimals, as a build that gave KWD 2 decimals would have stored it (issue
// #347). The amounts must be whole hundredths.
func (f *fixture) rescaleRows() {
	f.t.Helper()
	for _, q := range []string{
		`UPDATE balances SET amount_scale = 2, balance_minor = balance_minor / 10, debt_minor = debt_minor / 10, limit_minor = limit_minor / 10 WHERE currency = 'KWD'`,
		`UPDATE transactions SET amount_scale = 2, amount_minor = amount_minor / 10, interest_amount_minor = interest_amount_minor / 10,
			fee_amount_minor = fee_amount_minor / 10, gain_loss_minor = gain_loss_minor / 10,
			splits = (SELECT jsonb_agg(sp || jsonb_build_object('amount_minor', (sp->>'amount_minor')::bigint / 10)) FROM jsonb_array_elements(splits) sp)
		 WHERE currency = 'KWD'`,
		`UPDATE transactions SET to_amount_scale = 2, to_amount_minor = to_amount_minor / 10 WHERE to_currency = 'KWD'`,
		`UPDATE transactions SET foreign_amount_scale = 2, foreign_amount_minor = foreign_amount_minor / 10 WHERE foreign_currency = 'KWD'`,
	} {
		if _, err := f.st.db.Exec(q); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) balance(in balance.Input) balance.Balance {
	f.t.Helper()
	b := mustBalance(f.t, in)
	if err := f.st.CreateBalance(context.Background(), f.userUID, &b); err != nil {
		f.t.Fatal(err)
	}
	return b
}

func (f *fixture) stored(b balance.Balance) (scale int, minor int64) {
	f.t.Helper()
	if err := f.st.db.QueryRow(`SELECT amount_scale, coalesce(balance_minor, debt_minor) FROM balances WHERE id = $1`, b.ID).Scan(&scale, &minor); err != nil {
		f.t.Fatal(err)
	}
	return scale, minor
}

// Balances and transactions stored before a currency gained a decimal keep
// their value through every kind of write.
func TestCurrencyGainsDecimals(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	pay := f.balance(balance.Input{Name: "kwd", Type: "payment_account", Currency: "KWD", Balance: dec("110")})
	loan := f.balance(balance.Input{Name: "kwd loan", Type: "other_liability", Currency: "KWD", Debt: dec("50"), Limit: dec("200")})
	old := f.create(f.tx("expense", "10", "KWD", pay, nil))
	f.rescaleRows()
	f.want(pay, "100.000", 2) // stored as 10000 at scale 2

	fresh := f.create(f.tx("expense", "1", "KWD", pay, nil))
	f.want(pay, "99.000", 3)
	if scale, minor := f.stored(pay); scale != 3 || minor != 99000 {
		t.Errorf("stored %d at scale %d, want 99000 at 3", minor, scale)
	}

	// Editing only the note of an old transaction moves nothing.
	got, err := f.st.UpdateWith(ctx, f.userUID, old.ID, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
		if cur.Amount != "10.000" || cur.AmountMinor != 10000 {
			t.Errorf("old transaction reads as %s (%d), want 10.000 (10000)", cur.Amount, cur.AmountMinor)
		}
		cur.Note = "lunch"
		return cur, nil
	})
	if err != nil || got.AmountMinor != 10000 {
		t.Fatalf("note edit: %+v, %v", got, err)
	}
	f.want(pay, "99.000", 3)

	// Deletes give back what the transactions took.
	for _, id := range []int64{old.ID, fresh.ID} {
		if err := f.st.DeleteWith(ctx, f.userUID, id, WriteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	f.want(pay, "110.000", 5)

	// A debt moves together with its limit, which is stored at the same scale.
	f.create(f.tx("repay_debt", "20", "KWD", pay, &loan))
	f.want(pay, "90.000", 6)
	b, err := f.st.GetBalanceByUID(ctx, f.userUID, loan.UID)
	if err != nil || *b.Debt != "30.000" || *b.Limit != "200.000" || *b.Available != "170.000" {
		t.Errorf("loan: %+v, %v", b, err)
	}
}

// Deleting a balance reverses old transactions on the other balances.
func TestCurrencyGainsDecimalsDeleteBalance(t *testing.T) {
	f := newFixture(t)
	a := f.balance(balance.Input{Name: "a", Type: "payment_account", Currency: "KWD", Balance: dec("100")})
	b := f.balance(balance.Input{Name: "b", Type: "payment_account", Currency: "KWD", Balance: dec("0")})
	f.create(f.tx("transfer", "10", "KWD", a, &b))
	f.rescaleRows()
	f.create(f.tx("transfer", "1.005", "KWD", a, &b))
	f.want(a, "88.995", 3)
	if _, err := f.st.DeleteBalance(context.Background(), f.userUID, b.ID); err != nil {
		t.Fatal(err)
	}
	f.want(a, "100.000", 4)
}

func TestCurrencyGainsDecimalsManualEdit(t *testing.T) {
	f := newFixture(t)
	b := f.balance(balance.Input{Name: "kwd", Type: "payment_account", Currency: "KWD", Balance: dec("100")})
	f.rescaleRows()
	if _, err := f.edit(b, WriteOptions{}, func(in *balance.Input) { in.Name = "renamed" }); err != nil {
		t.Fatal(err)
	}
	if got := f.adjustments(); len(got) != 0 {
		t.Fatalf("a rename recorded %+v", got)
	}
	if _, err := f.edit(b, WriteOptions{}, func(in *balance.Input) { in.Balance = dec("100.005") }); err != nil {
		t.Fatal(err)
	}
	if got := f.adjustments(); len(got) != 1 || got[0].Amount != "0.005" {
		t.Errorf("adjustments = %+v, want one of 0.005", got)
	}
	f.rescaleRowsTo2(b) // the edit itself is the first write after the change
	if _, err := f.edit(b, WriteOptions{}, func(in *balance.Input) { in.Balance = dec("90") }); err != nil {
		t.Fatal(err)
	}
	if got := f.adjustments(); len(got) != 2 || got[0].Amount != "10.000" {
		t.Errorf("adjustments = %+v, want a second one of 10.000", got)
	}
}

// rescaleRowsTo2 stores b as 100.00 at scale 2.
func (f *fixture) rescaleRowsTo2(b balance.Balance) {
	f.t.Helper()
	if _, err := f.st.db.Exec(`UPDATE balances SET amount_scale = 2, balance_minor = 10000 WHERE id = $1`, b.ID); err != nil {
		f.t.Fatal(err)
	}
}

// Every amount of a row is converted, in its own currency.
func TestScanConvertsAllAmounts(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	kwd := f.balance(balance.Input{Name: "kwd", Type: "payment_account", Currency: "KWD", Balance: dec("100")})
	loan := f.balance(balance.Input{Name: "kwd loan", Type: "other_liability", Currency: "KWD", Debt: dec("50"), Limit: dec("200")})
	repay := f.tx("repay_debt", "5", "KWD", kwd, &loan)
	interest, fee := int64(1500), int64(250)
	repay.InterestAmountMinor, repay.FeeAmountMinor = &interest, &fee
	cat := transaction.UID(testCategoryUID)
	repay.CategoryUID = &cat
	repay = f.create(repay)
	cross := f.tx("transfer", "100", "THB", f.pay, &kwd)
	toMinor, toAmount, toCur, rate, source := int64(900), "0.900", "KWD", "0.009", "manual"
	cross.ToAmountMinor, cross.ToAmount, cross.ToCurrency, cross.ExchangeRate, cross.RateSource = &toMinor, &toAmount, &toCur, &rate, &source
	cross = f.create(cross)
	split := f.tx("expense", "3", "KWD", kwd, nil)
	split.CategoryUID = nil
	split.Splits = []transaction.Split{{AmountMinor: 1000, CategoryUID: testCategoryUID}, {AmountMinor: 2000, CategoryUID: testCategoryUID}}
	split = f.create(split)
	foreign := f.tx("expense", "8", "THB", f.pay, nil)
	fMinor, fAmount, fCur := int64(70), "0.070", "KWD"
	foreign.ForeignAmountMinor, foreign.ForeignAmount, foreign.ForeignCurrency = &fMinor, &fAmount, &fCur
	foreign = f.create(foreign)
	asset := f.balance(balance.Input{Name: "kwd asset", Type: "other_asset", Currency: "KWD", Balance: dec("40")})
	sale := f.tx("asset_sale", "4", "KWD", kwd, &asset)
	gain := int64(-500)
	sale.GainLossMinor = &gain
	sale = f.create(sale)
	before, _ := f.amount(kwd)
	f.rescaleRows()

	get := func(id int64) transaction.Transaction {
		t.Helper()
		e, err := f.st.Get(ctx, f.userUID, id)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	if e := get(repay.ID); *e.InterestAmount != "1.500" || *e.InterestAmountMinor != 1500 || *e.FeeAmount != "0.250" || e.AmountMinor != 5000 {
		t.Errorf("repay_debt: %+v", e)
	}
	if e := get(cross.ID); *e.ToAmount != "0.900" || *e.ToAmountMinor != 900 || e.ToScale != 3 || e.Amount != "100.00" || e.Scale != 2 {
		t.Errorf("cross-currency transfer: %+v", e)
	}
	if e := get(split.ID); e.Splits[0].AmountMinor != 1000 || e.Splits[1].Amount != "2.000" {
		t.Errorf("splits: %+v", e.Splits)
	}
	if e := get(foreign.ID); *e.ForeignAmountMinor != 70 || *e.ForeignAmount != "0.070" || e.AmountMinor != 800 {
		t.Errorf("foreign amount: %+v", e)
	}
	if e := get(sale.ID); *e.GainLossMinor != -500 || *e.GainLoss != "-0.500" || e.AmountMinor != 4000 {
		t.Errorf("asset sale: %+v", e)
	}
	if after, _ := f.amount(kwd); after != before {
		t.Errorf("balance reads as %s, want %s", after, before)
	}
	for _, id := range []int64{repay.ID, cross.ID, split.ID, sale.ID} {
		if err := f.st.DeleteWith(ctx, f.userUID, id, WriteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := f.amount(kwd); got != "100.000" {
		t.Errorf("after deleting all: %s, want 100.000", got)
	}
	if got, _ := f.amount(loan); got != "50.000" {
		t.Errorf("loan after deleting all: %s, want 50.000", got)
	}
}

// A currency that loses a decimal: amounts that still fit are converted,
// others are left alone and never mixed with amounts at another scale.
func TestCurrencyLosesDecimals(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t) // THB has 2 decimals; store pay with 3
	set := func(minor int64) {
		t.Helper()
		if _, err := f.st.db.Exec(`UPDATE balances SET amount_scale = 3, balance_minor = $1 WHERE id = $2`, minor, f.pay.ID); err != nil {
			t.Fatal(err)
		}
	}
	set(1000000)
	f.want(f.pay, "1000.00", 1)
	f.create(f.tx("expense", "1", "THB", f.pay, nil))
	f.want(f.pay, "999.00", 2)

	set(1000005)
	f.want(f.pay, "1000.005", 2)
	e := f.tx("expense", "1", "THB", f.pay, nil)
	var ve *validate.ValidationError
	if err := f.st.Create(ctx, f.userUID, &e); !errors.As(err, &ve) || ve.Fields["balance_uid"] == "" {
		t.Errorf("mixing scales: %v, want a validation error on balance_uid", err)
	}
	f.want(f.pay, "1000.005", 2)
	// Setting the amount again brings it to the current scale.
	if _, err := f.edit(f.pay, WriteOptions{}, func(in *balance.Input) { in.Balance = dec("990") }); err != nil {
		t.Fatal(err)
	}
	if got := f.adjustments(); len(got) != 1 || got[0].Amount != "10.00" {
		t.Errorf("adjustments = %+v, want one of 10.00", got)
	}
	f.create(e)
	f.want(f.pay, "989.00", 4)
}

// An amount that cannot be converted is never written at the new scale by an
// edit that leaves it alone.
func TestUnconvertibleAmountsNotRewritten(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	e := f.tx("expense", "100", "THB", f.pay, nil)
	fMinor, fAmount, fCur := int64(1000), "10.00", "USD"
	e.ForeignAmountMinor, e.ForeignAmount, e.ForeignCurrency = &fMinor, &fAmount, &fCur
	e = f.create(e)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.st.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	note := func(field string) {
		t.Helper()
		_, err := f.st.UpdateWith(ctx, f.userUID, e.ID, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
			cur.Note = "edited"
			return cur, nil
		})
		var ve *validate.ValidationError
		if !errors.As(err, &ve) || ve.Fields[field] == "" {
			t.Errorf("note edit: %v, want a validation error on %s", err, field)
		}
	}
	exec(`UPDATE transactions SET foreign_amount_scale = 3, foreign_amount_minor = 10005 WHERE id = $1`, e.ID)
	note("foreign_amount")
	if got, err := f.st.Get(ctx, f.userUID, e.ID); err != nil || *got.ForeignAmount != "10.005" || got.Note != "" {
		t.Errorf("after the refused edit: %+v, %v", got, err)
	}
	exec(`UPDATE transactions SET foreign_amount_scale = 2, foreign_amount_minor = 1000, amount_scale = 3, amount_minor = 100005 WHERE id = $1`, e.ID)
	note("amount")

	exec(`UPDATE balances SET amount_scale = 3, balance_minor = 900005 WHERE id = $1`, f.pay.ID)
	exec(`UPDATE balances SET amount_scale = 3, debt_minor = 100000, limit_minor = 1000005 WHERE id = $1`, f.card.ID)
	for field, b := range map[string]balance.Balance{"balance": f.pay, "debt": f.card} {
		_, err := f.st.UpdateBalance(ctx, f.userUID, b.ID, func(cur balance.Balance) (balance.Balance, error) {
			cur.Name = "renamed"
			return cur, nil
		})
		var ve *validate.ValidationError
		if !errors.As(err, &ve) || ve.Fields[field] == "" {
			t.Errorf("rename %s: %v, want a validation error on %s", b.Name, err, field)
		}
	}
	f.want(f.pay, "900.005", 2)
}

// The amounts of a row are converted all together or not at all.
func TestCurrentScaleAllOrNothing(t *testing.T) {
	a, b := int64(1000), int64(1005)
	if got := currentScale("THB", 3, &a, nil, &b); got != 3 || a != 1000 || b != 1005 {
		t.Errorf("partial fit: scale %d, %d, %d; want 3, 1000, 1005", got, a, b)
	}
	b = 1010
	if got := currentScale("THB", 3, &a, nil, &b); got != 2 || a != 100 || b != 101 {
		t.Errorf("full fit: scale %d, %d, %d; want 2, 100, 101", got, a, b)
	}
	if got := currentScale("XXX", 3, &a); got != 3 || a != 100 {
		t.Errorf("unknown currency: scale %d, %d; want 3, 100", got, a)
	}
}
