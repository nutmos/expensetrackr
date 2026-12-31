package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"github.com/nutmos/expensetrackr/pkg/store/storetest"
)

// investments gets the report with query (or none) and fails unless it is 200.
func investments(t *testing.T, h http.Handler, query string) map[string]any {
	t.Helper()
	rec, body := do(t, h, "GET", "/api/reports/investment-summary?"+query, "")
	if rec.Code != 200 {
		t.Fatalf("investment-summary?%s: %d %v", query, rec.Code, body)
	}
	return body
}

// wantFigures compares some fields of got (nil = null).
func wantFigures(t *testing.T, what string, got any, want map[string]any) {
	t.Helper()
	m, ok := got.(map[string]any)
	if !ok {
		t.Errorf("%s: %v, want an object", what, got)
		return
	}
	for k, w := range want {
		if m[k] != w {
			t.Errorf("%s %s = %v, want %v", what, k, m[k], w)
		}
	}
}

func assetNames(body map[string]any) string {
	var names []string
	for _, a := range body["assets"].([]any) {
		names = append(names, a.(map[string]any)["balance"].(map[string]any)["name"].(string))
	}
	return strings.Join(names, ",")
}

// TestInvestmentSummary records the life of the fund in
// docs/investment-summary.md through the API (USD/THB is 33.615 here) next to
// a sold and a USD asset.
func TestInvestmentSummary(t *testing.T) {
	fake, _ := fakeFrankfurter(t)
	h, _ := newFXServer(t, fake.URL)
	cash := seedPayable(t, h, "Cash", "THB")
	usd := seedPayable(t, h, "Dollars", "USD")
	fund := mkBal(t, h, `{"name":"Global fund","type":"other_asset","currency":"THB","balance":"0"}`)
	gold := mkBal(t, h, `{"name":"Gold","type":"other_asset","currency":"THB","balance":"500"}`)
	stock := mkBal(t, h, `{"name":"Stock","type":"other_asset","currency":"USD","balance":"100"}`)
	buy := mkCat(t, h, "Investing", "expense")["uid"].(string)
	divs := mkCat(t, h, "Dividends", "income")["uid"].(string)

	tx := func(typ, amount, cur, from, to, extra string) {
		mustTx(t, h, `{"type":"`+typ+`","amount":"`+amount+`","currency":"`+cur+`","balance_uid":"`+from+`","to_balance_uid":"`+to+`","spent_at":"2026-10-06T12:00:00+07:00"`+extra+`}`)
	}
	tx("asset_purchase", "10000", "THB", cash, fund, `,"category_uid":"`+buy+`"`)
	tx("transfer", "2000", "THB", cash, fund, "")
	tx("return_on_investment", "300", "THB", cash, fund, `,"category_uid":"`+divs+`"`)
	tx("return_on_investment", "10", "USD", usd, fund, `,"category_uid":"`+divs+`"`)
	if rec, b := do(t, h, "PUT", "/api/balances/"+fund, `{"name":"Global fund","type":"other_asset","currency":"THB","balance":"13500"}`); rec.Code != 200 {
		t.Fatalf("edit value: %d %v", rec.Code, b)
	}
	tx("asset_sale", "4000", "THB", cash, fund, `,"gain_loss":"600","category_uid":"`+divs+`"`)
	tx("asset_sale", "500", "THB", cash, gold, `,"gain_loss":"-35","category_uid":"`+buy+`","entire_asset_sale":true`)
	tx("return_on_investment", "999", "THB", cash, fund, `,"category_uid":"`+divs+`","status":"planned"`) // not counted

	fundWant := map[string]any{
		"invested": "12000.00", "value": "9500.00", "taken_out": "4600.00", "income": "636.15",
		"sale_result": "600.00", "value_change": "1500.00", "total_return": "2736.15", "return_percent": "22.80", "error": nil, "sold": false,
	}

	// By default the hidden (sold) asset is left out, and counted.
	body := investments(t, h, "tz=Asia/Bangkok")
	if body["report"] != "investment-summary" || body["as_of"] == "" || assetNames(body) != "Global fund,Stock" || body["hidden_count"].(float64) != 1 {
		t.Fatalf("default: %v", body)
	}
	wantFigures(t, "fund", body["assets"].([]any)[0], fundWant)
	if n := len(body["income_rates"].([]any)); n != 1 {
		t.Errorf("income rates: %v", body["income_rates"])
	}
	// 100 USD at 33.615 with no return, in the base currency (THB).
	wantFigures(t, "combined", body["combined"], map[string]any{"currency": "THB", "count": float64(2), "invested": "15361.50", "total_return": "2736.15", "return_percent": "17.81"})
	wantFigures(t, "stock converted", body["assets"].([]any)[1].(map[string]any)["converted"], map[string]any{"invested": "3361.50", "total_return": "0.00"})

	// Hidden ones on request, or by name.
	goldWant := map[string]any{"sold": true, "invested": "500.00", "value": "0.00", "taken_out": "465.00", "total_return": "-35.00", "return_percent": "-7.00"}
	body = investments(t, h, "include_hidden=true")
	if assetNames(body) != "Global fund,Gold,Stock" || body["hidden_count"].(float64) != 0 {
		t.Fatalf("include_hidden: %s, %v", assetNames(body), body["hidden_count"])
	}
	wantFigures(t, "gold", body["assets"].([]any)[1], goldWant)
	wantFigures(t, "THB", body["currencies"].([]any)[0], map[string]any{"currency": "THB", "count": float64(2), "invested": "12500.00", "total_return": "2701.15"})
	body = investments(t, h, "balance_uid="+url.QueryEscape(gold+", "+strings.ToUpper(gold)))
	if assetNames(body) != "Gold" || body["hidden_count"].(float64) != 0 {
		t.Errorf("by uid: %v", body)
	}

	// Bought again, even in the minute of the sale, it is not sold any more, though still hidden.
	mustTx(t, h, `{"type":"asset_purchase","amount":"200","currency":"THB","balance_uid":"`+cash+`","to_balance_uid":"`+gold+`","category_uid":"`+buy+`","spent_at":"2026-10-06T12:00:00+07:00"}`)
	wantFigures(t, "gold bought again", investments(t, h, "balance_uid="+gold)["assets"].([]any)[0],
		map[string]any{"sold": false, "invested": "700.00", "value": "200.00", "total_return": "-35.00", "return_percent": "-5.00"})

	// Another target currency.
	body = investments(t, h, "currency=usd&balance_uid="+gold)
	wantFigures(t, "in USD", body["combined"], map[string]any{"currency": "USD", "invested": "20.83", "total_return": "-1.04"})
	// No rate for the target: only what is converted is missing.
	body = investments(t, h, "currency=VND&balance_uid="+fund)
	wantFigures(t, "fund without a target rate", body["assets"].([]any)[0], fundWant)
	if conv := body["conversion"].(map[string]any); body["combined"] != nil || body["assets"].([]any)[0].(map[string]any)["converted"] != nil || conv["error"] == nil {
		t.Errorf("no target rate: %v", body)
	}

	// No rate for a return: the figures that need it are null.
	dong := seedPayable(t, h, "Dong", "VND")
	tx("return_on_investment", "50000", "VND", dong, stock, `,"category_uid":"`+divs+`"`)
	body = investments(t, h, "")
	wantFigures(t, "fund next to a missing rate", body["assets"].([]any)[0], fundWant)
	st := body["assets"].([]any)[1].(map[string]any)
	wantFigures(t, "stock", st, map[string]any{"income": nil, "total_return": nil, "return_percent": nil, "invested": "100.00", "converted": nil})
	if e, _ := st["error"].(string); !strings.Contains(e, "VND") {
		t.Errorf("stock error: %v", st["error"])
	}
	if body["combined"] != nil {
		t.Errorf("combined with a missing rate: %v", body["combined"])
	}

	for q, field := range map[string]string{
		"balance_uid=nope":              "balance_uid",
		"balance_uid=" + gold + ",":     "balance_uid",
		"balance_uid=" + cash:           "balance_uid",
		"include_hidden=maybe":          "include_hidden",
		"currency=XYZ":                  "currency",
		"tz=Nowhere/Land&currency=nope": "tz",
	} {
		if rec, b := do(t, h, "GET", "/api/reports/investment-summary?"+q, ""); rec.Code != 400 || b["fields"].(map[string]any)[field] == nil {
			t.Errorf("%s: %d %v", q, rec.Code, b)
		}
	}
	if rec, b := do(t, h, "GET", "/api/reports/investment-summary?balance_uid=01900000-0000-7000-8000-000000000000", ""); rec.Code != 404 {
		t.Errorf("unknown balance: %d %v", rec.Code, b)
	}
}

func TestInvestmentSummaryEmpty(t *testing.T) {
	body := investments(t, newTestServer(t), "")
	if len(body["assets"].([]any)) != 0 || len(body["currencies"].([]any)) != 0 || len(body["income_rates"].([]any)) != 0 ||
		body["combined"] != nil || body["conversion"] != nil {
		t.Errorf("no assets: %v", body)
	}
}

func TestInvestmentSummaryPerUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	st := storetest.Open(t)
	router := (&Server{Store: st, Static: fstest.MapFS{"index.html": {Data: []byte("x")}}}).Router()
	alice, bob := asUser(t, router, st, "alice"), asUser(t, router, st, "bob")
	gold := mkBal(t, alice, `{"name":"Gold","type":"other_asset","currency":"THB","balance":"500"}`)
	if body := investments(t, alice, ""); assetNames(body) != "Gold" {
		t.Errorf("alice: %v", body)
	}
	if body := investments(t, bob, "include_hidden=true"); assetNames(body) != "" {
		t.Errorf("bob sees %v", body)
	}
	if rec, b := do(t, bob, "GET", "/api/reports/investment-summary?balance_uid="+gold, ""); rec.Code != 404 {
		t.Errorf("bob asks for alice's: %d %v", rec.Code, b)
	}
}
