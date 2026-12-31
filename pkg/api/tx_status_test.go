package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/store/storetest"

	"github.com/gin-gonic/gin"
)

// TestTransactionStatusInResponses: every response with a transaction says
// that it is posted, whatever its date (issue #394).
func TestTransactionStatusInResponses(t *testing.T) {
	h := newTestServer(t)
	bal := seedPayable(t, h, "Cash", "THB")
	check := func(what string, e any) {
		t.Helper()
		m, _ := e.(map[string]any)
		if m["status"] != "posted" || m["auto_post"] != false || m["adjusts_balances"] != true {
			t.Errorf("%s: status %v, auto_post %v, adjusts_balances %v; want posted, false, true", what, m["status"], m["auto_post"], m["adjusts_balances"])
		}
	}
	body := `{"amount":"10","currency":"THB","balance_uid":"` + bal + `","spent_at":"2999-01-01T09:00:00+07:00"}`

	rec, created := do(t, h, "POST", "/api/transactions", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	check("create", created)
	path := "/api/transactions/" + created["uid"].(string)
	_, got := do(t, h, "GET", path, "")
	check("get", got)

	rec, got = putMerged(t, h, path, `{"note":"edited"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("replace: %d %s", rec.Code, rec.Body)
	}
	check("replace", got)

	rec, got = do(t, h, "POST", "/api/transactions/bulk", bulkBody("", bulkExpense(bal, "5", "ref-1")))
	if rec.Code != http.StatusCreated {
		t.Fatalf("bulk: %d %s", rec.Code, rec.Body)
	}
	check("bulk", results(t, got)[0]["transaction"])

	savings := seedPayable(t, h, "Savings", "THB")
	rec, got = do(t, h, "POST", "/api/transactions", `{"type":"transfer","amount":"10","currency":"THB","balance_uid":"`+bal+`","to_balance_uid":"`+savings+`","spent_at":"2026-10-06T21:06:00+08:00"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("transfer: %d %s", rec.Code, rec.Body)
	}
	check("transfer", got)

	_, got = do(t, h, "GET", "/api/transactions", "")
	items := got["transactions"].([]any)
	if len(items) != 5 { // the three above and two beginning balances
		t.Fatalf("list has %d transactions, want 5", len(items))
	}
	for _, e := range items {
		check("list", e)
	}
}

// plannedExpense is a POST body for a 10 THB expense from bal; extra adds fields.
func plannedExpense(bal, extra string) string {
	return `{"type":"expense","amount":"10","currency":"THB","balance_uid":"` + bal + `","spent_at":"2999-01-01T09:00:00+07:00"` + extra + `}`
}

// wantState checks the status fields of the transaction e.
func wantState(t *testing.T, what string, e map[string]any, status string, autoPost bool) {
	t.Helper()
	if e["status"] != status || e["auto_post"] != autoPost || e["adjusts_balances"] != (status == "posted") {
		t.Errorf("%s: status %v, auto_post %v, adjusts_balances %v; want %s, %v, %v",
			what, e["status"], e["auto_post"], e["adjusts_balances"], status, autoPost, status == "posted")
	}
}

// TestTransactionStatusOnWrite: POST and PUT set status and auto_post, their
// defaults when omitted, and only a posted transaction moves money (issue
// #399).
func TestTransactionStatusOnWrite(t *testing.T) {
	h := newTestServer(t)
	bal := seedPayable(t, h, "Cash", "THB")
	create := func(extra, status string, autoPost bool) string {
		t.Helper()
		rec, got := do(t, h, "POST", "/api/transactions", plannedExpense(bal, extra))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", extra, rec.Code, rec.Body)
		}
		wantState(t, "create "+extra, got, status, autoPost)
		return "/api/transactions/" + got["uid"].(string)
	}
	put := func(path, changes, status string, autoPost bool, balance string) {
		t.Helper()
		rec, got := putMerged(t, h, path, changes)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", changes, rec.Code, rec.Body)
		}
		wantState(t, "PUT "+changes, got, status, autoPost)
		if b := balanceOf(t, h, bal); b != balance {
			t.Errorf("after PUT %s: balance %s, want %s", changes, b, balance)
		}
	}

	t.Run("status", func(t *testing.T) {
		create(``, "posted", false)
		create(`,"status":"posted","auto_post":true`, "posted", false)
		path := create(`,"status":"planned"`, "planned", true)
		if b := balanceOf(t, h, bal); b != "9980.00" {
			t.Fatalf("balance %s, want 9980.00", b)
		}
		// fullBody sends neither field, like a client that doesn't know them.
		put(path, `{"note":"edited"}`, "planned", true, "9980.00")
		put(path, `{"status":"planned"}`, "planned", true, "9980.00")
		put(path, `{"status":"posted"}`, "posted", false, "9970.00")
		put(path, `{"note":"again","auto_post":true}`, "posted", false, "9970.00")
		put(path, `{"status":"planned"}`, "planned", true, "9980.00")
		put(path, `{"status":"posted"}`, "posted", false, "9970.00")
		put(path, `{"status":"planned","auto_post":false}`, "planned", false, "9980.00")
	})

	t.Run("auto_post", func(t *testing.T) {
		path := create(`,"status":"planned","auto_post":false`, "planned", false)
		before := balanceOf(t, h, bal)
		put(path, `{"note":"edited"}`, "planned", false, before)
		put(path, `{"status":"planned"}`, "planned", false, before)
		put(path, `{"auto_post":true}`, "planned", true, before)
		put(path, `{"auto_post":false}`, "planned", false, before)
	})

	t.Run("stale version", func(t *testing.T) {
		path := create(`,"status":"planned"`, "planned", true)
		before := balanceOf(t, h, bal)
		put(path, `{"note":"edited"}`, "planned", true, before)
		rec, _ := putMergedH(t, h, path, `{"status":"posted"}`, map[string]string{"If-Match": `"1"`})
		if rec.Code != http.StatusConflict || balanceOf(t, h, bal) != before {
			t.Errorf("stale PUT: %d %s, balance %s", rec.Code, rec.Body, balanceOf(t, h, bal))
		}
	})

	t.Run("unknown status", func(t *testing.T) {
		rec, got := do(t, h, "POST", "/api/transactions", plannedExpense(bal, `,"status":"later"`))
		fields, _ := got["fields"].(map[string]any)
		if rec.Code != http.StatusUnprocessableEntity || fields["status"] == nil {
			t.Errorf("%d %s, want 422 on status", rec.Code, rec.Body)
		}
	})
}

