package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/auth"
	"github.com/nutmos/expensetrackr/pkg/store"
)

// sessionAt wraps h to send a new session of the user uid, valid around now.
func sessionAt(t *testing.T, h http.Handler, st *store.Store, uid string, now time.Time) http.Handler {
	t.Helper()
	ctx := context.Background()
	u, err := st.GetUserByUID(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(ctx, &store.Session{TokenHash: auth.HashToken(tok), UserUID: uid, CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeenAt: now}, *u.PasswordHash); err != nil {
		t.Fatal(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(sessionCookie); err != nil {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		}
		h.ServeHTTP(w, r)
	})
}

// newConfirmFixture is a postingFixture whose API server uses the fixed clock
// too (f.now, 2026-10-13T12:00:00Z).
func newConfirmFixture(t *testing.T) *postingFixture {
	t.Helper()
	f := newPostingFixture(t)
	srv := &Server{Store: f.st, FX: f.client, Clock: func() time.Time { return f.now }}
	f.h = sessionAt(t, srv.Router(), f.st, f.user, f.now)
	return f
}

func (f *postingFixture) confirm(uid, body string, hdr map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	f.t.Helper()
	return doH(f.t, f.h, "POST", "/api/transactions/"+uid+"/confirm", body, hdr)
}

// wantPosted confirms uid and checks the answer is the posted transaction.
func (f *postingFixture) wantPosted(uid, body string, hdr map[string]string, spentAt string, version float64) {
	f.t.Helper()
	rec, got := f.confirm(uid, body, hdr)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	wantState(f.t, "confirm", got, "posted", false)
	if got["spent_at"] != spentAt || got["version"] != version {
		f.t.Errorf("spent_at %v, version %v; want %s, %v", got["spent_at"], got["version"], spentAt, version)
	}
	if etag := rec.Header().Get("ETag"); etag != fmt.Sprintf(`"%v"`, version) {
		f.t.Errorf("ETag %s, want version %v", etag, version)
	}
}

func TestConfirmDate(t *testing.T) {
	f := newConfirmFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	manual := `,"auto_post":false`
	for _, c := range []struct {
		name, planned, extra, body, want string
	}{
		{"overdue keeps the planned time", dueAt, manual, "", dueAt},
		{"exactly now is kept", "2026-10-13T19:00:00+07:00", manual, "{}", "2026-10-13T19:00:00+07:00"},
		{"future becomes now", "2026-11-01T09:00:00+07:00", manual, "", "2026-10-13T19:00:00+07:00"},
		{"future, negative offset", "2026-11-01T09:00:00-05:30", manual, "", "2026-10-13T06:30:00-05:30"},
		{"automatic ahead of its date", "2026-11-01T09:00:00+07:00", "", `{"spent_at":null}`, "2026-10-13T19:00:00+07:00"},
		{"sent", "2026-11-01T09:00:00+07:00", manual, `{"spent_at":"2026-10-02T08:30:00.9+09:00"}`, "2026-10-02T08:30:00+09:00"},
		{"sent replaces a passed time", dueAt, "", `{"spent_at":"2026-10-12T08:30:00+07:00"}`, "2026-10-12T08:30:00+07:00"},
		{"sent by a clock 5 minutes ahead", dueAt, manual, `{"spent_at":"2026-10-13T19:05:00+07:00"}`, "2026-10-13T19:05:00+07:00"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.t = t
			id := f.post("/api/transactions", duePlan(cash, c.planned, c.extra))
			f.wantPosted(id, c.body, nil, c.want, 2)
			if got := f.get(id); got["spent_at"] != c.want {
				t.Errorf("stored spent_at %v", got["spent_at"])
			}
		})
	}
	f.t = t
	f.wantAmounts([]string{cash}, "9600.00") // 8 × 50
}

// TestConfirmOnce: repeating a confirm changes nothing, whatever it sends.
func TestConfirmOnce(t *testing.T) {
	f := newConfirmFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	id := f.post("/api/transactions", duePlan(cash, dueAt, ""))
	f.wantPosted(id, "", ifMatch(`"1"`), dueAt, 2)
	f.wantPosted(id, "", ifMatch(`"1"`), dueAt, 2)
	f.wantPosted(id, "", ifMatch(`"2"`), dueAt, 2)
	f.wantPosted(id, `{"spent_at":"2026-10-01T00:00:00Z"}`, nil, dueAt, 2)
	f.job().RunOnce(context.Background())
	f.wantAmounts([]string{cash}, "9950.00")

	// Posted by the job first.
	id = f.post("/api/transactions", duePlan(cash, dueAt, ""))
	f.job().RunOnce(context.Background())
	f.wantPosted(id, "", ifMatch(`"1"`), dueAt, 2)
	f.wantAmounts([]string{cash}, "9900.00")
}

