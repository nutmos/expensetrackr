package api

import (
	"net/http"
	"net/url"
	"testing"
)

// TestSplitTransactionsAPI covers split expenses and income: create with
// and without amount, validation, the response shape, PUT replacing and
// clearing splits, the category filter, search, the income & expense
// report, the balance statement, category deletion and bulk import.
func TestSplitTransactionsAPI(t *testing.T) {
	h := newTestServer(t)
	wallet := seedBal(t, h, "Wallet", "payment_account")
	cat := func(name, typ string) string {
		t.Helper()
		_, c := do(t, h, http.MethodPost, "/api/categories", `{"name":"`+name+`","type":"`+typ+`"}`)
		uid, _ := c["uid"].(string)
		if uid == "" {
			t.Fatalf("category %s not created: %v", name, c)
		}
		return uid
	}
	food, home, salary := cat("Groceries", "expense"), cat("Household", "expense"), cat("Salary", "income")
	body := func(extra string) string {
		return `{"type":"expense","currency":"THB","balance_uid":"` + wallet + `","spent_at":"2026-10-07T10:00:00+08:00"` + extra + `}`
	}
	splits := `,"splits":[{"amount":"120.5","category_uid":"` + food + `","note":"veg"},{"amount":30,"category_uid":"` + home + `"}]`
	walletBalance := func() any {
		_, b := do(t, h, http.MethodGet, "/api/balances/"+wallet, "")
		return b["balance"]
	}

	// Amount omitted: it is the sum of the splits.
	rec, r := do(t, h, http.MethodPost, "/api/transactions", body(splits))
	if rec.Code != http.StatusCreated || r["amount"] != "150.50" || r["category_uid"] != nil {
		t.Fatalf("create: %d %v", rec.Code, r)
	}
	sp, _ := r["splits"].([]any)
	if len(sp) != 2 {
		t.Fatalf("splits = %v", r["splits"])
	}
	s0, s1 := sp[0].(map[string]any), sp[1].(map[string]any)
	if s0["amount"] != "120.50" || s0["amount_minor"] != 12050.0 || s0["category_uid"] != food || s0["note"] != "veg" ||
		s1["amount"] != "30.00" || s1["category_uid"] != home || s1["note"] != "" {
		t.Errorf("splits = %v", sp)
	}
	if walletBalance() != "-150.50" {
		t.Errorf("wallet = %v, want -150.50", walletBalance())
	}
	uid := r["uid"].(string)
	if _, g := do(t, h, http.MethodGet, "/api/transactions/"+uid, ""); len(g["splits"].([]any)) != 2 {
		t.Errorf("get: %v", g)
	}

	// A plain transaction has splits null.
	_, plain := do(t, h, http.MethodPost, "/api/transactions", body(`,"amount":"10","category_uid":"`+home+`"`))
	if v, ok := plain["splits"]; !ok || v != nil {
		t.Errorf("plain splits = %v (present %v)", v, ok)
	}

	// Amount sent: it must equal the sum.
	if rec, b := do(t, h, http.MethodPost, "/api/transactions", body(`,"amount":"150.50"`+splits)); rec.Code != http.StatusCreated {
		t.Errorf("create with matching amount: %d %v", rec.Code, b)
	}

	cases := []struct{ name, body, field string }{
		{"amount mismatch", body(`,"amount":"150"` + splits), "amount"},
		{"category with splits", body(`,"category_uid":"` + food + `"` + splits), "category_uid"},
		{"one split", body(`,"splits":[{"amount":"1","category_uid":"` + food + `"}]`), "splits"},
		{"zero amount", body(`,"splits":[{"amount":"0","category_uid":"` + food + `"},{"amount":"1","category_uid":"` + food + `"}]`), "splits[0].amount"},
		{"too many digits", body(`,"splits":[{"amount":"1.234","category_uid":"` + food + `"},{"amount":"1","category_uid":"` + food + `"}]`), "splits[0].amount"},
		{"missing category", body(`,"splits":[{"amount":"1","category_uid":"` + food + `"},{"amount":"1"}]`), "splits[1].category_uid"},
		{"unknown category", body(`,"splits":[{"amount":"1","category_uid":"` + food + `"},{"amount":"1","category_uid":"00000000-0000-4000-8000-000000000000"}]`), "splits[1].category_uid"},
		{"income category on expense", body(`,"splits":[{"amount":"1","category_uid":"` + food + `"},{"amount":"1","category_uid":"` + salary + `"}]`), "splits[1].category_uid"},
		{"transfer", `{"type":"transfer","currency":"THB","amount":"2","balance_uid":"` + wallet + `","to_balance_uid":"` + seedBal(t, h, "Savings", "payment_account") + `","spent_at":"2026-10-07T10:00:00+08:00"` + splits + `}`, "splits"},
	}
	for _, c := range cases {
		rec, b := do(t, h, http.MethodPost, "/api/transactions", c.body)
		f, _ := b["fields"].(map[string]any)
		if rec.Code != http.StatusUnprocessableEntity || f[c.field] == nil {
			t.Errorf("%s: %d %v", c.name, rec.Code, b)
		}
	}

	// Income can be split too, with income categories.
	bonus := cat("Bonus", "income")
	rec, inc := do(t, h, http.MethodPost, "/api/transactions", `{"type":"income","currency":"THB","balance_uid":"`+wallet+`","spent_at":"2026-10-08T10:00:00+08:00","splits":[{"amount":"1000","category_uid":"`+salary+`"},{"amount":"200","category_uid":"`+bonus+`"}]}`)
	if rec.Code != http.StatusCreated || inc["amount"] != "1200.00" {
		t.Fatalf("income: %d %v", rec.Code, inc)
	}

	// The category filter finds a split transaction by any split's category.
	list := func(q string) []any {
		t.Helper()
		_, b := do(t, h, http.MethodGet, "/api/transactions?"+q, "")
		items, _ := b["transactions"].([]any)
		return items
	}
	if n := len(list("category_uid=" + food)); n != 2 {
		t.Errorf("category filter %s: %d rows, want 2", food, n)
	}
	if n := len(list("category_uid=" + home)); n != 3 { // two split, one plain
		t.Errorf("category filter %s: %d rows, want 3", home, n)
	}
	// Search matches split notes, split category names and split amounts.
	if n := len(list("q=veg")); n != 2 {
		t.Errorf("search note: %d rows, want 2", n)
	}
	if n := len(list("q=bonus")); n != 1 {
		t.Errorf("search category name: %d rows, want 1", n)
	}
	if n := len(list("q=120.50")); n != 2 {
		t.Errorf("search split amount: %d rows, want 2", n)
	}

	// The report counts each split under its own category.
	_, rep := do(t, h, http.MethodGet, "/api/reports/income-expense", "")
	thb := rep["currencies"].([]any)[0].(map[string]any)
	if thb["expense"] != "311.00" || thb["expense_count"] != 3.0 || thb["income"] != "1200.00" || thb["income_count"] != 1.0 {
		t.Errorf("report totals: %v", thb)
	}
	byCat := map[string]map[string]any{}
	for _, side := range []string{"expense_by_category", "income_by_category"} {
		for _, c := range thb[side].([]any) {
			m := c.(map[string]any)
			byCat[m["category_name"].(string)] = m
		}
	}
	for name, want := range map[string][2]any{"Groceries": {"241.00", 2.0}, "Household": {"70.00", 3.0}, "Salary": {"1000.00", 1.0}, "Bonus": {"200.00", 1.0}} {
		if c := byCat[name]; c == nil || c["amount"] != want[0] || c["count"] != want[1] {
			t.Errorf("report %s = %v, want %v", name, c, want)
		}
	}

	// The balance statement names the split categories.
	_, st := do(t, h, http.MethodGet, "/api/reports/balance-transactions?"+url.Values{"balance_uid": {wallet}}.Encode(), "")
	found := false
	for _, e := range st["transactions"].([]any) {
		m := e.(map[string]any)
		if m["uid"] == uid {
			found = true
			if m["category_uid"] != nil || m["category_name"] != "Groceries, Household" {
				t.Errorf("statement entry: %v", m)
			}
		}
	}
	if !found {
		t.Error("split transaction missing from the statement")
	}

	// A category used only by a split cannot be deleted.
	if rec, b := do(t, h, http.MethodDelete, "/api/categories/"+bonus, ""); rec.Code != http.StatusConflict {
		t.Errorf("delete split category: %d %v", rec.Code, b)
	}

	// PUT replaces the splits; a response can be sent back (amount_minor is ignored).
	rec, p := do(t, h, http.MethodPut, "/api/transactions/"+uid, body(`,"version":1,"splits":[{"amount":"100","amount_minor":10000,"category_uid":"`+food+`"},{"amount":"10","category_uid":"`+home+`"},{"amount":"5","category_uid":"`+home+`"}]`))
	if rec.Code != http.StatusOK || p["amount"] != "115.00" || len(p["splits"].([]any)) != 3 {
		t.Fatalf("put splits: %d %v", rec.Code, p)
	}
	// Omitting splits makes it a plain transaction (category required again).
	if rec, b := do(t, h, http.MethodPut, "/api/transactions/"+uid, body(`,"version":2,"amount":"115","category_uid":null`)); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("put without splits or category: %d %v", rec.Code, b)
	}
	rec, p = do(t, h, http.MethodPut, "/api/transactions/"+uid, body(`,"version":2,"amount":"115","category_uid":"`+food+`"`))
	if rec.Code != http.StatusOK || p["splits"] != nil || p["category_uid"] != food {
		t.Errorf("put without splits: %d %v", rec.Code, p)
	}

	// Bulk import carries splits.
	rec, b := do(t, h, http.MethodPost, "/api/transactions/bulk", bulkBody("", body(splits)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("bulk: %d %s", rec.Code, rec.Body)
	}
	res := b["results"].([]any)[0].(map[string]any)["transaction"].(map[string]any)
	if res["amount"] != "150.50" || len(res["splits"].([]any)) != 2 {
		t.Errorf("bulk result: %v", res)
	}
}
