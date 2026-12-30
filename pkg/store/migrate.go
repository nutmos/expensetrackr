package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
)

// Schema versioning.
//
// Applied versions are recorded in the table schema_migrations (one row per
// version). migrations[i] upgrades a database from version i to i+1;
// migrations[0] creates the baseline (schema.go) in an empty database.
//
//	v1  baseline: the complete schema in baselineSchema (schema.go)
//	v2  balance names no longer unique (migrate_v2.go)
//	v3  transaction type repay_debt allowed (migrate_v3.go)
//	v4  optional foreign-currency amount on transactions (migrate_v4.go)
//	v5  optional interest and fees on repay_debt (migrate_v5.go)
//	v6  balance adjustments editable and deletable (migrate_v6.go)
//	v7  balances can be hidden (migrate_v7.go)
//	v8  transaction type asset_sale with gain/loss (migrate_v8.go)
//	v9  transaction type beginning_balance, one per balance (migrate_v9.go)
//	v10 encryption_state (encryption at rest, since removed; migrate_v10.go)
//	v11 split transactions: transactions.splits (migrate_v11.go)
//	v12 asset sale with a principal of 0 and a gain (migrate_v12.go)
//	v13 repay_debt can close the repaid account: close_account (migrate_v13.go)
//	v14 second exchange-rate source: fx_rates.source, rate_source 'currency_api' (migrate_v14.go)
//	v15 base currency from the oldest balance for users without one (migrate_v15.go)
//	v16 planned transactions: transactions.status, auto_post (migrate_v16.go)
//
// All pending steps run in one SQL transaction (Postgres DDL is
// transactional), so a failed upgrade leaves the database as it was. The
// transaction first takes an advisory lock on the current schema, so two
// servers (or parallel tests in one schema) starting at once migrate one
// after the other instead of racing.
//
// Adding a migration (v2, v3, ...):
//
//  1. Append a func(ctx, tx) error to migrations; never reorder or edit a
//     step that has shipped. SchemaVersion follows automatically.
//  2. Leave baselineSchema alone: it stays the v1 schema. A brand-new
//     database runs every step from 0, so it ends up with the baseline plus
//     all later migrations, exactly like an upgraded one.
//  3. Add a test that builds a database at the previous version and checks
//     the upgrade (and that a fresh database matches an upgraded one).
//  4. Add a row to the version list above and to the "Database schema"
//     section of docs/data-model.md.
//
// Opening a database whose version is newer than SchemaVersion fails with
// ErrUnsupportedSchema and leaves it untouched.

// migration upgrades the schema by one version inside a SQL transaction.
type migration func(ctx context.Context, tx *sql.Tx) error

// migrations[i] upgrades from version i to i+1. Append only.
var migrations = []migration{
	// 0 -> 1: baseline schema (empty database only).
	createBaseline,
	// 1 -> 2: drop the unique index on balance names.
	allowDuplicateBalanceNames,
	// 2 -> 3: allow transaction type repay_debt.
	allowRepayDebtType,
	// 3 -> 4: foreign_amount_minor / foreign_amount_scale / foreign_currency.
	addForeignAmount,
	// 4 -> 5: interest_amount_minor / fee_amount_minor on repay_debt.
	addRepayDebtCharges,
	// 5 -> 6: balance_adjustment rows count as applied; drop the check against it.
	allowAdjustmentEdits,
	// 6 -> 7: balances.hidden.
	addBalanceHidden,
	// 7 -> 8: asset_sale type, gain_loss_minor / entire_asset_sale.
	addAssetSale,
	// 8 -> 9: beginning_balance type; one per existing balance.
	addBeginningBalance,
	// 9 -> 10: encryption_state (kept: encryption at rest was removed, but
	// databases already at v10 must still open; see checkNotEncrypted).
	addEncryptionState,
	// 10 -> 11: transactions.splits (split expenses and income).
	addSplits,
	// 11 -> 12: asset_sale amount_minor may be 0 (with a gain).
	allowZeroPrincipalSale,
	// 12 -> 13: transactions.close_account (repay_debt closes the account).
	addCloseAccount,
	// 13 -> 14: fx_rates.source; rate_source may be 'currency_api'.
	addRateSources,
	// 14 -> 15: preferences.base_currency from the oldest balance when unset.
	inferBaseCurrency,
	// 15 -> 16: transactions.status ('posted' or 'planned') and auto_post.
	addPlannedStatus,
}

// SchemaVersion is the version a fully migrated database has.
var SchemaVersion = len(migrations)

// ErrUnsupportedSchema is returned by Open for a database created by a newer
// build (its schema version is above SchemaVersion). It is not modified.
var ErrUnsupportedSchema = errors.New("unsupported database schema")

func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// One migrator per schema at a time; released at commit or rollback.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('expensetrackr.migrate.' || current_schema()))`); err != nil {
		return fmt.Errorf("migrate: lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    integer     PRIMARY KEY CHECK (version >= 1),
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > SchemaVersion {
		return fmt.Errorf("%w: database schema version %d is newer than this binary supports (%d)",
			ErrUnsupportedSchema, version, SchemaVersion)
	}
	if version == SchemaVersion {
		return nil // up to date; the deferred rollback releases the lock
	}
	for v := version; v < SchemaVersion; v++ {
		if err := migrations[v](ctx, tx); err != nil {
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, v+1); err != nil {
			return fmt.Errorf("migration %d: record version: %w", v+1, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrate: commit: %w", err)
	}
	log.Printf("store: migrated schema from version %d to %d", version, SchemaVersion)
	return nil
}

// createBaseline is migration 0 -> 1: the full baseline schema.
func createBaseline(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, baselineSchema); err != nil {
		return fmt.Errorf("create baseline schema: %w", err)
	}
	return nil
}
