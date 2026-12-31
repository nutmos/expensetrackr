package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// planned returns e as a planned transaction, posted by hand.
func planned(e transaction.Transaction) transaction.Transaction {
	e.Status, e.AutoPost = transaction.Planned, false
	return e
}

func posted(e transaction.Transaction) transaction.Transaction {
	e.Status = transaction.Posted
	return e
}

// at returns e dated s (RFC 3339).
func at(t *testing.T, e transaction.Transaction, s string) transaction.Transaction {
	t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	e.SpentAt, e.SpentTime = s, tm
	return e
}

// update replaces transaction id with what fn makes of the stored one.
func (f *fixture) update(id int64, fn func(transaction.Transaction) transaction.Transaction) transaction.Transaction {
	f.t.Helper()
	got, err := f.st.UpdateWith(context.Background(), f.userUID, id, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
		return fn(cur), nil
	})
	if err != nil {
		f.t.Fatalf("update: %v", err)
	}
	return got
}

// wantStatus checks the status fields of e and that they are stored.
func (f *fixture) wantStatus(e transaction.Transaction, status transaction.Status, autoPost bool) {
	f.t.Helper()
	stored, err := f.st.GetByUID(context.Background(), f.userUID, e.UID)
	if err != nil {
		f.t.Fatal(err)
	}
	for what, got := range map[string]transaction.Transaction{"returned": e, "stored": stored} {
		if got.Status != status || got.AutoPost != autoPost || got.AdjustsBalances != (status == transaction.Posted) {
			f.t.Errorf("%s: status %q, auto_post %v, adjusts_balances %v; want %q, %v", what, got.Status, got.AutoPost, got.AdjustsBalances, status, autoPost)
		}
	}
}

// TestPlannedMovesNoBalance: for every type that can be planned, creating,
// editing and deleting it while planned changes no balance or version;
// posting applies the same effect as creating it posted, and planning it
// again takes exactly that back. Fixture amounts: pay 1000.00, card debt
// 100.00, gold 500.00, loan debt 5000.00.
func TestPlannedMovesNoBalance(t *testing.T) {
	ctx := context.Background()
	start := map[string]string{"pay": "1000.00", "card": "100.00", "gold": "500.00", "loan": "5000.00"}
	for _, c := range []struct {
		name  string
		make  func(f *fixture, amount string) transaction.Transaction
		moved map[string]string // amounts once 20.00 is posted
	}{
		{"expense", func(f *fixture, a string) transaction.Transaction { return f.tx("expense", a, "THB", f.card, nil) },
			map[string]string{"card": "120.00"}},
		{"income", func(f *fixture, a string) transaction.Transaction { return f.tx("income", a, "THB", f.pay, nil) },
			map[string]string{"pay": "1020.00"}},
		{"transfer", func(f *fixture, a string) transaction.Transaction { return f.tx("transfer", a, "THB", f.pay, &f.loan) },
			map[string]string{"pay": "980.00", "loan": "4980.00"}},
		{"asset_purchase", func(f *fixture, a string) transaction.Transaction {
			return f.tx("asset_purchase", a, "THB", f.pay, &f.gold)
		}, map[string]string{"pay": "980.00", "gold": "520.00"}},
		{"return_on_investment", func(f *fixture, a string) transaction.Transaction {
			return f.tx("return_on_investment", a, "THB", f.pay, &f.gold)
		}, map[string]string{"pay": "1020.00"}},
		{"asset_sale", func(f *fixture, a string) transaction.Transaction {
			return withSale(f.tx("asset_sale", a, "THB", f.pay, &f.gold), 500, false, true)
		}, map[string]string{"pay": "1025.00", "gold": "480.00"}},
		{"repay_debt", func(f *fixture, a string) transaction.Transaction {
			return f.tx("repay_debt", a, "THB", f.pay, &f.card)
		}, map[string]string{"pay": "980.00", "card": "80.00"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			// want checks all balances: those in moved have changed, and every
			// balance that ever moves has had n moves.
			want := func(step string, moved map[string]string, n int64) {
				t.Helper()
				for _, b := range []balance.Balance{f.pay, f.card, f.gold, f.loan} {
					amount, version := start[b.Name], int64(1)
					if _, ok := c.moved[b.Name]; ok {
						version += n
					}
					if a, ok := moved[b.Name]; ok {
						amount = a
					}
					if got, v := f.amount(b); got != amount || v != version {
						t.Errorf("%s: %s = %s (v%d), want %s (v%d)", step, b.Name, got, v, amount, version)
					}
				}
			}

			e := f.create(planned(c.make(f, "30")))
			f.wantStatus(e, transaction.Planned, false)
			want("create", nil, 0)
			e = f.update(e.ID, func(transaction.Transaction) transaction.Transaction { return planned(c.make(f, "20")) })
			f.wantStatus(e, transaction.Planned, false)
			want("edit", nil, 0)
			e = f.update(e.ID, posted)
			f.wantStatus(e, transaction.Posted, false)
			want("post", c.moved, 1)
			e = f.update(e.ID, planned)
			f.wantStatus(e, transaction.Planned, false)
			want("plan again", nil, 2)
			if err := f.st.DeleteWith(ctx, f.userUID, e.ID, WriteOptions{}); err != nil {
				t.Fatal(err)
			}
			want("delete", nil, 2)
		})
	}
}

