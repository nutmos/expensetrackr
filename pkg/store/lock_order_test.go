package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// whileHeld locks balance held in a transaction of its own, starts op, waits
// until op is blocked on that lock, calls during with the holding
// transaction, commits it and returns op's error. An op that takes its locks
// in another order than the rest of the store shows up as an error of during.
func (f *fixture) whileHeld(held balance.Balance, op func() error, during func(tx *sql.Tx) error) error {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tx, err := f.st.db.BeginTx(ctx, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var pid int
	if err := tx.QueryRowContext(ctx, `SELECT pg_backend_pid() FROM balances WHERE id = $1 FOR UPDATE`, held.ID).Scan(&pid); err != nil {
		f.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- op() }()
	for blocked := false; !blocked; {
		select {
		case err := <-done:
			f.t.Fatalf("finished without waiting for balance %s: %v", held.Name, err)
		case <-time.After(5 * time.Millisecond):
		}
		if err := f.st.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := during(tx); err != nil {
		f.t.Errorf("while the write waits for balance %s: %v", held.Name, err)
		_ = tx.Rollback()
	} else if err := tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		f.t.Fatal("the write never finished")
		return nil
	}
}

// TestLockOrder: every write waits for its first balance while holding no
// other lock on the user's transactions or on a balance that comes later in
// uid order. Otherwise it could deadlock with a write holding that balance
// (issue #357).
func TestLockOrder(t *testing.T) {
	ctx := context.Background()
	type env struct {
		*fixture
		exp, xfer, roi transaction.Transaction
	}
	cases := []struct {
		name string
		held string // the first balance the write needs
		op   func(e env) error
	}{
		{"delete balance", "pay", func(e env) error {
			_, err := e.st.DeleteBalance(ctx, e.userUID, e.pay.ID)
			return err
		}},
		{"delete balance linked to an earlier one", "pay", func(e env) error {
			_, err := e.st.DeleteBalance(ctx, e.userUID, e.gold.ID)
			return err
		}},
		{"update transaction", "pay", func(e env) error {
			_, err := e.st.UpdateWith(ctx, e.userUID, e.exp.ID, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
				cur.Note = "edited"
				return cur, nil
			})
			return err
		}},
		{"move transaction to an earlier balance", "pay", func(e env) error {
			_, err := e.st.UpdateWith(ctx, e.userUID, e.roi.ID, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
				cur.BalanceUID, cur.Account = e.pay.UID, e.pay.Name
				return cur, nil
			})
			return err
		}},
		{"delete transaction", "pay", func(e env) error {
			return e.st.DeleteWith(ctx, e.userUID, e.xfer.ID, WriteOptions{})
		}},
		{"create with a linked asset", "gold", func(e env) error {
			n := e.tx("return_on_investment", "1", "THB", e.pay, &e.gold)
			return e.st.Create(ctx, e.userUID, &n)
		}},
		{"bulk, later balance first", "pay", func(e env) error {
			_, err := e.st.CreateBulk(ctx, e.userUID, []BulkItem{
				{Tx: e.tx("expense", "1", "THB", e.card, nil)},
				{Tx: e.tx("expense", "1", "THB", e.pay, nil)},
			}, BulkOptions{})
			return err
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			e := env{fixture: f}
			e.exp = f.create(f.tx("expense", "5", "THB", f.pay, nil))
			e.xfer = f.create(f.tx("transfer", "10", "THB", f.pay, &f.gold))
			e.roi = f.create(f.tx("return_on_investment", "7", "THB", f.card, &f.gold))
			held := map[string]balance.Balance{"pay": f.pay, "gold": f.gold}[c.held]
			err := f.whileHeld(held, func() error { return c.op(e) }, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, `SELECT 1 FROM balances WHERE uid > $1 FOR UPDATE NOWAIT`, held.UID); err != nil {
					return fmt.Errorf("a later balance is locked: %w", err)
				}
				if _, err := tx.ExecContext(ctx, `SELECT 1 FROM transactions FOR UPDATE NOWAIT`); err != nil {
					return fmt.Errorf("a transaction is locked: %w", err)
				}
				return nil
			})
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		})
	}
}

