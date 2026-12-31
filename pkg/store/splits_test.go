package store

import (
	"context"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/transaction"
)

const testCategory2UID = "cccccccc-0000-4000-8000-000000000002"

// splitTx is an expense of f.pay split into the given THB amounts, all but
// the last under testCategoryUID and the last under testCategory2UID.
func (f *fixture) splitTx(amounts ...string) transaction.Transaction {
	f.t.Helper()
	in := transaction.CreateInput{Type: "expense", Currency: "THB", BalanceUID: string(f.pay.UID), SpentAt: "2026-10-08T12:00:00+08:00"}
	for i, a := range amounts {
		cat := testCategoryUID
		if i == len(amounts)-1 {
			cat = testCategory2UID
		}
		in.Splits = append(in.Splits, transaction.SplitInput{Amount: transaction.DecimalInput(a), CategoryUID: cat, Note: "n" + a})
	}
	e, err := in.Validate()
	if err != nil {
		f.t.Fatal(err)
	}
	e.Account = f.pay.Name
	return e
}

// TestSplitTransactions: splits round-trip, the balance moves by their sum,
// the category filter and SumFlows see each split, and the store refuses
// splits that break the invariants.
func TestSplitTransactions(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	e := f.create(f.splitTx("12.50", "7.50"))
	f.want(f.pay, "980.00", 2)

	got, err := f.st.GetByUID(ctx, f.userUID, e.UID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Amount != "20.00" || got.CategoryUID != nil || len(got.Splits) != 2 ||
		got.Splits[0] != (transaction.Split{Amount: "12.50", AmountMinor: 1250, CategoryUID: testCategoryUID, Note: "n12.50"}) ||
		got.Splits[1] != (transaction.Split{Amount: "7.50", AmountMinor: 750, CategoryUID: testCategory2UID, Note: "n7.50"}) {
		t.Fatalf("stored = %+v", got)
	}

	for _, c := range []string{testCategoryUID, testCategory2UID} {
		list, err := f.st.List(ctx, f.userUID, ListFilter{CategoryUID: transaction.UID(c)})
		if err != nil || len(list) != 1 {
			t.Errorf("filter %s: %d rows, %v", c, len(list), err)
		}
	}

	rows, err := f.st.SumFlows(ctx, f.userUID, PostedOnly, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sums := map[string]string{}
	var txCount int64
	for _, r := range rows {
		sums[string(*r.CategoryUID)] = r.SumMinor.String()
		txCount += r.TxCount
		if r.Count != 1 {
			t.Errorf("row %+v: count %d, want 1", r, r.Count)
		}
	}
	if sums[testCategoryUID] != "1250" || sums[testCategory2UID] != "750" || txCount != 1 {
		t.Errorf("SumFlows = %v (transactions %d)", sums, txCount)
	}

	// Replace with a plain transaction: the splits go, the balance follows.
	if _, err := f.st.UpdateWith(ctx, f.userUID, e.ID, WriteOptions{}, func(transaction.Transaction) (transaction.Transaction, error) {
		return f.tx("expense", "5", "THB", f.pay, nil), nil
	}); err != nil {
		t.Fatal(err)
	}
	f.want(f.pay, "995.00", 3)
	if got, _ := f.st.GetByUID(ctx, f.userUID, e.UID); got.Splits != nil {
		t.Errorf("splits after plain update = %+v", got.Splits)
	}

	// Invariants the API never breaks are still checked.
	bad := []func(transaction.Transaction) transaction.Transaction{
		func(e transaction.Transaction) transaction.Transaction { e.AmountMinor++; return e },
		func(e transaction.Transaction) transaction.Transaction {
			c := transaction.UID(testCategoryUID)
			e.CategoryUID = &c
			return e
		},
		func(e transaction.Transaction) transaction.Transaction {
			e.Splits = e.Splits[:1]
			e.AmountMinor = 1250
			return e
		},
		func(e transaction.Transaction) transaction.Transaction { e.Type = transaction.Transfer; return e },
	}
	for i, mod := range bad {
		e := mod(f.splitTx("12.50", "7.50"))
		if err := f.st.Create(ctx, f.userUID, &e); err == nil {
			t.Errorf("bad split %d was stored", i)
		}
	}
}

// TestMigrateV10ToV11: existing transactions are not split after the
// upgrade and the schema matches a fresh one.
func TestMigrateV10ToV11(t *testing.T) {
	ctx := context.Background()
	url := testURL(t)
	buildV1(t, url)
	db := rawDB(t, url)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[1:10] {
		if err := m(ctx, tx); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations (version) VALUES (2), (3), (4), (5), (6), (7), (8), (9), (10)`); err != nil {
		t.Fatal(err)
	}
	const owner = "00000000-0000-4000-8000-000000000001"
	if _, err := db.Exec(`INSERT INTO users (uid, display_name, created_at) VALUES ($1, 'Owner', now())`, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, account, category_uid, spent_at, spent_at_utc, created_at, balance_applied)
		VALUES ('00000000-0000-4000-8000-0000000000e1', $1, 'expense', 500, 2, 'THB', '00000000-0000-4000-8000-0000000000b1', 'Cash', $2, '2026-10-08T12:00:00+08:00', '2026-10-08T04:00:00Z', now(), true)`,
		owner, testCategoryUID); err != nil {
		t.Fatal(err)
	}

	st, err := Open(url)
	if err != nil {
		t.Fatalf("open v10: %v", err)
	}
	defer st.Close()
	got, err := st.GetByUID(ctx, owner, "00000000-0000-4000-8000-0000000000e1")
	if err != nil || got.Splits != nil || got.Amount != "5.00" {
		t.Errorf("after upgrade: %+v %v", got, err)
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