// TestPlannedEditWhilePosting: posting with other values applies only the new
// ones, and planning with other values reverses only the old ones.
func TestPlannedEditWhilePosting(t *testing.T) {
	f := newFixture(t)
	e := f.create(planned(f.tx("expense", "30", "THB", f.pay, nil)))
	f.update(e.ID, func(transaction.Transaction) transaction.Transaction {
		return posted(f.tx("expense", "45", "THB", f.card, nil))
	})
	f.want(f.pay, "1000.00", 1)
	f.want(f.card, "145.00", 2)
	f.update(e.ID, func(transaction.Transaction) transaction.Transaction {
		return planned(f.tx("expense", "70", "THB", f.pay, nil))
	})
	f.want(f.pay, "1000.00", 1)
	f.want(f.card, "100.00", 3)
}

// TestPlannedTransferToAnotherBalance: moving a planned transfer to another
// destination touches neither destination; posting moves only the last one.
func TestPlannedTransferToAnotherBalance(t *testing.T) {
	f := newFixture(t)
	e := f.create(planned(f.tx("transfer", "30", "THB", f.pay, &f.card)))
	f.update(e.ID, func(transaction.Transaction) transaction.Transaction {
		return planned(f.tx("transfer", "30", "THB", f.pay, &f.gold))
	})
	f.want(f.pay, "1000.00", 1)
	f.want(f.card, "100.00", 1)
	f.want(f.gold, "500.00", 1)
	f.update(e.ID, posted)
	f.want(f.pay, "970.00", 2)
	f.want(f.card, "100.00", 1)
	f.want(f.gold, "530.00", 2)
}

// TestPlannedCrossCurrencyTransfer: the destination moves by to_amount, and
// only while posted.
func TestPlannedCrossCurrencyTransfer(t *testing.T) {
	f := newFixture(t)
	usd := mustBalance(t, balance.Input{Name: "usd", Type: "payment_account", Currency: "USD", Balance: dec("10")})
	if err := f.st.CreateBalance(context.Background(), f.userUID, &usd); err != nil {
		t.Fatal(err)
	}
	e := f.tx("transfer", "350", "THB", f.pay, &usd)
	toMinor, cur, rate, src := int64(1000), "USD", "0.028571", "manual"
	toAmount := "10.00"
	e.ToAmount, e.ToAmountMinor, e.ToCurrency, e.ExchangeRate, e.RateSource = &toAmount, &toMinor, &cur, &rate, &src
	e = f.create(planned(e))
	f.want(f.pay, "1000.00", 1)
	f.want(usd, "10.00", 1)
	f.update(e.ID, posted)
	f.want(f.pay, "650.00", 2)
	f.want(usd, "20.00", 2)
	f.update(e.ID, planned)
	f.want(f.pay, "1000.00", 3)
	f.want(usd, "10.00", 3)
}

// TestPlannedStatusFields: an empty status is posted on create and keeps the
// stored fields on update; auto_post is kept only while planned.
func TestPlannedStatusFields(t *testing.T) {
	f := newFixture(t)
	auto := func(e transaction.Transaction) transaction.Transaction {
		e = planned(e)
		e.AutoPost = true
		return e
	}
	// As the API makes it from a body without status.
	bare := func(transaction.Transaction) transaction.Transaction { return f.tx("expense", "5", "THB", f.pay, nil) }

	e := bare(transaction.Transaction{})
	e.AutoPost = true
	f.wantStatus(f.create(e), transaction.Posted, false)

	e = f.create(auto(bare(e)))
	f.wantStatus(e, transaction.Planned, true)
	f.wantStatus(f.update(e.ID, bare), transaction.Planned, true)
	f.wantStatus(f.update(e.ID, planned), transaction.Planned, false)
	f.wantStatus(f.update(e.ID, auto), transaction.Planned, true)
	f.wantStatus(f.update(e.ID, posted), transaction.Posted, false)
	f.wantStatus(f.update(e.ID, bare), transaction.Posted, false)
}

