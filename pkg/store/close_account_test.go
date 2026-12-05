package store

import (
	"context"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// withClose sets close_account on e.
func withClose(e transaction.Transaction) transaction.Transaction {
	e.CloseAccount = true
	return e
}

// TestRepayDebtCloseAccountHidesBalance: a repay_debt with close_account
// hides the repaid card, on create and on an edit that sets the flag;
// deleting it does not show the card again. Bulk create hides it too.
func TestRepayDebtCloseAccountHidesBalance(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	hidden := func() bool {
		t.Helper()
		b, err := f.st.GetBalanceByUID(ctx, f.userUID, f.card.UID)
		if err != nil {
			t.Fatal(err)
		}
		return b.Hidden
	}

	e := f.create(f.tx("repay_debt", "60", "THB", f.pay, &f.card))
	if hidden() {
		t.Fatal("a repayment without close_account hid the card")
	}
	got, err := f.st.UpdateWith(ctx, f.userUID, e.ID, WriteOptions{}, func(transaction.Transaction) (transaction.Transaction, error) {
		return withClose(f.tx("repay_debt", "100", "THB", f.pay, &f.card)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.CloseAccount || !hidden() {
		t.Fatalf("close_account = %v, hidden = %v; want both true", got.CloseAccount, hidden())
	}
	f.want(f.card, "0.00", 4) // two moves + hide
	stored, err := f.st.GetByUID(ctx, f.userUID, e.UID)
	if err != nil || !stored.CloseAccount {
		t.Fatalf("stored close_account = %v (%v)", stored.CloseAccount, err)
	}

	if err := f.st.DeleteWith(ctx, f.userUID, e.ID, WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if !hidden() {
		t.Error("delete showed the card again")
	}
	f.want(f.card, "100.00", 5)

	// Bulk create goes through the same path.
	if _, err := f.st.SetBalanceHidden(ctx, f.userUID, f.card.ID, WriteOptions{}, false); err != nil {
		t.Fatal(err)
	}
	res, err := f.st.CreateBulk(ctx, f.userUID, []BulkItem{{Tx: withClose(f.tx("repay_debt", "100", "THB", f.pay, &f.card))}}, BulkOptions{})
	if err != nil || res.Results[0].Status != BulkCreated {
		t.Fatalf("bulk = %+v, %v", res.Results, err)
	}
	if !hidden() {
		t.Error("bulk close_account did not hide the card")
	}
	// The payment account is never hidden.
	if b, err := f.st.GetBalanceByUID(ctx, f.userUID, f.pay.UID); err != nil || b.Hidden {
		t.Errorf("payment account hidden = %v (%v)", b.Hidden, err)
	}
}

// TestCloseAccountInvariants: the store refuses close_account on any type
// but repay_debt.
func TestCloseAccountInvariants(t *testing.T) {
	f := newFixture(t)
	for name, e := range map[string]transaction.Transaction{
		"on a transfer":    withClose(f.tx("transfer", "10", "THB", f.pay, &f.card)),
		"on an expense":    withClose(f.tx("expense", "10", "THB", f.pay, nil)),
		"on an asset sale": withClose(f.tx("asset_sale", "10", "THB", f.pay, &f.gold)),
	} {
		if err := f.st.Create(context.Background(), f.userUID, &e); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	f.want(f.pay, "1000.00", 1)
}

// TestMigrateV12ToV13: a v12 database gains close_account (false on existing
// rows, allowed only on a repay_debt) and ends up with the same schema as a
// fresh one.
func TestMigrateV12ToV13(t *testing.T) {
	url := testURL(t)
	buildV1(t, url)
	db := rawDB(t, url)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[1:12] {
		if err := m(ctx, tx); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations (version) VALUES (2), (3), (4), (5), (6), (7), (8), (9), (10), (11), (12)`); err != nil {
		t.Fatal(err)
	}
	const owner = "00000000-0000-4000-8000-000000000001"
	if _, err := db.Exec(`INSERT INTO users (uid, display_name, created_at) VALUES ($1, 'Owner', now())`, owner); err != nil {
		t.Fatal(err)
	}
	insert := func(typ, extraCols, extraVals string) error {
		_, err := db.Exec(`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, account, spent_at, spent_at_utc, created_at`+extraCols+`)
			VALUES (gen_random_uuid(), $1, $2, 100, 2, 'THB', '00000000-0000-4000-8000-0000000000b1', 'Cash', '2026-10-08T12:00:00+08:00', now(), now()`+extraVals+`)`, owner, typ)
		return err
	}
	if err := insert("repay_debt", "", ""); err != nil {
		t.Fatal(err)
	}

	st, err := Open(url)
	if err != nil {
		t.Fatalf("open v12: %v", err)
	}
	defer st.Close()
	if v := schemaVersion(t, url); v != SchemaVersion {
		t.Errorf("schema version after upgrade = %d, want %d", v, SchemaVersion)
	}
	var closed bool
	if err := db.QueryRow(`SELECT close_account FROM transactions`).Scan(&closed); err != nil || closed {
		t.Errorf("existing row close_account = %v (%v), want false", closed, err)
	}
	if err := insert("repay_debt", ", close_account", ", true"); err != nil {
		t.Errorf("repay_debt with close_account after upgrade: %v", err)
	}
	if err := insert("transfer", ", close_account", ", true"); err == nil {
		t.Error("transfer with close_account accepted")
	}

	fresh := testURL(t)
	fst, err := Open(fresh)
	if err != nil {
		t.Fatal(err)
	}
	fst.Close()
	if got, want := portableSchema(t, url), portableSchema(t, fresh); got != want {
		t.Errorf("upgraded schema differs from a fresh one:\n got %v\nwant %v", got, want)
	}
}