// TestServerRecordedStatus: a beginning balance and a balance adjustment
// can't be planned, and a PUT sending back their status fields works.
func TestServerRecordedStatus(t *testing.T) {
	h := newTestServer(t)
	bal := seedPayable(t, h, "Cash", "THB")
	rec, _ := do(t, h, "PUT", "/api/balances/"+bal, `{"name":"Cash","type":"payment_account","currency":"THB","balance":"9000"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("adjust: %d %s", rec.Code, rec.Body)
	}
	for _, typ := range []string{"beginning_balance", "balance_adjustment"} {
		t.Run(typ, func(t *testing.T) {
			_, list := do(t, h, "GET", "/api/transactions?type="+typ, "")
			path := "/api/transactions/" + list["transactions"].([]any)[0].(map[string]any)["uid"].(string)
			rec, got := putMerged(t, h, path, `{"status":"planned"}`)
			fields, _ := got["fields"].(map[string]any)
			want := "cannot be planned for a " + strings.ReplaceAll(typ, "_", " ")
			if rec.Code != http.StatusUnprocessableEntity || fields["status"] != want {
				t.Errorf("planned: %d %s, want 422 with status %q", rec.Code, rec.Body, want)
			}
			rec, got = putMerged(t, h, path, `{"status":"posted","auto_post":false}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("round trip: %d %s", rec.Code, rec.Body)
			}
			wantState(t, "round trip", got, "posted", false)
			if b := balanceOf(t, h, bal); b != "9000.00" {
				t.Errorf("balance %s, want 9000.00", b)
			}
		})
	}
}