func TestConfirmRejected(t *testing.T) {
	f := newConfirmFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	id := f.post("/api/transactions", duePlan(cash, dueAt, ""))
	if rec, _ := putMerged(t, f.h, "/api/transactions/"+id, `{"note":"edited"}`); rec.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}

	rec, got := f.confirm(id, "", ifMatch(`"1"`))
	cur, _ := got["current"].(map[string]any)
	if rec.Code != http.StatusConflict || got["code"] != codeVersionConflict || cur["status"] != "planned" || rec.Header().Get("ETag") != `"2"` {
		t.Errorf("stale: %d %s", rec.Code, rec.Body)
	}
	for name, c := range map[string]struct {
		body string
		hdr  map[string]string
		code int
	}{
		"malformed If-Match": {"", map[string]string{"If-Match": "abc"}, http.StatusBadRequest},
		"unknown field":      {`{"amount":"1"}`, nil, http.StatusBadRequest},
		"version in body":    {`{"version":2}`, nil, http.StatusBadRequest},
		"malformed":          {`{`, nil, http.StatusBadRequest},
		"not an object":      {`[]`, nil, http.StatusBadRequest},
		"two objects":        {`{}{}`, nil, http.StatusBadRequest},
		"wrong kind":         {`{"spent_at":5}`, nil, http.StatusBadRequest},
		"too large":          {`{"spent_at":"` + strings.Repeat("1", maxBodyBytes) + `"}`, nil, http.StatusBadRequest},
		"no offset":          {`{"spent_at":"2026-10-09T09:00:00"}`, nil, http.StatusUnprocessableEntity},
		"date only":          {`{"spent_at":"2026-10-09"}`, nil, http.StatusUnprocessableEntity},
		"empty":              {`{"spent_at":""}`, nil, http.StatusUnprocessableEntity},
		"in the future":      {`{"spent_at":"2026-10-13T19:05:01+07:00"}`, nil, http.StatusUnprocessableEntity},
		"form":               {`spent_at=x`, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		"cross-site":         {"", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		"cross-origin":       {"", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
	} {
		rec, got := f.confirm(id, c.body, c.hdr)
		if rec.Code != c.code {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, c.code)
		}
		if c.code == http.StatusUnprocessableEntity {
			if fields, _ := got["fields"].(map[string]any); fields["spent_at"] == nil {
				t.Errorf("%s: fields %v", name, got["fields"])
			}
		}
	}
	for path, code := range map[string]int{
		"00000000-0000-4000-8000-000000000000": http.StatusNotFound,
		"1":                                    http.StatusBadRequest,
	} {
		if rec, _ := f.confirm(path, "", nil); rec.Code != code {
			t.Errorf("%s: %d, want %d", path, rec.Code, code)
		}
	}
	f.status(id, "planned")
	f.wantAmounts([]string{cash}, "10000.00")
}

// TestConfirmEmptyChunkedBody: an empty body of unknown length is no body.
func TestConfirmEmptyChunkedBody(t *testing.T) {
	f := newConfirmFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	id := f.post("/api/transactions", duePlan(cash, dueAt, ""))
	req := httptest.NewRequest("POST", "/api/transactions/"+id+"/confirm", io.NopCloser(strings.NewReader("")))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	if req.ContentLength != -1 || rec.Code != http.StatusOK {
		t.Errorf("length %d: %d %s", req.ContentLength, rec.Code, rec.Body)
	}
}

func TestConfirmAccess(t *testing.T) {
	alice, st := newTestServerWithStore(t)
	cash := seedPayable(t, alice, "Cash", "THB")
	rec, got := do(t, alice, "POST", "/api/transactions", plannedExpense(cash, `,"status":"planned"`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	path := "/api/transactions/" + got["uid"].(string)
	router := (&Server{Store: st}).Router()
	other := otherUser(t, st).UID.String()
	bob := sessionAt(t, router, st, other, time.Now())
	for _, hdr := range []map[string]string{nil, ifMatch(`"1"`), ifMatch(`"9"`)} {
		if rec, _ := doH(t, bob, "POST", path+"/confirm", "", hdr); rec.Code != http.StatusNotFound {
			t.Errorf("another user: %d %s", rec.Code, rec.Body)
		}
	}
	for _, c := range []struct {
		scope, status string
		code          int
	}{
		{ScopeRead, "planned", http.StatusForbidden},
		{ScopeWrite, "posted", http.StatusOK},
	} {
		rec, tok := do(t, alice, "POST", "/api/tokens", `{"name":"`+c.scope+`","scopes":["`+c.scope+`"]}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("token: %d %s", rec.Code, rec.Body)
		}
		rec, b := doH(t, router, "POST", path+"/confirm", "", bearer(tok["token"].(string)))
		if rec.Code != c.code || (c.code == http.StatusForbidden && b["code"] != "insufficient_scope") {
			t.Errorf("%s token: %d %s", c.scope, rec.Code, rec.Body)
		}
		if _, b = do(t, alice, "GET", path, ""); b["status"] != c.status {
			t.Errorf("after %s token: %v", c.scope, b["status"])
		}
	}
}

// TestConfirmTransfer: a manual to_amount is kept, a market one is looked up
// again, and without a rate the transfer stays planned.
func TestConfirmTransfer(t *testing.T) {
	f := newConfirmFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	later := "2026-11-01T09:00:00+07:00"
	market := f.post("/api/transactions", transferBody(usd, cash, "10", "USD", later, `,"status":"planned"`))
	manual := f.post("/api/transactions", transferBody(usd, cash, "10", "USD", later, `,"status":"planned","to_amount":"300"`))
	f.down.Store(true)
	rec, got := f.confirm(market, "", nil)
	if rec.Code != http.StatusServiceUnavailable || got["code"] != "exchange_rate_unavailable" {
		t.Errorf("rate down: %d %s", rec.Code, rec.Body)
	}
	f.status(market, "planned")
	f.wantAmounts([]string{usd, cash}, "10000.00", "10000.00")

	f.wantPosted(manual, "", nil, "2026-10-13T19:00:00+07:00", 2)
	f.wantAmounts([]string{usd, cash}, "9990.00", "10300.00")

	base := f.client.BaseURL
	garbled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not JSON"))
	}))
	t.Cleanup(garbled.Close)
	f.client.BaseURL = garbled.URL
	if rec, _ := f.confirm(market, "", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("bad upstream: %d %s", rec.Code, rec.Body)
	}
	f.status(market, "planned")
	f.client.BaseURL = base
	f.down.Store(false)
	f.wantPosted(market, "", nil, "2026-10-13T19:00:00+07:00", 2)
	f.wantAmounts([]string{usd, cash}, "9980.00", "10635.00")
}

// TestConfirmDuringChange: the row changes between the confirm's read and its
// write (during the rate lookup).
func TestConfirmDuringChange(t *testing.T) {
	f := newConfirmFixture(t)
	cash := seedPayable(t, f.h, "Cash", "THB")
	usd := seedPayable(t, f.h, "Dollars", "USD")
	body := func(extra string) string { return transferBody(usd, cash, "10", "USD", dueAt, extra) }
	for _, c := range []struct {
		name, method, body string
		hdr                map[string]string
		code               int
		status, cashAfter  string
	}{
		{"edited", "PUT", body(`,"note":"new"`), nil, http.StatusConflict, "planned", "10000.00"},
		{"edited, with If-Match", "PUT", body(`,"note":"new"`), ifMatch(`"1"`), http.StatusConflict, "planned", "10000.00"},
		{"posted", "PUT", body(`,"status":"posted","to_amount":"300"`), ifMatch(`"1"`), http.StatusOK, "posted", "10300.00"},
		{"deleted", "DELETE", "", nil, http.StatusNotFound, "", "10000.00"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.t = t
			id := f.post("/api/transactions", body(`,"status":"planned"`))
			var once sync.Once
			var busy atomic.Bool
			f.onLookup = func() {
				if !busy.Swap(true) { // the PUT looks a rate up too
					once.Do(func() {
						if rec, _ := do(t, f.h, c.method, "/api/transactions/"+id, c.body); rec.Code >= 300 {
							t.Errorf("%s: %d %s", c.method, rec.Code, rec.Body)
						}
					})
				}
			}
			rec, got := f.confirm(id, "", c.hdr)
			f.onLookup = nil
			if rec.Code != c.code {
				t.Fatalf("confirm: %d %s, want %d", rec.Code, rec.Body, c.code)
			}
			if c.code == http.StatusOK && (got["status"] != "posted" || got["to_amount"] != "300.00") {
				t.Errorf("confirm: %v", got)
			}
			if c.status != "" {
				f.status(id, c.status)
			}
			f.wantAmounts([]string{cash}, c.cashAfter)
			do(t, f.h, "DELETE", "/api/transactions/"+id, "")
		})
	}
}

// TestConfirmAtOnce: two confirms, and a confirm against the job, have both
// read the planned transfer when they go on to write it.
func TestConfirmAtOnce(t *testing.T) {
	for _, against := range []string{"confirm", "job"} {
		t.Run(against, func(t *testing.T) {
			f := newConfirmFixture(t)
			cash := seedPayable(t, f.h, "Cash", "THB")
			usd := seedPayable(t, f.h, "Dollars", "USD")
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
			confirm := func() {
				rec, got := f.confirm(id, "", ifMatch(`"1"`))
				if rec.Code != http.StatusOK || got["status"] != "posted" || got["version"] != float64(2) {
					t.Errorf("confirm: %d %s", rec.Code, rec.Body)
				}
			}
			other := confirm
			if against == "job" {
				other = func() { f.job().RunOnce(context.Background()) }
			}
			var wg sync.WaitGroup
			wg.Go(confirm)
			wg.Go(other)
			wg.Wait()
			if waiting.Load() != 2 {
				t.Errorf("%d rate lookups, want 2", waiting.Load())
			}
			f.status(id, "posted")
			f.wantAmounts([]string{usd, cash}, "9990.00", "10335.00")
		})
	}
}
