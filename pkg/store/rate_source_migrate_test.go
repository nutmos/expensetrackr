package store

import (
	"context"
	"testing"
	"time"
)

// TestMigrateV13ToV14: a v13 database keeps its cached rates (as Frankfurter
// ones), accepts rate_source 'currency_api' and ends up with the same schema
// as a fresh one.
func TestMigrateV13ToV14(t *testing.T) {
	url := testURL(t)
	buildV1(t, url)
	db := rawDB(t, url)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[1:13] {
		if err := m(ctx, tx); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations (version) VALUES (2), (3), (4), (5), (6), (7), (8), (9), (10), (11), (12), (13)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO fx_rates (base, quote, rate_date, rate, fetched_at) VALUES ('USD', 'THB', '2026-03-02', '31', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO fx_rate_lookups (base, quote, requested_date, rate_date, fetched_at) VALUES ('USD', 'THB', '2026-03-02', '2026-03-02', now())`); err != nil {
		t.Fatal(err)
	}

	st, err := Open(url)
	if err != nil {
		t.Fatalf("open v13: %v", err)
	}
	defer st.Close()
	if v := schemaVersion(t, url); v != SchemaVersion {
		t.Errorf("schema version after upgrade = %d, want %d", v, SchemaVersion)
	}
	rate, date, src, _, ok, err := st.FXLookup(ctx, "USD", "THB", "2026-03-02")
	if err != nil || !ok || rate != "31" || date != "2026-03-02" || src != "frankfurter" {
		t.Errorf("old cached rate: %s %s %s %v %v", rate, date, src, ok, err)
	}
	if err := st.FXStore(ctx, "VND", "THB", "latest", "2026-03-03", "0.0013", "currency_api", time.Now()); err != nil {
		t.Fatal(err)
	}
	if rate, _, src, _, ok, err := st.FXLookup(ctx, "VND", "THB", "latest"); err != nil || !ok || rate != "0.0013" || src != "currency_api" {
		t.Errorf("new cached rate: %s %s %v %v", rate, src, ok, err)
	}
	if err := st.FXStore(ctx, "VND", "USD", "latest", "2026-03-03", "1", "somewhere", time.Now()); err == nil {
		t.Error("unknown source accepted")
	}

	const owner = "00000000-0000-4000-8000-000000000001"
	if _, err := db.Exec(`INSERT INTO users (uid, display_name, created_at) VALUES ($1, 'Owner', now())`, owner); err != nil {
		t.Fatal(err)
	}
	insert := func(source string) error {
		_, err := db.Exec(`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, to_balance_uid, account, spent_at, spent_at_utc, created_at,
				to_amount_minor, to_amount_scale, to_currency, exchange_rate, rate_source, rate_date)
			VALUES (gen_random_uuid(), $1, 'transfer', 1000000, 0, 'VND', '00000000-0000-4000-8000-0000000000b1', '00000000-0000-4000-8000-0000000000b2', 'Cash', '2026-03-03T12:00:00+07:00', now(), now(),
				1300, 2, 'THB', '0.0013', $2, '2026-03-03')`, owner, source)
		return err
	}
	if err := insert("currency_api"); err != nil {
		t.Errorf("rate_source currency_api after upgrade: %v", err)
	}
	if err := insert("elsewhere"); err == nil {
		t.Error("unknown rate_source accepted")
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