// TestListTransactionsByStatus: the list returns posted transactions unless
// asked for others, with the other filters and a cursor.
func TestListTransactionsByStatus(t *testing.T) {
	h := newTestServer(t)
	bal := seedPayable(t, h, "Cash", "THB")
	for _, extra := range []string{`,"note":"alpha"`, `,"note":"bravo","status":"planned"`, `,"note":"delta","status":"planned"`} {
		mustTx(t, h, plannedExpense(bal, extra))
	}
	notes := func(query string) (out string) {
		t.Helper()
		cursor := ""
		for range 5 {
			rec, body := do(t, h, "GET", "/api/transactions?type=expense&limit=1&"+query+cursor, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", query, rec.Code, rec.Body)
			}
			for _, e := range body["transactions"].([]any) {
				out += e.(map[string]any)["note"].(string)[:1]
			}
			next, _ := body["next_cursor"].(string)
			if next == "" {
				break
			}
			cursor = "&cursor=" + next
		}
		return out
	}
	for query, want := range map[string]string{"": "a", "status=posted": "a", "status=planned": "db", "status=all": "dba", "status=planned&q=bravo": "b"} {
		if got := notes(query); got != want {
			t.Errorf("%q: %q, want %q", query, got, want)
		}
	}
	rec, body := do(t, h, "GET", "/api/transactions?status=later", "")
	fields, _ := body["fields"].(map[string]any)
	if rec.Code != http.StatusBadRequest || fields["status"] == nil {
		t.Errorf("bad status: %d %s, want 400 on status", rec.Code, rec.Body)
	}
}

// TestBulkPlanned: one batch can mix planned and posted items, and a dry run
// shows the same without writing.
func TestBulkPlanned(t *testing.T) {
	h := newTestServer(t)
	bal := seedPayable(t, h, "Cash", "THB")
	items := []string{plannedExpense(bal, ``), plannedExpense(bal, `,"status":"planned"`), plannedExpense(bal, `,"status":"planned","auto_post":false`)}
	for _, c := range []struct {
		opts, balance string
		code, planned int
	}{
		{`"dry_run":true`, "10000.00", http.StatusOK, 0},
		{``, "9990.00", http.StatusCreated, 2},
	} {
		rec, got := do(t, h, "POST", "/api/transactions/bulk", bulkBody(c.opts, items...))
		if rec.Code != c.code {
			t.Fatalf("bulk %s: %d %s", c.opts, rec.Code, rec.Body)
		}
		res := results(t, got)
		wantState(t, "item 0", res[0]["transaction"].(map[string]any), "posted", false)
		wantState(t, "item 1", res[1]["transaction"].(map[string]any), "planned", true)
		wantState(t, "item 2", res[2]["transaction"].(map[string]any), "planned", false)
		if b := balanceOf(t, h, bal); b != c.balance {
			t.Errorf("bulk %s: balance %s, want %s", c.opts, b, c.balance)
		}
		_, list := do(t, h, "GET", "/api/transactions?status=planned", "")
		if n := int(list["count"].(float64)); n != c.planned {
			t.Errorf("bulk %s: %d planned, want %d", c.opts, n, c.planned)
		}
	}
}

