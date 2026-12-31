package api

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/nutmos/expensetrackr/pkg/store/storetest"
)

func mustTx(t *testing.T, h http.Handler, body string) {
	t.Helper()
	if rec, b := do(t, h, "POST", "/api/transactions", body); rec.Code != http.StatusCreated {
		t.Fatalf("create tx %s: %d %v", body, rec.Code, b)
	}
}

func TestReportCatalog(t *testing.T) {
	h := newTestServer(t)
	rec, body := do(t, h, "GET", "/api/reports", "")
	if rec.Code != 200 || body["count"].(float64) != 5 {
		t.Fatalf("catalog: %d %v", rec.Code, body)
	}
	first := body["reports"].([]any)[0].(map[string]any)
	if first["id"] != "income-expense" || first["path"] != "/api/reports/income-expense" {
		t.Errorf("first report: %v", first)
	}
	// The web page routes exist for known reports only.
	if rec, _ := do(t, h, "GET", "/reports", ""); rec.Code != 200 {
		t.Errorf("/reports page: %d", rec.Code)
	}
	if rec, _ := do(t, h, "GET", "/reports/assets-liabilities", ""); rec.Code != 200 {
		t.Errorf("/reports/assets-liabilities page: %d", rec.Code)
	}
	if rec, _ := do(t, h, "GET", "/reports/nope", ""); rec.Code != 404 {
		t.Errorf("/reports/nope page: %d", rec.Code)
	}
}

