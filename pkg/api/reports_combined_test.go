package api

import (
	"net/url"
	"strings"
	"testing"
)

// TestCombinedReports covers the combined section of the income & expense
// and assets & liabilities reports (issue #245), with the fake Frankfurter
// of fx_test.go (USD/THB 33.615, THB/USD 0.02975, VND unsupported).
func TestCombinedReports(t *testing.T) {
	fake, _ := fakeFrankfurter(t)
	h, _ := newFXServer(t, fake.URL)
	thb := seedPayable(t, h, "Baht", "THB") // 10000.00 each
	usd := seedPayable(t, h, "Dollars", "USD")
	food := mkCat(t, h, "Food", "expense")["uid"].(string)
	mustTx(t, h, `{"type":"expense","amount":"100","currency":"THB","balance_uid":"`+thb+`","category_uid":"`+food+`","spent_at":"2026-10-05T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"10","currency":"USD","balance_uid":"`+usd+`","category_uid":"`+food+`","spent_at":"2026-10-06T12:00:00+07:00"}`)

	// Income & expenses in THB, at the rate of the to date (a Saturday:
	// Friday's rate).
	q := url.Values{"from": {"2026-10-01"}, "to": {"2026-10-10"}, "tz": {"Asia/Bangkok"}, "currency": {"thb"}}
	rec, body := do(t, h, "GET", "/api/reports/income-expense?"+q.Encode(), "")
	if rec.Code != 200 {
		t.Fatalf("income-expense: %d %v", rec.Code, body)
	}
	if n := len(body["currencies"].([]any)); n != 2 {
		t.Errorf("per-currency sections: %d", n)
	}
	comb, _ := body["combined"].(map[string]any)
	if comb == nil || comb["currency"] != "THB" || comb["expense"] != "436.15" || comb["expense_count"].(float64) != 2 {
		t.Fatalf("combined: %v", body["combined"])
	}
	cats := comb["expense_by_category"].([]any)
	if len(cats) != 1 || cats[0].(map[string]any)["amount"] != "436.15" || cats[0].(map[string]any)["category_name"] != "Food" {
		t.Errorf("combined categories: %v", cats)
	}
	conv := body["conversion"].(map[string]any)
	rates := conv["rates"].([]any)
	if conv["currency"] != "THB" || conv["error"] != nil || len(rates) != 1 {
		t.Fatalf("conversion: %v", conv)
	}
	if r := rates[0].(map[string]any); r["from"] != "USD" || r["to"] != "THB" || r["rate"] != "33.615" || r["date"] != "2026-10-09" {
		t.Errorf("rate: %v", r)
	}

	// Assets & liabilities in the default base currency (USD), latest rates.
	rec, body = do(t, h, "GET", "/api/reports/assets-liabilities", "")
	if rec.Code != 200 {
		t.Fatalf("assets-liabilities: %d %v", rec.Code, body)
	}
	comb, _ = body["combined"].(map[string]any)
	// 9900 THB * 0.02975 = 294.525 -> 294.53; + 9990.00 USD.
	if comb == nil || comb["currency"] != "USD" || comb["assets"] != "10284.53" || comb["net"] != "10284.53" {
		t.Fatalf("combined: %v", body["combined"])
	}
	accts := comb["accounts"].([]any)
	if len(accts) != 2 {
		t.Fatalf("accounts: %v", accts)
	}
	baht := accts[1].(map[string]any)
	if baht["name"] != "Baht" || baht["amount"] != "294.53" || baht["original_currency"] != "THB" || baht["original_amount"] != "9900.00" {
		t.Errorf("converted account: %v", baht)
	}
	if dollars := accts[0].(map[string]any); dollars["original_currency"] != nil || dollars["original_amount"] != nil {
		t.Errorf("same-currency account: %v", dollars)
	}
	// The per-currency sections are unchanged.
	if curs := body["currencies"].([]any); len(curs) != 2 || curs[0].(map[string]any)["assets"] != "9900.00" {
		t.Errorf("per-currency: %v", curs)
	}

	// The base currency preference is the default target.
	rec, me := do(t, h, "GET", "/api/auth/me", "")
	if rec.Code != 200 {
		t.Fatalf("me: %d %v", rec.Code, me)
	}
	uidv, _ := me["uid"].(string)
	if uidv == "" {
		if u, ok := me["user"].(map[string]any); ok {
			uidv, _ = u["uid"].(string)
		}
	}
	if rec, b := do(t, h, "PUT", "/api/users/"+uidv+"/preferences", `{"base_currency":"THB"}`); rec.Code != 200 {
		t.Fatalf("set base currency: %d %v", rec.Code, b)
	}
	_, body = do(t, h, "GET", "/api/reports/assets-liabilities", "")
	if comb, _ := body["combined"].(map[string]any); comb == nil || comb["currency"] != "THB" || comb["assets"] != "345713.85" {
		t.Errorf("combined in base currency: %v", body["combined"])
	}

	// A currency without a rate: no combined section, and the reason.
	seedPayable(t, h, "Dong", "VND")
	_, body = do(t, h, "GET", "/api/reports/assets-liabilities", "")
	conv = body["conversion"].(map[string]any)
	if body["combined"] != nil || conv["error"] == nil || !strings.Contains(conv["error"].(string), "VND") {
		t.Errorf("missing rate: combined %v, conversion %v", body["combined"], conv)
	}
	if n := len(body["currencies"].([]any)); n != 3 {
		t.Errorf("per-currency sections with a missing rate: %d", n)
	}

	// An unknown currency is a 400.
	if rec, b := do(t, h, "GET", "/api/reports/assets-liabilities?currency=XYZ", ""); rec.Code != 400 || b["fields"].(map[string]any)["currency"] == nil {
		t.Errorf("bad currency: %d %v", rec.Code, b)
	}
	if rec, _ := do(t, h, "GET", "/api/reports/income-expense?currency=nope", ""); rec.Code != 400 {
		t.Errorf("bad currency (income-expense): %d", rec.Code)
	}
}

// TestCombinedReportsEmpty: no data, no combined section or conversion.
func TestCombinedReportsEmpty(t *testing.T) {
	h := newTestServer(t)
	for _, p := range []string{"/api/reports/income-expense", "/api/reports/assets-liabilities"} {
		rec, body := do(t, h, "GET", p, "")
		if rec.Code != 200 || body["combined"] != nil || body["conversion"] != nil {
			t.Errorf("%s: %d %v", p, rec.Code, body)
		}
	}
}