// TestPlannedIsValidated: mistakes are reported when the transaction is
// planned, not when it is posted, and nothing is written.
func TestPlannedIsValidated(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	missing := f.pay
	missing.UID = "00000000-0000-4000-8000-0000000000ff"
	unknown := f.tx("expense", "5", "THB", f.pay, nil)
	unknown.Status = "done"
	ok := f.create(planned(f.tx("expense", "5", "THB", f.pay, nil)))

	for _, c := range []struct {
		name, field string
		e           transaction.Transaction
	}{
		{"wrong currency", "balance_uid", planned(f.tx("expense", "5", "USD", f.pay, nil))},
		{"missing balance", "balance_uid", planned(f.tx("expense", "5", "THB", missing, nil))},
		{"missing destination", "to_balance_uid", planned(f.tx("transfer", "5", "THB", f.pay, &missing))},
		{"unknown status", "status", unknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			check := func(what string, err error) {
				t.Helper()
				var ve *validate.ValidationError
				if !errors.As(err, &ve) || ve.Fields[c.field] == "" {
					t.Errorf("%s: %v, want an error on %s", what, err, c.field)
				}
			}
			e := c.e
			check("create", f.st.Create(ctx, f.userUID, &e))
			_, err := f.st.UpdateWith(ctx, f.userUID, ok.ID, WriteOptions{}, func(transaction.Transaction) (transaction.Transaction, error) { return c.e, nil })
			check("update", err)
			res, err := f.st.CreateBulk(ctx, f.userUID, []BulkItem{{Tx: c.e}}, BulkOptions{})
			if err != nil {
				t.Fatal(err)
			}
			check("bulk", res.Results[0].Err)
		})
	}

	// A transaction only the server records cannot become planned.
	bb := f.beginningOf(f.pay)
	_, err := f.st.UpdateWith(ctx, f.userUID, bb.ID, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) { return planned(cur), nil })
	var ve *validate.ValidationError
	if !errors.As(err, &ve) || ve.Fields["status"] == "" {
		t.Errorf("planned beginning balance: %v, want an error on status", err)
	}
	f.want(f.pay, "1000.00", 1)
	if n := len(f.list()); n != 5 { // four beginning balances and ok
		t.Errorf("%d transactions, want 5", n)
	}
}

// list returns every transaction, planned ones included.
func (f *fixture) list() []transaction.Transaction {
	f.t.Helper()
	items, err := f.st.List(context.Background(), f.userUID, ListFilter{Status: AnyStatus})
	if err != nil {
		f.t.Fatal(err)
	}
	return items
}

// TestPlannedClosesBalanceWhenPosted: close_account and entire_asset_sale hide
// their balance only when the transaction is posted.
func TestPlannedClosesBalanceWhenPosted(t *testing.T) {
	for _, c := range []struct {
		name  string
		make  func(f *fixture) transaction.Transaction
		close func(f *fixture) balance.Balance
	}{
		{"close_account", func(f *fixture) transaction.Transaction {
			return withClose(f.tx("repay_debt", "100", "THB", f.pay, &f.card))
		}, func(f *fixture) balance.Balance { return f.card }},
		{"entire_asset_sale", func(f *fixture) transaction.Transaction {
			return withSale(f.tx("asset_sale", "500", "THB", f.pay, &f.gold), 0, true, false)
		}, func(f *fixture) balance.Balance { return f.gold }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			wantHidden := func(step string, want bool) {
				t.Helper()
				b, err := f.st.GetBalanceByUID(context.Background(), f.userUID, c.close(f).UID)
				if err != nil || b.Hidden != want {
					t.Errorf("%s: hidden = %v (%v), want %v", step, b.Hidden, err, want)
				}
			}
			e := f.create(planned(c.make(f)))
			wantHidden("create", false)
			f.update(e.ID, func(cur transaction.Transaction) transaction.Transaction {
				cur.Note = "edited"
				return cur
			})
			wantHidden("edit", false)
			f.update(e.ID, posted)
			wantHidden("post", true)
			f.update(e.ID, planned)
			wantHidden("plan again", true) // never shown again by itself
		})
	}
}