// TestPlannedIsPerUser: another user's planned transaction is not listed and
// can't be read or posted.
func TestPlannedIsPerUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	st := storetest.Open(t)
	router := (&Server{Store: st, Static: fstest.MapFS{"index.html": {Data: []byte("x")}}}).Router()
	alice := asUser(t, router, st, "alice")
	bob := asUser(t, router, st, "bob")
	bal := seedPayable(t, alice, "Cash", "THB")
	rec, got := do(t, alice, "POST", "/api/transactions", plannedExpense(bal, `,"status":"planned"`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	path := "/api/transactions/" + got["uid"].(string)
	_, list := do(t, bob, "GET", "/api/transactions?status=all", "")
	if list["count"].(float64) != 0 {
		t.Errorf("bob list: %v", list)
	}
	for _, m := range []struct{ method, body string }{{"GET", ""}, {"PUT", plannedExpense(bal, `,"status":"posted","version":1`)}} {
		if rec, _ := do(t, bob, m.method, path, m.body); rec.Code != http.StatusNotFound {
			t.Errorf("bob %s: %d, want 404", m.method, rec.Code)
		}
	}
	if b := balanceOf(t, alice, bal); b != "10000.00" {
		t.Errorf("alice balance %s", b)
	}
}

// TestPostPlannedTransfer: posting a planned cross-currency transfer looks a
// market rate up again, keeps a manual to_amount, and leaves it planned when
// there is no rate.
func TestPostPlannedTransfer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var rate, down atomic.Int32
	rate.Store(30)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() != 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		date := strings.TrimPrefix(r.URL.Path, "/")
		if date == "latest" {
			date = "2026-10-13"
		}
		fmt.Fprintf(w, `{"date":%q,"rates":{"THB":%d}}`, date, rate.Load())
	}))
	t.Cleanup(fake.Close)
	st := storetest.Open(t)
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	// No cache: every lookup asks the fake.
	client := &fx.Client{BaseURL: fake.URL, HTTP: fake.Client(), Clock: func() time.Time { return now }}
	h := loggedIn(t, (&Server{Store: st, Static: fstest.MapFS{"index.html": {}}, FX: client}).Router(), st)
	usd := seedPayable(t, h, "Dollars", "USD")
	thb := seedPayable(t, h, "Baht", "THB")

	const at = "2026-11-01T09:00:00+07:00"
	create := func(extra string) string {
		t.Helper()
		rate.Store(30)
		rec, got := do(t, h, "POST", "/api/transactions", transferBody(usd, thb, "100", "USD", at, `,"status":"planned"`+extra))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", rec.Code, rec.Body)
		}
		rate.Store(31)
		return "/api/transactions/" + got["uid"].(string)
	}
	put := func(path, changes, toAmount, source string) {
		t.Helper()
		rec, got := putMerged(t, h, path, changes)
		if rec.Code != http.StatusOK || got["to_amount"] != toAmount || got["rate_source"] != source {
			t.Errorf("PUT %s: %d %s; want to_amount %s from %s", changes, rec.Code, rec.Body, toAmount, source)
		}
	}
	remove := func(path string) {
		t.Helper()
		if rec, _ := do(t, h, "DELETE", path, ""); rec.Code != http.StatusNoContent {
			t.Fatalf("delete: %d %s", rec.Code, rec.Body)
		}
	}
	balances := func(what, from, to string) {
		t.Helper()
		if f, g := balanceOf(t, h, usd), balanceOf(t, h, thb); f != from || g != to {
			t.Errorf("%s: balances %s, %s; want %s, %s", what, f, g, from, to)
		}
	}

	t.Run("market rate", func(t *testing.T) {
		path := create("")
		// Staying planned keeps the estimate, also when it is sent back.
		put(path, `{"note":"edited"}`, "3000.00", "frankfurter")
		put(path, `{"to_amount":"3000"}`, "3000.00", "frankfurter")
		balances("planned", "10000.00", "10000.00")
		put(path, `{"status":"posted"}`, "3100.00", "frankfurter")
		balances("posted", "9900.00", "13100.00")
		remove(path)
	})

	t.Run("estimate sent back when posting", func(t *testing.T) {
		path := create("")
		put(path, `{"status":"posted","to_amount":"3000.00"}`, "3100.00", "frankfurter")
		remove(path)
	})

	t.Run("manual to_amount", func(t *testing.T) {
		path := create(`,"to_amount":"2999"`)
		put(path, `{"status":"posted","spent_at":"2026-10-12T09:00:00+07:00"}`, "2999.00", "manual")
		balances("posted", "9900.00", "12999.00")
		remove(path)
	})

	t.Run("manual to_amount given when posting", func(t *testing.T) {
		path := create("")
		put(path, `{"status":"posted","to_amount":"3050"}`, "3050.00", "manual")
		remove(path)
	})

	t.Run("no rate", func(t *testing.T) {
		path := create("")
		down.Store(1)
		defer down.Store(0)
		rec, _ := putMerged(t, h, path, `{"status":"posted"}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("PUT: %d %s, want 503", rec.Code, rec.Body)
		}
		_, got := do(t, h, "GET", path, "")
		wantState(t, "after outage", got, "planned", true)
		if got["to_amount"] != "3000.00" || got["version"] != float64(1) {
			t.Errorf("after outage: %v", got)
		}
		balances("after outage", "10000.00", "10000.00")
	})
}
