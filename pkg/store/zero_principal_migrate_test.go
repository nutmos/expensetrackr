package store

import (
	"context"
	"testing"
)

// TestMigrateV11ToV12: a v11 database keeps its rows, accepts an asset sale
// with a principal of 0 and a gain (but still no other 0 amount), and ends up
// with the same schema as a fresh one.
func TestMigrateV11ToV12(t *testing.T) {
	url := testURL(t)
	buildV1(t, url)
	db := rawDB(t, url)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[1:11] {
		if err := m(ctx, tx); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations (version) VALUES (2), (3), (4), (5), (6), (7), (8), (9), (10), (11)`); err != nil {
		t.Fatal(err)
	}
	const owner = "00000000-0000-4000-8000-000000000001"
	if _, err := db.Exec(`INSERT INTO users (uid, display_name, created_at) VALUES ($1, 'Owner', now())`, owner); err != nil {
		t.Fatal(err)
	}
	insert := func(amount, gainLoss any) error {
		_, err := db.Exec(`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, account, to_balance_uid, to_account,
				spent_at, spent_at_utc, note, created_at, version, balance_applied, gain_loss_minor)
			VALUES (gen_random_uuid(), $1, 'asset_sale', $2, 2, 'THB', '00000000-0000-4000-8000-0000000000b1', 'Cash', '00000000-0000-4000-8000-0000000000b2', 'Gold',
				'2026-10-08T12:00:00+08:00', '2026-10-08T04:00:00Z', '', now(), 1, true, $3)`, owner, amount, gainLoss)
		return err
	}
	if err := insert(0, 100); err == nil {
		t.Fatal("v11 accepted a zero-principal sale")
	}
	if err := insert(500, 100); err != nil {
		t.Fatal(err)
	}

	st, err := Open(url)
	if err != nil {
		t.Fatalf("open v11: %v", err)
	}
	defer st.Close()
	if v := schemaVersion(t, url); v != SchemaVersion {
		t.Errorf("schema version after upgrade = %d, want %d", v, SchemaVersion)
	}
	if err := insert(0, 100); err != nil {
		t.Errorf("zero principal with a gain after upgrade: %v", err)
	}
	for _, gl := range []any{nil, -100} {
		if err := insert(0, gl); err == nil {
			t.Errorf("zero principal with gain_loss %v accepted", gl)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM transactions`).Scan(&n); err != nil || n != 2 {
		t.Errorf("rows after upgrade = %d, %v; want 2", n, err)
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
