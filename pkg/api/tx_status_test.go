package api

import (
	"net/http"
	"testing"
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

// TestTransactionStatusNotAccepted: requests cannot set the status yet, so
// a client asking for a planned transaction gets an error instead of a
// posted one.
func TestTransactionStatusNotAccepted(t *testing.T) {
	h := newTestServer(t)
	bal := seedPayable(t, h, "Cash", "THB")
	rec, created := do(t, h, "POST", "/api/transactions", `{"amount":"10","currency":"THB","balance_uid":"`+bal+`","spent_at":"2026-10-06T21:06:00+08:00"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	path := "/api/transactions/" + created["uid"].(string)
	for _, field := range []string{`"status":"planned"`, `"auto_post":true`} {
		t.Run(field, func(t *testing.T) {
			rec, _ := do(t, h, "POST", "/api/transactions", `{"amount":"10","currency":"THB","balance_uid":"`+bal+`","spent_at":"2026-10-06T21:06:00+08:00",`+field+`}`)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("POST: %d %s, want 400", rec.Code, rec.Body)
			}
			rec, _ = putMerged(t, h, path, "{"+field+"}")
			if rec.Code != http.StatusBadRequest {
				t.Errorf("PUT: %d %s, want 400", rec.Code, rec.Body)
			}
		})
	}
}
