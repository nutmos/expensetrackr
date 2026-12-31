package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/posting"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/store/storetest"

	"github.com/gin-gonic/gin"
)

// postingFixture is an API server and the posting job on the same database,
// with a fixed clock and a rate service that can be taken down.
type postingFixture struct {
	t      *testing.T
	h      http.Handler
	st     *store.Store
	url    string
	user   string
	now    time.Time
	down   atomic.Bool
	lookup atomic.Int32
	// onLookup runs inside a rate lookup of the job: between its read of a
	// transaction and the write.
	onLookup func()
	client   *fx.Client
}

func newPostingFixture(t *testing.T) *postingFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	f := &postingFixture{t: t, url: storetest.URL(t), now: time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)}
	st, err := store.Open(f.url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f.st = st
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.lookup.Add(1)
		if f.onLookup != nil {
			f.onLookup()
		}
		if f.down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"date":"2026-10-09","rates":{"THB":33.5}}`))
	}))
	t.Cleanup(srv.Close)
	// No cache: every lookup reaches srv.
	f.client = &fx.Client{BaseURL: srv.URL, Clock: func() time.Time { return f.now }}
	static := fstest.MapFS{"index.html": {Data: []byte("x")}}
	f.h = loggedIn(t, (&Server{Store: st, Static: static, FX: f.client}).Router(), st)
	_, me := do(t, f.h, "GET", "/api/auth/me", "")
	f.user = me["uid"].(string)
	return f
}

func (f *postingFixture) job() *posting.Job {
	return &posting.Job{Poster: posting.Poster{Store: f.st, FX: f.client}, Clock: func() time.Time { return f.now }}
}

func (f *postingFixture) post(path, body string) string {
	f.t.Helper()
	rec, b := do(f.t, f.h, "POST", path, body)
	if rec.Code != http.StatusCreated {
		f.t.Fatalf("POST %s %s: %d %s", path, body, rec.Code, rec.Body)
	}
	return b["uid"].(string)
}

func (f *postingFixture) get(uid string) map[string]any {
	f.t.Helper()
	rec, b := do(f.t, f.h, "GET", "/api/transactions/"+uid, "")
	if rec.Code != http.StatusOK {
		f.t.Fatalf("GET %s: %d %s", uid, rec.Code, rec.Body)
	}
	return b
}

func (f *postingFixture) status(uid, want string) {
	f.t.Helper()
	if got := f.get(uid)["status"]; got != want {
		f.t.Errorf("transaction status %v, want %s", got, want)
	}
}

// amounts is what each balance holds (its debt for a liability).
func (f *postingFixture) amounts(uids ...string) []string {
	f.t.Helper()
	out := make([]string, len(uids))
	for i, uid := range uids {
		_, b := do(f.t, f.h, "GET", "/api/balances/"+uid, "")
		if d, ok := b["debt"].(string); ok {
			out[i] = d
		} else {
			out[i], _ = b["balance"].(string)
		}
	}
	return out
}

func (f *postingFixture) wantAmounts(uids []string, want ...string) {
	f.t.Helper()
	if got := f.amounts(uids...); !reflect.DeepEqual(got, want) {
		f.t.Errorf("balances %v, want %v", got, want)
	}
}

const dueAt = "2026-10-09T09:00:00+07:00"

func duePlan(balance, spentAt, extra string) string {
	return `{"status":"planned","type":"expense","amount":"50","currency":"THB","balance_uid":"` + balance +
		`","spent_at":"` + spentAt + `"` + extra + `}`
}

func TestPostingJobPostsDueOnce(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	due := f.post("/api/transactions", duePlan(cash, dueAt, ""))
	exactly := f.post("/api/transactions", duePlan(cash, "2026-10-13T19:00:00+07:00", "")) // == now
	manual := f.post("/api/transactions", duePlan(cash, dueAt, `,"auto_post":false`))
	later := f.post("/api/transactions", duePlan(cash, "2026-10-13T19:00:01+07:00", ""))

	job := f.job()
	job.RunOnce(context.Background())
	job.RunOnce(context.Background())
	f.status(due, "posted")
	f.status(exactly, "posted")
	f.status(manual, "planned")
	f.status(later, "planned")
	f.wantAmounts([]string{cash}, "9900.00")
	if e := f.get(due); e["version"] != float64(2) || e["auto_post"] != false || e["spent_at"] != dueAt {
		t.Errorf("posted: %v", e)
	}
}