// TestWritesSeeChangesMadeWhileWaiting: a write that waited for its balances
// uses its transactions as they are then, including a balance they were
// linked to meanwhile.
func TestWritesSeeChangesMadeWhileWaiting(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"delete balance", "delete transaction", "update transaction"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			e := f.create(f.tx("transfer", "10", "THB", f.pay, &f.gold)) // pay 990, gold 510
			op := map[string]func() error{
				"delete balance": func() error {
					_, err := f.st.DeleteBalance(ctx, f.userUID, f.pay.ID)
					return err
				},
				"delete transaction": func() error {
					return f.st.DeleteWith(ctx, f.userUID, e.ID, WriteOptions{})
				},
				"update transaction": func() error {
					_, err := f.st.UpdateWith(ctx, f.userUID, e.ID, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
						cur.Note = "edited"
						return cur, nil
					})
					return err
				},
			}[name]
			err := f.whileHeld(f.pay, op, func(tx *sql.Tx) error { // now to the loan
				_, err := tx.ExecContext(ctx, `UPDATE transactions SET to_balance_uid = $1, to_account = 'loan', version = version + 1 WHERE id = $2`, f.loan.UID, e.ID)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			f.want(f.gold, "510.00", 2)
			if name == "update transaction" {
				got, err := f.st.Get(ctx, f.userUID, e.ID)
				if err != nil || got.Note != "edited" || got.ToBalanceUID == nil || *got.ToBalanceUID != f.loan.UID {
					t.Errorf("update lost the concurrent change: %+v, %v", got, err)
				}
				return
			}
			f.want(f.loan, "5010.00", 2) // the transfer reversed on the loan
		})
	}
}

// TestInTxRetries: a deadlock or a stale read runs the callback again, a
// limited number of times; another error does not.
func TestInTxRetries(t *testing.T) {
	st := openTestStore(t)
	deadlock := fmt.Errorf("adjust balance: %w", &pgconn.PgError{Code: "40P01"})
	other := &pgconn.PgError{Code: "23505"}
	for _, c := range []struct {
		name     string
		err      error
		failures int
		calls    int
		want     error
	}{
		{"deadlock once", deadlock, 1, 2, nil},
		{"stale once", errStaleRead, 1, 2, nil},
		{"always deadlock", deadlock, 100, maxTxAttempts, deadlock},
		{"always stale", errStaleRead, 100, maxTxAttempts, ErrVersionConflict},
		{"other error", other, 100, 1, other},
	} {
		calls := 0
		err := st.inTx(context.Background(), "test", func(*sql.Tx) error {
			calls++
			if calls <= c.failures {
				return c.err
			}
			return nil
		})
		if calls != c.calls || !errors.Is(err, c.want) {
			t.Errorf("%s: %d call(s), %v; want %d, %v", c.name, calls, err, c.calls, c.want)
		}
	}
}

// TestConcurrentDeleteBalance is issue #357 end to end: deleting a balance
// while other requests create backdated transactions on it (which move its
// beginning balance), and edit and delete its transactions. Losing the race
// is fine (the balance is gone); a database error is not.
func TestConcurrentDeleteBalance(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for round := 0; round < 10; round++ {
		b := mustBalance(t, balance.Input{Name: fmt.Sprintf("b%d", round), Type: "payment_account", Currency: "THB", Balance: dec("100")})
		if err := f.st.CreateBalance(ctx, f.userUID, &b); err != nil {
			t.Fatal(err)
		}
		var txs []transaction.Transaction
		for i := 0; i < 6; i++ {
			txs = append(txs, f.create(f.tx("transfer", "1", "THB", b, &f.pay)))
		}
		var wg sync.WaitGroup
		run := func(op func() error) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := op()
				if pe, ok := pgError(err); ok || errors.Is(err, errStaleRead) {
					t.Errorf("round %d: %v (%v)", round, err, pe)
				}
			}()
		}
		for i := range txs {
			n := f.tx("transfer", "1", "THB", f.pay, &b)
			n.SpentTime = n.SpentTime.AddDate(0, 0, -round*10-i-1)
			n.SpentAt = n.SpentTime.Format(time.RFC3339)
			run(func() error { return f.st.Create(ctx, f.userUID, &n) })
			if i%2 == 0 {
				run(func() error { return f.st.DeleteWith(ctx, f.userUID, txs[i].ID, WriteOptions{}) })
			} else {
				run(func() error {
					_, err := f.st.UpdateWith(ctx, f.userUID, txs[i].ID, WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
						cur.Note = "edited"
						return cur, nil
					})
					return err
				})
			}
		}
		run(func() error { _, err := f.st.DeleteBalance(ctx, f.userUID, b.ID); return err })
		wg.Wait()
		if _, err := f.st.GetBalance(ctx, f.userUID, b.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("round %d: balance not deleted: %v", round, err)
		}
	}
	// Every transfer went with its balance, so its effect on pay did too.
	if got, _ := f.amount(f.pay); got != "1000.00" {
		t.Errorf("pay = %s, want 1000.00", got)
	}
}