func TestIncomeExpenseReport(t *testing.T) {
	h := newTestServer(t)
	cash := seedPayable(t, h, "Cash", "THB")
	card := seedCard(t, h, "Card", "THB")
	usd := seedPayable(t, h, "USD acct", "USD")
	gold := mkBal(t, h, `{"name":"Gold","type":"other_asset","currency":"THB","balance":"0"}`)
	food := mkCat(t, h, "Food", "expense")["uid"].(string)
	travel := mkCat(t, h, "Travel", "expense")["uid"].(string)
	salary := mkCat(t, h, "Salary", "income")["uid"].(string)
	divs := mkCat(t, h, "Dividends", "income")["uid"].(string)

	tx := func(typ, amount, bal, cat, at string, extra string) {
		mustTx(t, h, `{"type":"`+typ+`","amount":"`+amount+`","currency":"`+map[string]string{cash: "THB", card: "THB", usd: "USD"}[bal]+
			`","balance_uid":"`+bal+`","category_uid":"`+cat+`","spent_at":"`+at+`"`+extra+`}`)
	}
	tx("expense", "100.25", cash, food, "2026-11-02T12:00:00+07:00", "")
	tx("expense", "50", card, food, "2026-11-03T12:00:00+07:00", "")
	tx("expense", "300", cash, travel, "2026-11-04T12:00:00+07:00", "")
	tx("income", "1000", cash, salary, "2026-11-01T09:00:00+07:00", "")
	tx("return_on_investment", "20", cash, divs, "2026-11-05T09:00:00+07:00", `,"to_balance_uid":"`+gold+`"`)
	tx("expense", "7.5", usd, food, "2026-11-06T09:00:00+07:00", "")
	tx("expense", "999", cash, food, "2026-10-31T23:59:59+07:00", "")                                     // before the range
	tx("asset_purchase", "40", cash, travel, "2026-11-07T09:00:00+07:00", `,"to_balance_uid":"`+gold+`"`) // not counted
	mustTx(t, h, `{"type":"repay_debt","amount":"10","currency":"THB","balance_uid":"`+cash+`","to_balance_uid":"`+card+`","spent_at":"2026-11-07T10:00:00+07:00"}`)
	// A manual balance edit records a balance_adjustment: not counted either.
	if rec, b := do(t, h, "PUT", "/api/balances/"+cash, `{"name":"Cash","type":"payment_account","currency":"THB","balance":"1"}`); rec.Code != 200 {
		t.Fatalf("manual edit: %d %v", rec.Code, b)
	}

	q := url.Values{"from": {"2026-11-01T00:00:00+07:00"}, "to": {"2026-11-30T23:59:59+07:00"}}
	rec, body := do(t, h, "GET", "/api/reports/income-expense?"+q.Encode(), "")
	if rec.Code != 200 {
		t.Fatalf("report: %d %v", rec.Code, body)
	}
	if body["report"] != "income-expense" || body["from"] != "2026-11-01T00:00:00+07:00" || body["to"] != "2026-11-30T23:59:59+07:00" {
		t.Errorf("header: %v", body)
	}
	curs := body["currencies"].([]any)
	if len(curs) != 2 {
		t.Fatalf("currencies: %v", curs)
	}
	thb, us := curs[0].(map[string]any), curs[1].(map[string]any)
	if thb["currency"] != "THB" || thb["expense"] != "450.25" || thb["income"] != "1020.00" || thb["net"] != "569.75" ||
		thb["expense_count"].(float64) != 3 || thb["income_count"].(float64) != 2 {
		t.Errorf("THB: %v", thb)
	}
	exp := thb["expense_by_category"].([]any)
	if len(exp) != 2 {
		t.Fatalf("THB expense categories: %v", exp)
	}
	top := exp[0].(map[string]any)
	if top["category_name"] != "Travel" || top["amount"] != "300.00" || top["amount_minor"] != "30000" || top["count"].(float64) != 1 {
		t.Errorf("top expense category: %v", top)
	}
	if f := exp[1].(map[string]any); f["category_name"] != "Food" || f["amount"] != "150.25" || f["count"].(float64) != 2 {
		t.Errorf("food: %v", f)
	}
	inc := thb["income_by_category"].([]any)
	if len(inc) != 2 || inc[0].(map[string]any)["category_name"] != "Salary" || inc[1].(map[string]any)["category_name"] != "Dividends" {
		t.Errorf("THB income categories: %v", inc)
	}
	if us["currency"] != "USD" || us["expense"] != "7.50" || us["income"] != "0.00" || us["net"] != "-7.50" ||
		len(us["income_by_category"].([]any)) != 0 {
		t.Errorf("USD: %v", us)
	}

	// No range: everything, including October.
	_, body = do(t, h, "GET", "/api/reports/income-expense", "")
	if thb := body["currencies"].([]any)[0].(map[string]any); thb["expense"] != "1449.25" || body["from"] != nil || body["to"] != nil {
		t.Errorf("all time: %v", body)
	}
	// A '+' left unencoded in the query decodes to a space; still accepted.
	rec, body = do(t, h, "GET", "/api/reports/income-expense?from=2026-11-06T00:00:00+07:00", "")
	if rec.Code != 200 || len(body["currencies"].([]any)) != 1 || body["from"] != "2026-11-06T00:00:00+07:00" { // only the USD expense
		t.Errorf("unencoded plus: %d %v", rec.Code, body)
	}

	// Date-only bounds are whole days in tz: in Bangkok, November excludes
	// the 999 on Oct 31 23:59:59 and the result matches the RFC 3339 range.
	rec, body = do(t, h, "GET", "/api/reports/income-expense?from=2026-11-01&to=2026-11-30&tz=Asia/Bangkok", "")
	if rec.Code != 200 || body["from"] != "2026-11-01" || body["to"] != "2026-11-30" {
		t.Fatalf("date range: %d %v", rec.Code, body)
	}
	if thb := body["currencies"].([]any)[0].(map[string]any); thb["expense"] != "450.25" || thb["income"] != "1020.00" {
		t.Errorf("date range in Bangkok: %v", thb)
	}
	// Without tz the dates are UTC days. Oct 31 23:59:59+07:00 is Oct 31
	// 16:59:59Z (still outside) and Nov 1 09:00+07:00 is Nov 1 02:00Z
	// (inside), so the totals are the same.
	_, body = do(t, h, "GET", "/api/reports/income-expense?from=2026-11-01&to=2026-11-30", "")
	if thb := body["currencies"].([]any)[0].(map[string]any); thb["expense"] != "450.25" || thb["income"] != "1020.00" {
		t.Errorf("date range in UTC: %v", thb)
	}
	// A single day: Oct 31 in Bangkok holds only the 999 expense.
	_, body = do(t, h, "GET", "/api/reports/income-expense?from=2026-10-31&to=2026-10-31&tz=%2B07:00", "")
	if cs := body["currencies"].([]any); len(cs) != 1 || cs[0].(map[string]any)["expense"] != "999.00" {
		t.Errorf("one day: %v", body)
	}

	for _, bad := range []string{"from=yesterday", "to=2026-13-01", "from=2026-11-01&tz=Mars/Olympus", "from=2026-11-02T00:00:00Z&to=2026-11-01T00:00:00Z", "from=2026-11-02&to=2026-11-01"} {
		if rec, b := do(t, h, "GET", "/api/reports/income-expense?"+bad, ""); rec.Code != 400 || fieldsOf(b) == nil {
			t.Errorf("%s: %d %v", bad, rec.Code, b)
		}
	}
}

