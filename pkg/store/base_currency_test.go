package store

import (
	"context"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/user"
)

func storedBaseCurrency(t *testing.T, st *Store, uid string) string {
	t.Helper()
	u, err := st.GetUserByUID(context.Background(), uid)
	if err != nil {
		t.Fatal(err)
	}
	return u.Preferences.BaseCurrency
}

// TestFirstBalanceSetsBaseCurrency: issue #277. A user without a base
// currency gets the currency of their first balance; later balances and a
// base currency the user chose are left alone.
func TestFirstBalanceSetsBaseCurrency(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	owner := seedOwner(t, st)
	if got := storedBaseCurrency(t, st, owner); got != "" {
		t.Fatalf("new user base currency = %q, want unset", got)
	}
	thb := mustBalance(t, balance.Input{Name: "KBank", Type: "payment_account", Currency: "THB", Balance: dec("100")})
	if err := st.CreateBalance(ctx, owner, &thb); err != nil {
		t.Fatal(err)
	}
	if got := storedBaseCurrency(t, st, owner); got != "THB" {
		t.Fatalf("after first balance base currency = %q, want THB", got)
	}
	sgd := mustBalance(t, balance.Input{Name: "DBS", Type: "payment_account", Currency: "SGD", Balance: dec("1")})
	if err := st.CreateBalance(ctx, owner, &sgd); err != nil {
		t.Fatal(err)
	}
	if got := storedBaseCurrency(t, st, owner); got != "THB" {
		t.Errorf("after second balance base currency = %q, want THB", got)
	}

	chosen := user.User{DisplayName: "Chose EUR", Preferences: user.UserPreferences{BaseCurrency: "EUR"}}
	if err := st.CreateUser(ctx, &chosen); err != nil {
		t.Fatal(err)
	}
	b := mustBalance(t, balance.Input{Name: "Cash", Type: "payment_account", Currency: "JPY", Balance: dec("1")})
	if err := st.CreateBalance(ctx, chosen.UID.String(), &b); err != nil {
		t.Fatal(err)
	}
	if got := storedBaseCurrency(t, st, chosen.UID.String()); got != "EUR" {
		t.Errorf("chosen base currency = %q after a balance, want EUR", got)
	}
}

func TestMigrateV14ToV15(t *testing.T) {
	url := testURL(t)
	buildV1(t, url)
	db := rawDB(t, url)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[1:14] {
		if err := m(ctx, tx); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations (version) SELECT generate_series(2, 14)`); err != nil {
		t.Fatal(err)
	}
	const (
		unset  = "00000000-0000-4000-8000-000000000001" // balances, no base currency
		chosen = "00000000-0000-4000-8000-000000000002" // balances, base currency chosen
		empty  = "00000000-0000-4000-8000-000000000003" // no balances
	)
	if _, err := db.Exec(`INSERT INTO users (uid, display_name, preferences, created_at) VALUES
		($1, 'Unset', '{"currencies":["SGD","THB"]}', now()), ($2, 'Chosen', '{"base_currency":"USD"}', now()), ($3, 'Empty', '{}', now())`,
		unset, chosen, empty); err != nil {
		t.Fatal(err)
	}
	for _, b := range []struct{ owner, cur string }{{unset, "THB"}, {unset, "SGD"}, {chosen, "THB"}} {
		if _, err := db.Exec(`INSERT INTO balances (uid, user_uid, name, type, currency, amount_scale, balance_minor, created_at)
			VALUES (gen_random_uuid(), $1, 'B', 'payment_account', $2, 2, 0, now())`, b.owner, b.cur); err != nil {
			t.Fatal(err)
		}
	}

	st, err := Open(url)
	if err != nil {
		t.Fatalf("open v14: %v", err)
	}
	defer st.Close()
	if v := schemaVersion(t, url); v != SchemaVersion {
		t.Errorf("schema version after upgrade = %d, want %d", v, SchemaVersion)
	}
	for uid, want := range map[string]string{unset: "THB", chosen: "USD", empty: ""} {
		if got := storedBaseCurrency(t, st, uid); got != want {
			t.Errorf("user %s base currency = %q, want %q", uid, got, want)
		}
	}
	u, _ := st.GetUserByUID(ctx, unset)
	if len(u.Preferences.Currencies) != 2 {
		t.Errorf("other preferences lost: %+v", u.Preferences)
	}
}
