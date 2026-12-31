package posting

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/clock"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

const (
	// runInterval is the time between two runs of the Job.
	runInterval = time.Minute
	// defaultBatchSize is how many due transactions are read at a time.
	defaultBatchSize = 100
	// A failed transaction is retried after firstRetry, then twice as long
	// each time, up to maxRetry.
	firstRetry = time.Minute
	maxRetry   = time.Hour
	// retrySlack keeps a tick that comes slightly early from putting a retry
	// off by a whole runInterval.
	retrySlack = 5 * time.Second
)

// Job posts the planned transactions with auto_post whose time has come, of
// all active users. Several jobs (servers) may work on one database: the
// version check in Poster.Post posts each transaction once. A Job is used by
// one goroutine at a time.
type Job struct {
	Poster
	// Clock overrides the clock (tests); nil = time.Now.
	Clock clock.Func
	// BatchSize overrides defaultBatchSize (tests); 0 = default.
	BatchSize int

	// failed holds the backoff of the due transactions that could not be
	// posted. It is lost on restart, which only means an early retry.
	failed map[common_type.UID]failure
}

type failure struct {
	version int64 // an edited transaction is retried at once
	delay   time.Duration
	at      time.Time // when the last attempt was made
}

// Run runs the job now and then every runInterval, until ctx is done.
func (j *Job) Run(ctx context.Context) {
	ticker := time.NewTicker(runInterval)
	defer ticker.Stop()
	for {
		j.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RunOnce posts what is due now, oldest first. Failures are logged, not
// returned: a transaction that fails stays planned and the rest go on.
func (j *Job) RunOnce(ctx context.Context) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("posting planned transactions panicked", slog.String("type", fmt.Sprintf("%T", p)), slog.String("stack", string(debug.Stack())))
		}
	}()
	size := j.BatchSize
	if size <= 0 {
		size = defaultBatchSize
	}
	now := j.Clock.Now()
	due := map[common_type.UID]bool{}
	var after *store.ListCursor
	for {
		rows, next, err := j.Store.ListDueAutoPost(ctx, now, after, size)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("list due planned transactions", slog.Any("error", err))
			}
			return
		}
		for _, row := range rows {
			if ctx.Err() != nil {
				return
			}
			due[row.UID] = true
			j.postDue(ctx, row, now)
		}
		if next == nil {
			break
		}
		after = next
	}
	// Forget those no longer due: posted, deleted, made manual or moved.
	for uid := range j.failed {
		if !due[uid] {
			delete(j.failed, uid)
		}
	}
}

// postDue posts one due transaction unless it is waiting for a retry.
func (j *Job) postDue(ctx context.Context, row store.DueTransaction, now time.Time) {
	if j.waiting(row.UID, row.Version, now) {
		return
	}
	err := j.tryPost(ctx, row)
	if err == nil || errors.Is(err, store.ErrVersionConflict) || errors.Is(err, store.ErrNotFound) {
		delete(j.failed, row.UID) // posted, or somebody else handled it
		return
	}
	if ctx.Err() != nil {
		return // shutting down
	}
	delay := j.recordFailure(row.UID, row.Version, now)
	slog.Warn("planned transaction not posted", slog.String("uid", string(row.UID)),
		slog.String("reason", reason(err)), slog.Duration("retry_in", delay))
}

// waiting reports whether uid failed at this version and its retry is not due
// yet.
func (j *Job) waiting(uid common_type.UID, version int64, now time.Time) bool {
	last, ok := j.failed[uid]
	return ok && last.version == version && now.Sub(last.at) < last.delay-retrySlack
}

// recordFailure notes a failed attempt at now and returns the time until the
// next one: twice the last delay, or firstRetry for a new version.
func (j *Job) recordFailure(uid common_type.UID, version int64, now time.Time) time.Duration {
	delay := firstRetry
	if last, ok := j.failed[uid]; ok && last.version == version {
		delay = min(2*last.delay, maxRetry)
	}
	if j.failed == nil {
		j.failed = map[common_type.UID]failure{}
	}
	j.failed[uid] = failure{version: version, delay: delay, at: now}
	return delay
}

// tryPost is Post with a panic turned into an error, so one bad row does not
// stop the others.
func (j *Job) tryPost(ctx context.Context, row store.DueTransaction) (err error) {
	defer func() {
		if p := recover(); p != nil {
			// The panic value could hold data of the row: only its type.
			slog.Error("posting a planned transaction panicked", slog.String("uid", string(row.UID)), slog.String("stack", string(debug.Stack())))
			err = fmt.Errorf("panic (%T)", p)
		}
	}()
	_, err = j.Post(ctx, row.UserUID, row.Transaction, nil)
	return err
}

// reason is err for the log. Validation and duplicate messages quote balance
// names, amounts or import refs, so only the field names are logged.
func reason(err error) string {
	var ve *validate.ValidationError
	var dup *store.DuplicateImportRefError
	if errors.As(err, &ve) {
		fields := make([]string, 0, len(ve.Fields))
		for f := range ve.Fields {
			fields = append(fields, f)
		}
		slices.Sort(fields)
		return "validation failed: " + strings.Join(fields, ", ")
	}
	if errors.As(err, &dup) {
		return "duplicate import_ref"
	}
	if errors.Is(err, fx.ErrUnsupported) {
		return fx.ErrUnsupported.Error()
	}
	return err.Error()
}
