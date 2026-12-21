package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Migration 14 -> 15: a base currency for users who never chose one (issue
// #277).
//
// The base currency used to default to USD until the user changed it in
// Settings, so a user whose money is all in THB got reports and budgets in
// USD, and nothing at all while no USD rate was available. A new balance now
// sets the base currency of a user who has none (CreateBalance); this step
// does the same for existing users, from their oldest balance. Users without
// balances keep the default until they add one.
func inferBaseCurrency(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE users u SET preferences = u.preferences || jsonb_build_object('base_currency', first.currency::text)
		FROM (SELECT DISTINCT ON (user_uid) user_uid, currency FROM balances ORDER BY user_uid, id) first
		WHERE first.user_uid = u.uid AND NOT u.preferences ? 'base_currency'`); err != nil {
		return fmt.Errorf("infer base currency: %w", err)
	}
	return nil
}