// mkBal creates a balance and returns its uid.
func mkBal(t *testing.T, h http.Handler, body string) string {
	t.Helper()
	_, b := createBal(t, h, body)
	return b["uid"].(string)
}

// Hidden balances are left out of the assets & liabilities report.
func TestAssetsLiabilitiesReportSkipsHidden(t *testing.T) {
	h := newTestServer(t)
	mkBal(t, h, `{"name":"Wallet","type":"payment_account","currency":"THB","balance":"500"}`)
	path, _ := createBal(t, h, `{"name":"Old","type":"payment_account","currency":"THB","balance":"40"}`)
	if rec, b := doH(t, h, "POST", path+"/hide", "", nil); rec.Code != 200 {
		t.Fatalf("hide: %d %v", rec.Code, b)
	}
	rec, body := do(t, h, "GET", "/api/reports/assets-liabilities", "")
	if rec.Code != 200 {
		t.Fatalf("report: %d %v", rec.Code, body)
	}
	curs := body["currencies"].([]any)
	if len(curs) != 1 {
		t.Fatalf("currencies: %v", curs)
	}
	thb := curs[0].(map[string]any)
	if thb["assets"] != "500.00" || len(thb["accounts"].([]any)) != 1 {
		t.Errorf("THB with a hidden balance: %v", thb)
	}
}

func TestAssetsLiabilitiesReport(t *testing.T) {
	h := newTestServer(t)
	_, body := do(t, h, "GET", "/api/reports/assets-liabilities", "")
	if cs := body["currencies"].([]any); len(cs) != 0 || body["as_of"] == nil {
		t.Errorf("empty report: %v", body)
	}

	mkBal(t, h, `{"name":"Wallet","type":"payment_account","currency":"THB","balance":"500"}`)
	mkBal(t, h, `{"name":"Overdrawn","type":"payment_account","currency":"THB","balance":"-20"}`)
	mkBal(t, h, `{"name":"Gold","type":"other_asset","currency":"THB","balance":"10000"}`)
	mkBal(t, h, `{"name":"Visa","type":"credit_card","currency":"THB","debt":"1500","limit":"50000"}`)
	mkBal(t, h, `{"name":"Car loan","type":"other_liability","currency":"THB","debt":"200000","limit":"300000"}`)
	mkBal(t, h, `{"name":"Yen","type":"payment_account","currency":"JPY","balance":"3000"}`)

	rec, body := do(t, h, "GET", "/api/reports/assets-liabilities", "")
	if rec.Code != 200 || body["report"] != "assets-liabilities" {
		t.Fatalf("report: %d %v", rec.Code, body)
	}
	curs := body["currencies"].([]any)
	if len(curs) != 2 {
		t.Fatalf("currencies: %v", curs)
	}
	jpy, thb := curs[0].(map[string]any), curs[1].(map[string]any)
	if jpy["currency"] != "JPY" || jpy["assets"] != "3000" || jpy["liabilities"] != "0" || jpy["net"] != "3000" {
		t.Errorf("JPY: %v", jpy)
	}
	if thb["assets"] != "10480.00" || thb["liabilities"] != "201500.00" || thb["net"] != "-191020.00" {
		t.Errorf("THB totals: %v", thb)
	}
	var names []string
	for _, a := range thb["accounts"].([]any) {
		names = append(names, a.(map[string]any)["name"].(string))
	}
	if got, want := join(names), "Gold,Wallet,Overdrawn,Car loan,Visa"; got != want {
		t.Errorf("account order %s, want %s", got, want)
	}
	types := thb["by_type"].([]any)
	if len(types) != 4 {
		t.Fatalf("by_type: %v", types)
	}
	if pa := types[0].(map[string]any); pa["type"] != "payment_account" || pa["amount"] != "480.00" || pa["count"].(float64) != 2 || pa["kind"] != "asset" {
		t.Errorf("payment_account: %v", pa)
	}
	if cc := types[1].(map[string]any); cc["type"] != "credit_card" || cc["amount"] != "1500.00" || cc["kind"] != "liability" {
		t.Errorf("credit_card: %v", cc)
	}
}