// TestPostingJobKeepsFields: posting changes the status and nothing else.
func TestPostingJobKeepsFields(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	card := seedCard(t, f.h, "Card", "THB")
	loan := f.post("/api/balances", `{"name":"Loan","type":"other_liability","currency":"THB","debt":"1000","limit":"5000"}`)
	gold := f.post("/api/balances", `{"name":"Gold","type":"other_asset","currency":"THB","balance":"500"}`)
	yen := seedPayable(t, f.h, "Yen", "JPY")
	dinar := seedPayable(t, f.h, "Dinar", "KWD")
	food := f.post("/api/categories", `{"name":"Food","type":"expense"}`)
	gain := f.post("/api/categories", `{"name":"Gain","type":"income"}`)

	planned := func(body string) string {
		return f.post("/api/transactions", `{"status":"planned","spent_at":"`+dueAt+`",`+body+`}`)
	}
	ids := []string{
		planned(`"type":"expense","currency":"THB","balance_uid":"` + card + `","note":"split","import_ref":"r1","foreign_amount":"3","foreign_currency":"USD",
			"splits":[{"amount":"10","category_uid":"` + food + `","note":"a"},{"amount":"20","category_uid":"` + food + `"}]`),
		planned(`"type":"repay_debt","amount":"100","interest_amount":"5","fee_amount":"1","currency":"THB","balance_uid":"` + cash + `","to_balance_uid":"` + loan + `","category_uid":"` + food + `"`),
		planned(`"type":"asset_sale","amount":"200","gain_loss":"25","currency":"THB","balance_uid":"` + cash + `","to_balance_uid":"` + gold + `","category_uid":"` + gain + `"`),
		planned(`"type":"transfer","amount":"10","currency":"USD","balance_uid":"` + usd + `","to_balance_uid":"` + cash + `","to_amount":"300"`),
		planned(`"type":"expense","amount":"100","currency":"JPY","balance_uid":"` + yen + `","category_uid":"` + food + `"`),
		planned(`"type":"expense","amount":"1.234","currency":"KWD","balance_uid":"` + dinar + `","category_uid":"` + food + `"`),
	}
	// A row from before categories were required still posts.
	legacy := planned(`"type":"expense","amount":"7","currency":"THB","balance_uid":"` + cash + `","category_uid":"` + food + `"`)
	db := f.db()
	if _, err := db.Exec(`UPDATE transactions SET category_uid = NULL WHERE uid = $1`, legacy); err != nil {
		t.Fatal(err)
	}
	ids = append(ids, legacy)
	balances := []string{cash, usd, card, loan, gold, yen, dinar}
	f.wantAmounts(balances, "10000.00", "10000.00", "0.00", "1000.00", "500.00", "10000", "10000.000")

	before := map[string]map[string]any{}
	for _, id := range ids {
		before[id] = f.get(id)
	}
	f.job().RunOnce(context.Background())
	for _, id := range ids {
		was, got := before[id], f.get(id)
		if got["status"] != "posted" || got["adjusts_balances"] != true {
			t.Errorf("not posted: %v", got)
		}
		for _, k := range []string{"status", "auto_post", "adjusts_balances", "version", "updated_at"} {
			delete(was, k)
			delete(got, k)
		}
		if !reflect.DeepEqual(was, got) {
			a, _ := json.Marshal(was)
			b, _ := json.Marshal(got)
			t.Errorf("posting changed the row:\n%s\n%s", a, b)
		}
	}
	// cash: -106 repayment, +225 sale, +300 transfer, -7 legacy.
	f.wantAmounts(balances, "10412.00", "9990.00", "30.00", "900.00", "300.00", "9900", "9998.766")
	if f.lookup.Load() != 0 {
		t.Errorf("a manual to_amount fetched %d rates", f.lookup.Load())
	}
}

func (f *postingFixture) db() *sql.DB {
	f.t.Helper()
	db, err := sql.Open("pgx", f.url)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { db.Close() })
	return db
}

func TestPostingJobTwoAtOnce(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	// Both jobs have read the transfer when they leave the rate lookup.
	id := f.post("/api/transactions", transferBody(usd, cash, "10", "USD", dueAt, `,"status":"planned"`))
	var both sync.WaitGroup
	both.Add(2)
	var waiting atomic.Int32
	f.onLookup = func() {
		if waiting.Add(1) <= 2 {
			both.Done()
			both.Wait()
		}
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { f.job().RunOnce(context.Background()) })
	}
	wg.Wait()
	f.status(id, "posted")
	f.wantAmounts([]string{usd, cash}, "9990.00", "10335.00")
	if v := f.get(id)["version"]; v != float64(2) {
		t.Errorf("version %v", v)
	}
}