// TestPlannedBeginningBalance: a planned transaction dated before the
// beginning balance moves it only when posted, and does not limit how late
// the beginning balance can be.
func TestPlannedBeginningBalance(t *testing.T) {
	const early, late = "2020-01-01T00:00:00Z", "2020-06-01T00:00:00Z"
	f := newFixture(t)
	before := f.beginningOf(f.pay)
	e := f.create(planned(at(t, f.tx("expense", "5", "THB", f.pay, nil), early)))
	if bb := f.beginningOf(f.pay); bb.SpentAt != before.SpentAt || bb.Version != 1 {
		t.Errorf("planned: beginning balance at %s (v%d), want %s (v1)", bb.SpentAt, bb.Version, before.SpentAt)
	}

	// Later than the planned transaction: fine.
	setDate := func(s string) error {
		_, err := f.st.UpdateWith(context.Background(), f.userUID, before.ID, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
			return at(t, cur, s), nil
		})
		return err
	}
	if err := setDate(late); err != nil {
		t.Errorf("beginning balance after a planned transaction: %v", err)
	}
	f.update(e.ID, posted)
	if bb := f.beginningOf(f.pay); bb.SpentAt != early {
		t.Errorf("posted: beginning balance at %s, want %s", bb.SpentAt, early)
	}
	var ve *validate.ValidationError
	if err := setDate(late); !errors.As(err, &ve) || ve.Fields["spent_at"] == "" {
		t.Errorf("beginning balance after a posted transaction: %v", err)
	}
}

// TestPlannedBulk: planned items are created without moving a balance, and
// only balances that moved are returned.
func TestPlannedBulk(t *testing.T) {
	f := newFixture(t)
	items := []BulkItem{
		{Tx: planned(f.tx("expense", "10", "THB", f.card, nil))},
		{Tx: f.tx("expense", "20", "THB", f.pay, nil)},
	}
	for _, dry := range []bool{true, false} {
		out, err := f.st.CreateBulk(context.Background(), f.userUID, items, BulkOptions{Atomic: true, DryRun: dry})
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range []transaction.Status{transaction.Planned, transaction.Posted} {
			if r := out.Results[i]; r.Err != nil || r.Tx.Status != want {
				t.Errorf("dry run %v, item %d: status %q (%v), want %q", dry, i, r.Tx.Status, r.Err, want)
			}
		}
		if len(out.Balances) != 1 || out.Balances[0].UID != f.pay.UID || *out.Balances[0].Balance != "980.00" {
			t.Errorf("dry run %v: balances = %+v, want only pay at 980.00", dry, out.Balances)
		}
	}
	f.want(f.card, "100.00", 1)
	f.want(f.pay, "980.00", 2)
}

// TestPlannedKeepsReferences: a planned transaction keeps its balance's
// currency and its category from changing. Deleting the balance deletes it
// without reversing an effect it never had.
func TestPlannedKeepsReferences(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	food := category.Category{Name: "Planned food", Type: category.TypeExpense}
	if err := f.st.CreateCategory(ctx, f.userUID, &food); err != nil {
		t.Fatal(err)
	}
	e := f.tx("expense", "5", "THB", f.pay, nil)
	e.CategoryUID = &food.UID
	f.create(planned(e))
	f.create(planned(f.tx("transfer", "50", "THB", f.gold, &f.pay)))

	if err := f.st.DeleteCategory(ctx, f.userUID, food.UID); !errors.Is(err, ErrCategoryInUse) {
		t.Errorf("delete category: %v, want ErrCategoryInUse", err)
	}
	_, err := f.st.UpdateBalanceWith(ctx, f.userUID, f.pay.ID, WriteOptions{}, func(cur balance.Balance) (balance.Balance, error) {
		next := mustBalance(t, balance.Input{Name: cur.Name, Type: "payment_account", Currency: "USD", Balance: dec("1000")})
		return next, nil
	})
	if !errors.Is(err, ErrBalanceInUse) {
		t.Errorf("change currency: %v, want ErrBalanceInUse", err)
	}

	n, err := f.st.DeleteBalance(ctx, f.userUID, f.pay.ID)
	if err != nil || n != 3 { // both planned ones and the beginning balance
		t.Errorf("delete balance: %d transactions, %v; want 3", n, err)
	}
	f.want(f.gold, "500.00", 1)
	if n := len(f.list()); n != 3 {
		t.Errorf("%d transactions left, want the 3 other beginning balances", n)
	}
}
