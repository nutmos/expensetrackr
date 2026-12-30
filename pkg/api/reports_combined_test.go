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

	// Income & expenses in THB, each day at its own rate (10 USD spent on
	// Tuesday 2026-10-06).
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
	if conv["currency"] != "THB" || conv["method"] != "daily" || conv["error"] != nil || len(rates) != 1 {
		t.Fatalf("conversion: %v", conv)
	}
	if r := rates[0].(map[string]any); r["from"] != "USD" || r["to"] != "THB" || r["rate"] != "33.615" || r["date"] != "2026-10-06" || r["source"] != "frankfurter" {
		t.Errorf("rate: %v", r)
	}

	// Assets & liabilities in the base currency, which the first balance
	// set (THB, issue #277), at the latest rates.
	_, body = do(t, h, "GET", "/api/reports/assets-liabilities", "")
	if comb, _ := body["combined"].(map[string]any); comb == nil || comb["currency"] != "THB" || comb["assets"] != "345713.85" {
		t.Errorf("combined in the first balance's currency: %v", body["combined"])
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
	if rec, b := do(t, h, "PUT", "/api/users/"+uidv+"/preferences", `{"base_currency":"USD"}`); rec.Code != 200 {
		t.Fatalf("set base currency: %d %v", rec.Code, b)
	}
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

// TestNonECBCurrency: a currency Frankfurter has no rate for (VND) is
// converted with the currency-api fallback, in transfers and reports.
func TestNonECBCurrency(t *testing.T) {
	ff, _ := fakeFrankfurter(t)
	ca, caHits := fakeCurrencyAPI(t)
	h, _ := newFXServerWithFallback(t, ff.URL, ca.URL+"/pkg")
	thb := seedPayable(t, h, "Baht", "THB")
	vnd := seedPayable(t, h, "Dong", "VND")

	// Rate preview.
	rec, b := do(t, h, "GET", "/api/exchange-rates?from=VND&to=THB&date=2026-10-06", "")
	if rec.Code != 200 || b["rate"] != "0.0013" || b["source"] != "currency_api" || b["date"] != "2026-10-06" {
		t.Fatalf("rate: %d %v", rec.Code, b)
	}
	// A transfer converted at the fallback rate: 1,000,000 VND = 1,300 THB.
	rec, b = do(t, h, "POST", "/api/transactions", transferBody(vnd, thb, "1000000", "VND", "2026-10-07T09:00:00+07:00", ""))
	if rec.Code != 201 || b["to_amount"] != "1300.00" || b["rate_source"] != "currency_api" || b["rate_date"] != "2026-10-07" {
		t.Fatalf("transfer: %d %v", rec.Code, b)
	}
	// The income & expense report converts VND at each day's rate.
	food := mkCat(t, h, "Food", "expense")["uid"].(string)
	mustTx(t, h, `{"type":"expense","amount":"100000","currency":"VND","balance_uid":"`+vnd+`","category_uid":"`+food+`","spent_at":"2026-10-05T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"200000","currency":"VND","balance_uid":"`+vnd+`","category_uid":"`+food+`","spent_at":"2026-10-06T12:00:00+07:00"}`)
	rec, body := do(t, h, "GET", "/api/reports/income-expense?from=2026-10-01&to=2026-10-31&tz=Asia/Bangkok&currency=THB", "")
	if rec.Code != 200 {
		t.Fatalf("income-expense: %d %v", rec.Code, body)
	}
	comb, _ := body["combined"].(map[string]any)
	if comb == nil || comb["expense"] != "390.00" {
		t.Fatalf("combined: %v (conversion %v)", body["combined"], body["conversion"])
	}
	rates := body["conversion"].(map[string]any)["rates"].([]any)
	if len(rates) != 2 || rates[0].(map[string]any)["date"] != "2026-10-05" || rates[1].(map[string]any)["date"] != "2026-10-06" ||
		rates[0].(map[string]any)["source"] != "currency_api" {
		t.Errorf("rates: %v", rates)
	}
	// Cached: the same report asks the fallback nothing more.
	before := caHits.Load()
	do(t, h, "GET", "/api/reports/income-expense?from=2026-10-01&to=2026-10-31&tz=Asia/Bangkok&currency=THB", "")
	if caHits.Load() != before {
		t.Errorf("fallback hits %d -> %d on a cached report", before, caHits.Load())
	}
	// Assets & liabilities at the latest fallback rate: 11300.00 THB, and
	// 10,000 - 1,000,000 - 300,000 = -1,290,000 VND = -1677.00 THB.
	rec, body = do(t, h, "GET", "/api/reports/assets-liabilities?currency=THB", "")
	if comb, _ := body["combined"].(map[string]any); rec.Code != 200 || comb == nil || comb["assets"] != "9623.00" {
		t.Errorf("assets-liabilities: %d %v %v", rec.Code, body["combined"], body["conversion"])
	}
	if m := body["conversion"].(map[string]any)["method"]; m != "latest" {
		t.Errorf("assets-liabilities method: %v", m)
	}
}

// TestBalanceMovementConverted: the movement in the base currency too, at the
// latest rate, so balances in several currencies share a chart (issue #381).
func TestBalanceMovementConverted(t *testing.T) {
	fake, _ := fakeFrankfurter(t)
	h, _ := newFXServer(t, fake.URL)
	thb := seedPayable(t, h, "Baht", "THB") // the first balance: THB is the base currency
	usd := seedPayable(t, h, "Dollars", "USD")
	dong := seedPayable(t, h, "Dong", "VND")
	mustTx(t, h, `{"type":"expense","amount":"1","currency":"USD","balance_uid":"`+usd+`","spent_at":"2026-10-05T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"10","currency":"USD","balance_uid":"`+usd+`","spent_at":"2026-10-06T12:00:00+07:00"}`)
	get := func(uid, more string) (int, map[string]any) {
		rec, body := do(t, h, "GET", "/api/reports/balance-movement?from=2026-10-06&to=2026-10-06&tz=Asia/Bangkok&balance_uid="+uid+more, "")
		return rec.Code, body
	}

	code, body := get(usd, "")
	if code != 200 {
		t.Fatalf("report: %d %v", code, body)
	}
	comb, _ := body["converted"].(map[string]any)
	conv := body["conversion"].(map[string]any)
	// 9999 USD * 33.615 = 336116.385, 9989 USD = 335780.235.
	if body["closing_amount"] != "9989.00" || comb == nil || comb["currency"] != "THB" || comb["opening_amount"] != "336116.39" ||
		comb["closing_amount"] != "335780.24" || comb["net"] != "-336.15" || comb["money_out"] != "336.15" {
		t.Fatalf("converted: %v", body)
	}
	if p := comb["points"].([]any); len(p) != 1 || p[0].(map[string]any)["amount"] != "335780.24" {
		t.Errorf("points: %v", p)
	}
	if conv["method"] != "latest" || conv["error"] != nil || len(conv["rates"].([]any)) != 1 {
		t.Errorf("conversion: %v", conv)
	}

	// Already in the base currency: the same amounts, no rate.
	_, body = get(thb, "")
	conv = body["conversion"].(map[string]any)
	if comb, _ := body["converted"].(map[string]any); comb == nil || comb["closing_amount"] != body["closing_amount"] || len(conv["rates"].([]any)) != 0 {
		t.Errorf("base currency: %v", body)
	}
	// No rate: the balance's own amounts and the reason.
	_, body = get(dong, "&currency=usd")
	conv = body["conversion"].(map[string]any)
	if msg, _ := conv["error"].(string); body["converted"] != nil || conv["currency"] != "USD" || !strings.Contains(msg, "VND") || body["closing_amount"] == nil {
		t.Errorf("missing rate: %v", body)
	}
	if code, b := get(usd, "&currency=XYZ"); code != 400 || fieldsOf(b)["currency"] == nil {
		t.Errorf("bad currency: %d %v", code, b)
	}
}