func TestPostingJobSkipsChangedRows(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	ctx := context.Background()
	body := func(extra string) string { return transferBody(usd, cash, "10", "USD", dueAt, extra) }
	for name, c := range map[string]struct {
		method, body, status string
		want                 error
		cashAfter            string
	}{
		"edited":    {"PUT", body(`,"note":"new"`), "planned", store.ErrVersionConflict, "10000.00"},
		"manual":    {"PUT", body(`,"auto_post":false`), "planned", store.ErrVersionConflict, "10000.00"},
		"confirmed": {"PUT", body(`,"status":"posted","to_amount":"300"`), "posted", store.ErrVersionConflict, "10300.00"},
		"deleted":   {"DELETE", "", "", store.ErrNotFound, "10000.00"},
	} {
		t.Run(name, func(t *testing.T) {
			f.t = t
			id := f.post("/api/transactions", body(`,"status":"planned"`))
			read, err := f.st.GetByUID(ctx, f.user, common_type.UID(id))
			if err != nil {
				t.Fatal(err)
			}
			change := func() {
				if rec, _ := do(t, f.h, c.method, "/api/transactions/"+id, c.body); rec.Code >= 300 {
					t.Errorf("%s: %d %s", c.method, rec.Code, rec.Body)
				}
			}
			// Through the job: the change happens during its rate lookup.
			var once sync.Once
			var busy atomic.Bool
			f.onLookup = func() {
				if !busy.Swap(true) { // the PUT looks a rate up too
					once.Do(change)
				}
			}
			f.job().RunOnce(ctx)
			f.onLookup = nil
			if c.status != "" {
				f.status(id, c.status)
			}
			f.wantAmounts([]string{cash}, c.cashAfter)
			// And with the row as read before the change.
			if _, err := (posting.Poster{Store: f.st, FX: f.client}).Post(ctx, f.user, read, nil); !errors.Is(err, c.want) {
				t.Errorf("Post of the stale row: %v, want %v", err, c.want)
			}
			f.wantAmounts([]string{cash}, c.cashAfter)
			do(t, f.h, "DELETE", "/api/transactions/"+id, "")
		})
	}
}

// TestPostWithSpentAt: the confirm endpoint's use of Post.
func TestPostWithSpentAt(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	ctx := context.Background()
	id := f.post("/api/transactions", transferBody(usd, cash, "10", "USD", "2026-11-01T09:00:00+07:00", `,"status":"planned","auto_post":false`))
	read, err := f.st.GetByUID(ctx, f.user, common_type.UID(id))
	if err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 10, 12, 8, 30, 0, 5, time.FixedZone("", 7*3600))
	p := posting.Poster{Store: f.st, FX: f.client}
	got, err := p.Post(ctx, f.user, read, &when)
	if err != nil {
		t.Fatal(err)
	}
	if got.SpentAt != "2026-10-12T08:30:00+07:00" || got.Status != "posted" || f.get(id)["spent_at"] != got.SpentAt {
		t.Errorf("posted %+v", got)
	}
	f.wantAmounts([]string{cash}, "10335.00")
	// Posted already: returned unchanged.
	again, err := p.Post(ctx, f.user, got, nil)
	if err != nil || again.Version != got.Version {
		t.Errorf("again: %v %d", err, again.Version)
	}
	// Another user finds nothing to post.
	if _, err := p.Post(ctx, "00000000-0000-4000-8000-000000000000", read, nil); err == nil {
		t.Error("posted for another user")
	}
	f.wantAmounts([]string{cash}, "10335.00")
}

func TestPostingJobRetries(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	ctx := context.Background()
	transfer := f.post("/api/transactions", transferBody(usd, cash, "10", "USD", dueAt, `,"status":"planned"`))
	other := f.post("/api/transactions", duePlan(cash, "2026-10-10T09:00:00+07:00", ""))
	f.down.Store(true)
	f.lookup.Store(0)
	job := f.job()
	job.RunOnce(ctx)
	f.status(transfer, "planned")
	f.status(other, "posted")

	start := f.now
	tries := func(after time.Duration, want int32) {
		t.Helper()
		f.now = start.Add(after)
		job.RunOnce(ctx)
		if got := f.lookup.Load(); got != want {
			t.Errorf("after %v: %d lookups, want %d", after, got, want)
		}
	}
	m := time.Minute
	tries(30*time.Second, 1)
	tries(m, 2)
	tries(2*m, 2)
	tries(3*m, 3) // 2 minutes later
	tries(6*m, 3)
	tries(7*m, 4) // 4
	tries(15*m, 5)
	tries(31*m, 6)
	tries(63*m, 7)
	tries(122*m, 7)
	tries(123*m, 8) // capped at an hour
	tries(183*m, 9)

	// An edit is retried at once, and starts again at 1 minute.
	if rec, _ := do(t, f.h, "PUT", "/api/transactions/"+transfer, transferBody(usd, cash, "10", "USD", dueAt, `,"note":"x","to_amount":""`)); rec.Code != 200 {
		// The edit keeps the date, so it needs no rate.
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}
	tries(184*m, 10)
	tries(185*m, 11)

	f.down.Store(false)
	f.now = start.Add(190 * m)
	job.RunOnce(ctx)
	f.status(transfer, "posted")
	f.wantAmounts([]string{usd, cash}, "9990.00", "10285.00")
}