// Reports only see the caller's own data.
func TestReportsArePerUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	st := storetest.Open(t)
	router := (&Server{Store: st, Static: fstest.MapFS{"index.html": {Data: []byte("x")}}}).Router()
	alice := asUser(t, router, st, "alice")
	bob := asUser(t, router, st, "bob")

	cash := seedPayable(t, alice, "Cash", "THB")
	mustTx(t, alice, `{"amount":"10","currency":"THB","balance_uid":"`+cash+`","spent_at":"2026-10-01T10:00:00+07:00"}`)

	for _, path := range []string{"/api/reports/income-expense", "/api/reports/assets-liabilities"} {
		rec, b := do(t, bob, "GET", path, "")
		if rec.Code != 200 || len(b["currencies"].([]any)) != 0 {
			t.Errorf("bob %s: %d %v", path, rec.Code, b)
		}
		if _, b := do(t, alice, "GET", path, ""); len(b["currencies"].([]any)) != 1 {
			t.Errorf("alice %s: %v", path, b)
		}
	}
}

func TestBalanceTransactionsReport(t *testing.T) {
	h := newTestServer(t)
	cash := seedPayable(t, h, "Cash", "THB") // balance 10000
	card := seedCard(t, h, "Card", "THB")    // debt 0
	other := seedPayable(t, h, "Other", "THB")
	food := mkCat(t, h, "Food", "expense")["uid"].(string)

	mustTx(t, h, `{"type":"expense","amount":"50","currency":"THB","balance_uid":"`+cash+`","category_uid":"`+food+`","spent_at":"2026-10-31T23:59:59+07:00"}`) // before
	mustTx(t, h, `{"type":"income","amount":"1000","currency":"THB","balance_uid":"`+cash+`","spent_at":"2026-11-01T09:00:00+07:00","note":"pay"}`)
	mustTx(t, h, `{"type":"expense","amount":"200","currency":"THB","balance_uid":"`+cash+`","category_uid":"`+food+`","spent_at":"2026-11-02T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"transfer","amount":"500","to_amount":"500","currency":"THB","balance_uid":"`+cash+`","to_balance_uid":"`+card+`","spent_at":"2026-11-03T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"300","currency":"THB","balance_uid":"`+card+`","spent_at":"2026-11-04T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"repay_debt","amount":"100","interest_amount":"10","currency":"THB","balance_uid":"`+cash+`","to_balance_uid":"`+card+`","spent_at":"2026-11-05T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"75","currency":"THB","balance_uid":"`+other+`","spent_at":"2026-11-05T12:00:00+07:00"}`) // other balance
	mustTx(t, h, `{"type":"expense","amount":"100","currency":"THB","balance_uid":"`+cash+`","spent_at":"2026-12-01T09:00:00+07:00"}`) // after

	q := url.Values{"balance_uid": {cash}, "from": {"2026-11-01T00:00:00+07:00"}, "to": {"2026-11-30T23:59:59+07:00"}}
	rec, body := do(t, h, "GET", "/api/reports/balance-transactions?"+q.Encode(), "")
	if rec.Code != 200 {
		t.Fatalf("report: %d %v", rec.Code, body)
	}
	bal := body["balance"].(map[string]any)
	if body["report"] != "balance-transactions" || bal["uid"] != cash || bal["name"] != "Cash" || bal["amount"] != "10040.00" ||
		bal["kind"] != "asset" || body["from"] != "2026-11-01T00:00:00+07:00" || body["to"] != "2026-11-30T23:59:59+07:00" {
		t.Errorf("header: %v", body)
	}
	if body["opening_amount"] != "9950.00" || body["closing_amount"] != "10140.00" || body["money_in"] != "1000.00" ||
		body["money_out"] != "810.00" || body["net"] != "190.00" || body["count"].(float64) != 4 {
		t.Errorf("totals: %v", body)
	}
	txs := body["transactions"].([]any)
	type row struct{ typ, in, out, after, counterparty string }
	str := func(v any) string { s, _ := v.(string); return s }
	want := []row{
		{"income", "1000.00", "", "10950.00", ""},
		{"expense", "", "200.00", "10750.00", ""},
		{"transfer", "", "500.00", "10250.00", "Card"},
		{"repay_debt", "", "110.00", "10140.00", "Card"},
	}
	if len(txs) != len(want) {
		t.Fatalf("transactions: %v", txs)
	}
	for i, w := range want {
		e := txs[i].(map[string]any)
		got := row{str(e["type"]), str(e["money_in"]), str(e["money_out"]), str(e["amount_after"]), str(e["counterparty"])}
		if got != w {
			t.Errorf("row %d: got %+v, want %+v (%v)", i, got, w, e)
		}
	}
	if e := txs[1].(map[string]any); e["category_name"] != "Food" || e["category_uid"] != food {
		t.Errorf("category: %v", e)
	}
	if e := txs[0].(map[string]any); e["note"] != "pay" || e["money_out"] != nil {
		t.Errorf("income row: %v", e)
	}

	// A liability over all time: the transfer and repayment lower the debt
	// (money in), the purchase raises it (money out).
	_, body = do(t, h, "GET", "/api/reports/balance-transactions?balance_uid="+card, "")
	if body["opening_amount"] != "0.00" || body["closing_amount"] != "-300.00" || body["money_in"] != "600.00" ||
		body["money_out"] != "300.00" || body["from"] != nil || body["to"] != nil {
		t.Errorf("card: %v", body)
	}
	// All time starts with the card's beginning balance (0.00, moved back to
	// the first transfer's time and listed before it).
	if txs := body["transactions"].([]any); len(txs) != 4 || txs[0].(map[string]any)["type"] != "beginning_balance" ||
		txs[0].(map[string]any)["amount_after"] != "0.00" || txs[1].(map[string]any)["counterparty"] != "Cash" ||
		txs[1].(map[string]any)["amount_after"] != "-500.00" || txs[2].(map[string]any)["money_out"] != "300.00" ||
		txs[3].(map[string]any)["money_in"] != "100.00" {
		t.Errorf("card rows: %v", txs)
	}

	// Hidden balances can still be reported on.
	if rec, b := doH(t, h, "POST", "/api/balances/"+other+"/hide", "", nil); rec.Code != 200 {
		t.Fatalf("hide: %d %v", rec.Code, b)
	}
	if rec, b := do(t, h, "GET", "/api/reports/balance-transactions?balance_uid="+other, ""); rec.Code != 200 || b["count"].(float64) != 2 || // + its beginning balance
		b["balance"].(map[string]any)["hidden"] != true {
		t.Errorf("hidden: %d %v", rec.Code, b)
	}

	for _, bad := range []string{"", "balance_uid=nope", "balance_uid=" + cash + "&from=yesterday",
		"balance_uid=" + cash + "&from=2026-11-02T00:00:00Z&to=2026-11-01T00:00:00Z"} {
		if rec, b := do(t, h, "GET", "/api/reports/balance-transactions?"+bad, ""); rec.Code != 400 || fieldsOf(b) == nil {
			t.Errorf("%q: %d %v", bad, rec.Code, b)
		}
	}
	if rec, _ := do(t, h, "GET", "/api/reports/balance-transactions?balance_uid=3525dd1f-ae96-4c71-b996-06a43679cfa2", ""); rec.Code != 404 {
		t.Errorf("unknown balance: %d", rec.Code)
	}
	if rec, _ := do(t, h, "GET", "/reports/balance-transactions", ""); rec.Code != 200 {
		t.Errorf("/reports/balance-transactions page: %d", rec.Code)
	}
}

