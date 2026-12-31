package posting

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// TestBackoff: the wait doubles from 1 minute to 1 hour, and an edit (a new
// version) starts it over.
func TestBackoff(t *testing.T) {
	var j Job
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	if j.waiting("a", 1, now) {
		t.Error("waiting before any failure")
	}
	for i, minutes := range []int{1, 2, 4, 8, 16, 32, 60, 60} {
		want := time.Duration(minutes) * time.Minute
		if got := j.recordFailure("a", 1, now); got != want {
			t.Fatalf("failure %d: retry in %s, want %s", i+1, got, want)
		}
		due := now.Add(want)
		if !j.waiting("a", 1, due.Add(-retrySlack-time.Second)) {
			t.Errorf("failure %d: not waiting before the retry", i+1)
		}
		if j.waiting("a", 1, due.Add(-retrySlack)) {
			t.Errorf("failure %d: a tick %s early does not retry", i+1, retrySlack)
		}
		now = due
	}
	if j.waiting("b", 1, now) {
		t.Error("another transaction waits too")
	}
	j.recordFailure("a", 1, now)
	if j.waiting("a", 2, now) {
		t.Error("an edited transaction waits")
	}
	if got := j.recordFailure("a", 2, now); got != firstRetry {
		t.Errorf("after an edit: retry in %s, want %s", got, firstRetry)
	}
}

// TestReason: messages that quote the user's data are not logged.
func TestReason(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&validate.ValidationError{Fields: map[string]string{"to_balance_uid": `"Savings" is closed`, "amount": "5000 is too much"}}, "validation failed: amount, to_balance_uid"},
		{fmt.Errorf("post: %w", validate.NewFieldError("balance_uid", `"Savings"`)), "validation failed: balance_uid"},
		{&store.DuplicateImportRefError{}, "duplicate import_ref"},
		{fmt.Errorf("%w: THB to XYZ", fx.ErrUnsupported), fx.ErrUnsupported.Error()},
		{ErrNoFX, ErrNoFX.Error()},
		{errors.New("connection refused"), "connection refused"},
	} {
		if got := reason(c.err); got != c.want {
			t.Errorf("reason(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