// TestPostingJobFailuresDoNotStarve: more failing rows than a batch holds do
// not block the ones after them.
func TestPostingJobFailuresDoNotStarve(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	var failing []string
	for range 5 {
		failing = append(failing, f.post("/api/transactions", transferBody(usd, cash, "10", "USD", dueAt, `,"status":"planned"`)))
	}
	good := f.post("/api/transactions", duePlan(cash, "2026-10-10T09:00:00+07:00", ""))
	f.down.Store(true)
	job := f.job()
	job.BatchSize = 2
	for i := range 3 {
		job.RunOnce(context.Background())
		f.now = f.now.Add(time.Minute)
		if i == 0 {
			f.status(good, "posted")
			// Added behind rows that are waiting for their retry.
			good = f.post("/api/transactions", duePlan(cash, "2026-10-11T09:00:00+07:00", ""))
		}
	}
	f.status(good, "posted")
	for _, id := range failing {
		f.status(id, "planned")
	}
}

func TestPostingJobLogsNoData(t *testing.T) {
	f := newPostingFixture(t)
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	rich := f.post("/api/balances", `{"name":"SecretAccount","type":"payment_account","currency":"THB","balance":"5"}`)
	cash := seedPayable(t, f.h, "Cash", "THB")
	bad := f.post("/api/transactions", `{"status":"planned","type":"income","amount":"90000.55","currency":"THB","note":"SecretNote","balance_uid":"`+rich+`","spent_at":"`+dueAt+`","category_uid":"`+
		f.post("/api/categories", `{"name":"Pay","type":"income"}`)+`"}`)
	good := f.post("/api/transactions", duePlan(cash, "2026-10-10T09:00:00+07:00", ""))
	// A currency that no longer fits: the store's message names the balance.
	if _, err := f.db().Exec(`UPDATE transactions SET currency = 'USD' WHERE uid = $1`, bad); err != nil {
		t.Fatal(err)
	}
	f.job().RunOnce(context.Background())
	f.status(bad, "planned")
	f.status(good, "posted")
	out := log.String()
	if !strings.Contains(out, bad) || !strings.Contains(out, "validation failed: balance_uid") {
		t.Errorf("log: %s", out)
	}
	for _, secret := range []string{"Secret", "90000", "92233720"} {
		if strings.Contains(out, secret) {
			t.Errorf("log holds %q: %s", secret, out)
		}
	}
}

func TestPostingJobSkipsDisabledUsers(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	id := f.post("/api/transactions", duePlan(cash, dueAt, ""))
	db := f.db()
	setStatus := func(s string) {
		if _, err := db.Exec(`UPDATE users SET status = $1 WHERE uid = $2`, s, f.user); err != nil {
			t.Fatal(err)
		}
	}
	setStatus("disabled")
	f.job().RunOnce(context.Background())
	setStatus("active")
	f.status(id, "planned")
	f.job().RunOnce(context.Background())
	f.status(id, "posted")
}

// TestPostingJobShutdown: stopping while a write waits inside its database
// transaction writes nothing.
func TestPostingJobShutdown(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	id := f.post("/api/transactions", duePlan(cash, dueAt, ""))
	db := f.db()
	lock, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback() }()
	if _, err := lock.Exec(`SELECT 1 FROM balances WHERE uid = $1 FOR UPDATE`, cash); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := lock.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); f.job().Run(ctx) }()
	for start := time.Now(); ; {
		var blocked int
		if err := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, pid).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked > 0 {
			break
		}
		if time.Since(start) > 10*time.Second {
			t.Fatal("the job never waited for the lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not stop")
	}
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	f.status(id, "planned")
	f.wantAmounts([]string{cash}, "10000.00")
	f.job().RunOnce(context.Background())
	f.status(id, "posted")
	f.wantAmounts([]string{cash}, "9950.00")
}

// TestPostingJobSurvivesPanic: a panic on one row does not stop the others or
// later runs.
func TestPostingJobSurvivesPanic(t *testing.T) {
	f := newPostingFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	transfer := f.post("/api/transactions", transferBody(usd, cash, "10", "USD", dueAt, `,"status":"planned"`))
	other := f.post("/api/transactions", duePlan(cash, "2026-10-10T09:00:00+07:00", ""))
	job := f.job()
	job.FX = &fx.Client{BaseURL: f.client.BaseURL, Clock: func() time.Time { panic("boom") }}
	job.RunOnce(context.Background())
	f.status(transfer, "planned")
	f.status(other, "posted")
	job.FX = f.client
	f.now = f.now.Add(time.Minute)
	job.RunOnce(context.Background())
	f.status(transfer, "posted")
}