// Another user's balance is not found.
func TestBalanceTransactionsReportPerUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	st := storetest.Open(t)
	router := (&Server{Store: st, Static: fstest.MapFS{"index.html": {Data: []byte("x")}}}).Router()
	alice := asUser(t, router, st, "alice")
	bob := asUser(t, router, st, "bob")
	cash := seedPayable(t, alice, "Cash", "THB")
	mustTx(t, alice, `{"amount":"10","currency":"THB","balance_uid":"`+cash+`","spent_at":"2026-10-01T10:00:00+07:00"}`)
	if rec, _ := do(t, bob, "GET", "/api/reports/balance-transactions?balance_uid="+cash, ""); rec.Code != 404 {
		t.Errorf("bob: %d", rec.Code)
	}
	if rec, b := do(t, alice, "GET", "/api/reports/balance-transactions?balance_uid="+cash, ""); rec.Code != 200 || b["count"].(float64) != 2 { // + its beginning balance
		t.Errorf("alice: %d %v", rec.Code, b)
	}
}

func TestBalanceMovementReport(t *testing.T) {
	h := newTestServer(t)
	cash := seedPayable(t, h, "Cash", "THB") // balance 10000
	card := seedCard(t, h, "Card", "THB")    // debt 0

	mustTx(t, h, `{"type":"expense","amount":"50","currency":"THB","balance_uid":"`+cash+`","spent_at":"2026-10-31T23:59:59+07:00"}`) // before
	mustTx(t, h, `{"type":"income","amount":"1000","currency":"THB","balance_uid":"`+cash+`","spent_at":"2026-11-01T09:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"200","currency":"THB","balance_uid":"`+cash+`","spent_at":"2026-11-02T00:30:00+07:00"}`)
	mustTx(t, h, `{"type":"transfer","amount":"500","to_amount":"500","currency":"THB","balance_uid":"`+cash+`","to_balance_uid":"`+card+`","spent_at":"2026-11-03T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"300","currency":"THB","balance_uid":"`+card+`","spent_at":"2026-11-04T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"700","currency":"THB","balance_uid":"`+card+`","spent_at":"2026-11-10T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"100","currency":"THB","balance_uid":"`+cash+`","spent_at":"2026-12-01T09:00:00+07:00"}`) // after

	q := url.Values{"balance_uid": {cash}, "from": {"2026-11-01"}, "to": {"2026-11-04"}, "tz": {"Asia/Bangkok"}}
	rec, body := do(t, h, "GET", "/api/reports/balance-movement?"+q.Encode(), "")
	if rec.Code != 200 {
		t.Fatalf("report: %d %v", rec.Code, body)
	}
	if body["report"] != "balance-movement" || body["interval"] != "day" || body["from"] != "2026-11-01T00:00:00+07:00" ||
		body["to"] != "2026-11-04T23:59:59+07:00" || body["opening_amount"] != "9950.00" || body["closing_amount"] != "10250.00" ||
		body["money_in"] != "1000.00" || body["money_out"] != "700.00" || body["net"] != "300.00" || body["count"].(float64) != 3 {
		t.Errorf("header: %v", body)
	}
	if lo, hi := body["low"].(map[string]any), body["high"].(map[string]any); lo["amount"] != "10250.00" || lo["date"] != "2026-11-03" ||
		hi["amount"] != "10950.00" || hi["date"] != "2026-11-01" {
		t.Errorf("low/high: %v %v", lo, hi)
	}
	type pt struct{ date, end, amount, in, out string }
	str := func(v any) string { s, _ := v.(string); return s }
	points := func(body map[string]any) []pt {
		var out []pt
		for _, p := range body["points"].([]any) {
			m := p.(map[string]any)
			out = append(out, pt{str(m["date"]), str(m["end_date"]), str(m["amount"]), str(m["money_in"]), str(m["money_out"])})
		}
		return out
	}
	want := []pt{
		{"2026-11-01", "2026-11-01", "10950.00", "1000.00", "0.00"},
		{"2026-11-02", "2026-11-02", "10750.00", "0.00", "200.00"}, // 00:30 in Bangkok, still 1 Nov in UTC
		{"2026-11-03", "2026-11-03", "10250.00", "0.00", "500.00"},
		{"2026-11-04", "2026-11-04", "10250.00", "0.00", "0.00"},
	}
	if got := points(body); !slices.Equal(got, want) {
		t.Errorf("points:\n got %v\nwant %v", got, want)
	}

	// Weeks (Monday to Sunday) of the card's debt over November: 1 Nov
	// 2026 is a Sunday, so the first week is one day long.
	q = url.Values{"balance_uid": {card}, "from": {"2026-11-01"}, "to": {"2026-11-30"}, "tz": {"Asia/Bangkok"}, "interval": {"week"}}
	_, body = do(t, h, "GET", "/api/reports/balance-movement?"+q.Encode(), "")
	wantCard := []pt{
		{"2026-11-01", "2026-11-01", "0.00", "0.00", "0.00"},
		{"2026-11-02", "2026-11-08", "-200.00", "500.00", "300.00"},
		{"2026-11-09", "2026-11-15", "500.00", "0.00", "700.00"},
		{"2026-11-16", "2026-11-22", "500.00", "0.00", "0.00"},
		{"2026-11-23", "2026-11-29", "500.00", "0.00", "0.00"},
		{"2026-11-30", "2026-11-30", "500.00", "0.00", "0.00"},
	}
	if got := points(body); !slices.Equal(got, wantCard) {
		t.Errorf("card points:\n got %v\nwant %v", got, wantCard)
	}
	if lo, hi := body["low"].(map[string]any), body["high"].(map[string]any); lo["amount"] != "-200.00" || hi["amount"] != "500.00" ||
		hi["date"] != "2026-11-15" || body["balance"].(map[string]any)["kind"] != "liability" {
		t.Errorf("card low/high: %v %v", lo, hi)
	}

	// auto: a long range is by month.
	q = url.Values{"balance_uid": {cash}, "from": {"2026-01-01"}, "to": {"2026-12-31"}}
	if _, body = do(t, h, "GET", "/api/reports/balance-movement?"+q.Encode(), ""); body["interval"] != "week" {
		t.Errorf("auto, one year: %v", body["interval"])
	}
	q.Set("from", "2024-01-01")
	if _, body = do(t, h, "GET", "/api/reports/balance-movement?"+q.Encode(), ""); body["interval"] != "month" || len(body["points"].([]any)) != 36 {
		t.Errorf("auto, three years: %v %d", body["interval"], len(body["points"].([]any)))
	}

	for _, bad := range []string{"", "balance_uid=nope", "balance_uid=" + cash + "&interval=year",
		"balance_uid=" + cash + "&from=2020-01-01&to=2026-01-01&interval=day",
		"balance_uid=" + cash + "&from=2026-11-02T00:00:00Z&to=2026-11-01T00:00:00Z"} {
		if rec, b := do(t, h, "GET", "/api/reports/balance-movement?"+bad, ""); rec.Code != 400 || fieldsOf(b) == nil {
			t.Errorf("%q: %d %v", bad, rec.Code, b)
		}
	}
	if rec, _ := do(t, h, "GET", "/api/reports/balance-movement?balance_uid=3525dd1f-ae96-4c71-b996-06a43679cfa2", ""); rec.Code != 404 {
		t.Errorf("unknown balance: %d", rec.Code)
	}
	if rec, _ := do(t, h, "GET", "/reports/balance-movement", ""); rec.Code != 200 {
		t.Errorf("/reports/balance-movement page: %d", rec.Code)
	}
}
