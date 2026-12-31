package store

import (
	"context"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// TestMigrateV15ToV16: a v15 database gains status and auto_post. Every
// existing row is posted, also one dated in the future, and no balance
// moves. The checks refuse impossible rows, and the schema ends up like a
// fresh one.
func TestMigrateV15ToV16(t *testing.T) {
	url := testURL(t)
	buildV1(t, url)
	db := rawDB(t, url)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[1:15] {
		if err := m(ctx, tx); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations (version) SELECT generate_series(2, 15)`); err != nil {
		t.Fatal(err)
	}
	const (
		owner = "00000000-0000-4000-8000-000000000001"
		cash  = "00000000-0000-4000-8000-0000000000b1"
	)
	if _, err := db.Exec(`INSERT INTO users (uid, display_name, created_at) VALUES ($1, 'Owner', now())`, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO balances (uid, user_uid, name, type, currency, amount_scale, balance_minor, created_at, version)
		VALUES ($1, $2, 'Cash', 'payment_account', 'THB', 2, 7000, now(), 3)`, cash, owner); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct{ typ, at, dir string }{
		{"beginning_balance", "2026-01-01T00:00:00Z", "increase"},
		{"expense", "2026-02-01T00:00:00Z", ""},
		{"expense", "2999-01-01T00:00:00Z", ""},
	} {
		if _, err := db.Exec(`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, account, spent_at, spent_at_utc, created_at, balance_applied, adjustment_direction)
			VALUES (gen_random_uuid(), $1, $2, 1000, 2, 'THB', $3, 'Cash', $4, $4::text::timestamptz, now(), true, nullif($5, ''))`,
			owner, r.typ, cash, r.at, r.dir); err != nil {
			t.Fatalf("%s at %s: %v", r.typ, r.at, err)
		}
	}

	st, err := Open(url)
	if err != nil {
		t.Fatalf("open v15: %v", err)
	}
	defer st.Close()
	if v := schemaVersion(t, url); v != SchemaVersion {
		t.Errorf("schema version after upgrade = %d, want %d", v, SchemaVersion)
	}
	items, err := st.List(ctx, owner, ListFilter{})
	if err != nil || len(items) != 3 {
		t.Fatalf("list = %d rows, %v; want 3", len(items), err)
	}
	for _, e := range items {
		if e.Status != transaction.Posted || e.AutoPost || !e.AdjustsBalances {
			t.Errorf("%s at %s: status %q, auto_post %v, adjusts_balances %v; want posted, false, true", e.Type, e.SpentAt, e.Status, e.AutoPost, e.AdjustsBalances)
		}
	}
	if b, err := st.GetBalanceByUID(ctx, owner, cash); err != nil || *b.Balance != "70.00" || b.Version != 3 {
		t.Errorf("balance after upgrade = %+v, %v; want 70.00 at version 3", b, err)
	}

	insert := func(typ, status string, auto, applied bool) error {
		dir := ""
		if !transaction.Type(typ).CanBePlanned() {
			dir = "increase"
		}
		// Another balance than cash: it may have a beginning balance.
		_, err := db.Exec(`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, account, spent_at, spent_at_utc, created_at, status, auto_post, balance_applied, adjustment_direction)
			VALUES (gen_random_uuid(), $1, $2, 1000, 2, 'THB', gen_random_uuid(), 'Other', '2026-03-01T00:00:00Z', now(), now(), $3, $4, $5, nullif($6, ''))`,
			owner, typ, status, auto, applied, dir)
		return err
	}
	for _, c := range []struct {
		name          string
		typ, status   string
		auto, applied bool
		constraint    string // "" = accepted
	}{
		{"posted expense", "expense", "posted", false, true, ""},
		{"posted beginning balance", "beginning_balance", "posted", false, true, ""},
		{"planned, confirmed by hand", "expense", "planned", false, false, ""},
		{"planned, posted automatically", "expense", "planned", true, false, ""},
		{"planned but applied", "expense", "planned", false, true, "transactions_planned_check"},
		{"planned balance adjustment", "balance_adjustment", "planned", false, false, "transactions_planned_check"},
		{"planned beginning balance", "beginning_balance", "planned", false, false, "transactions_planned_check"},
		{"posted with auto_post", "expense", "posted", true, true, "transactions_auto_post_check"},
		{"unknown status", "expense", "done", false, false, "transactions_status_check"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := insert(c.typ, c.status, c.auto, c.applied)
			if c.constraint == "" && err != nil {
				t.Errorf("refused: %v", err)
			} else if pe, ok := pgError(err); c.constraint != "" && (!ok || pe.ConstraintName != c.constraint) {
				t.Errorf("got %v, want a violation of %s", err, c.constraint)
			}
		})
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
