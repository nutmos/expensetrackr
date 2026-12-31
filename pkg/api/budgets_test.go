package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// TestCategoryBudget covers the budget fields of a category (issue #250).
func TestCategoryBudget(t *testing.T) {
	h := newTestServer(t)
	// No budget: all three fields are null.
	plain := mkCat(t, h, "Plain", "expense")
	if plain["budget"] != nil || plain["budget_minor"] != nil || plain["budget_currency"] != nil {
		t.Fatalf("no budget: %v", plain)
	}
	// Without budget_currency the user's base currency (USD by default) is used.
	rec, b := do(t, h, "POST", "/api/categories", `{"name":"Food","type":"expense","budget":250}`)
	if rec.Code != 201 || b["budget"] != "250.00" || b["budget_minor"].(float64) != 25000 || b["budget_currency"] != "USD" {
		t.Fatalf("create: %d %v", rec.Code, b)
	}
	uid := b["uid"].(string)
	// A GET body can be sent back as is (budget_minor is ignored).
	rec, b = putMerged(t, h, "/api/categories/"+uid, `{"budget":"300.5","budget_currency":"eur"}`)
	if rec.Code != 200 || b["budget"] != "300.50" || b["budget_currency"] != "EUR" {
		t.Fatalf("update: %d %v", rec.Code, b)
	}
	// PUT is a full replace: leaving the budget out removes it.
	rec, b = do(t, h, "PUT", "/api/categories/"+uid, `{"name":"Food","type":"expense"}`)
	if rec.Code != 200 || b["budget"] != nil || b["budget_currency"] != nil {
		t.Fatalf("clear: %d %v", rec.Code, b)
	}
	// Income categories cannot have one; bad amounts are 422.
	for _, body := range []string{
		`{"name":"Salary","type":"income","budget":"10"}`,
		`{"name":"X","type":"expense","budget":"0"}`,
		`{"name":"X","type":"expense","budget":"abc"}`,
		`{"name":"X","type":"expense","budget":"1","budget_currency":"XYZ"}`,
	} {
		if rec, b := do(t, h, "POST", "/api/categories", body); rec.Code != 422 || b["fields"] == nil {
			t.Errorf("%s: %d %v", body, rec.Code, b)
		}
	}
}

// TestBudgetsReport covers GET /api/reports/budgets with the fake
// Frankfurter of fx_test.go (USD/THB 33.615).
func TestBudgetsReport(t *testing.T) {
	fake, _ := fakeFrankfurter(t)
	h, _ := newFXServer(t, fake.URL)
	thb := seedPayable(t, h, "Baht", "THB")
	usd := seedPayable(t, h, "Dollars", "USD")
	rec, food := do(t, h, "POST", "/api/categories", `{"name":"Food","type":"expense","budget":"500","budget_currency":"THB"}`)
	if rec.Code != 201 {
		t.Fatalf("category: %d %v", rec.Code, food)
	}
	other := mkCat(t, h, "Other", "expense")["uid"].(string)
	f := food["uid"].(string)
	mustTx(t, h, `{"type":"expense","amount":"100","currency":"THB","balance_uid":"`+thb+`","category_uid":"`+f+`","spent_at":"2026-10-05T12:00:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"10","currency":"USD","balance_uid":"`+usd+`","category_uid":"`+f+`","spent_at":"2026-10-06T12:00:00+07:00"}`)
	// Outside the month (in Bangkok time) and in an unbudgeted category.
	mustTx(t, h, `{"type":"expense","amount":"999","currency":"THB","balance_uid":"`+thb+`","category_uid":"`+f+`","spent_at":"2026-11-01T00:30:00+07:00"}`)
	mustTx(t, h, `{"type":"expense","amount":"5","currency":"THB","balance_uid":"`+thb+`","category_uid":"`+other+`","spent_at":"2026-10-05T12:00:00+07:00"}`)

	rec, body := do(t, h, "GET", "/api/reports/budgets?month=2026-10&tz=Asia/Bangkok", "")
	if rec.Code != 200 {
		t.Fatalf("budgets: %d %v", rec.Code, body)
	}
	if body["report"] != "budgets" || body["month"] != "2026-10" || body["from"] != "2026-10-01T00:00:00+07:00" {
		t.Errorf("header: %v", body)
	}
	list := body["budgets"].([]any)
	if len(list) != 1 {
		t.Fatalf("budgets: %v", list)
	}
	b := list[0].(map[string]any)
	// 100 THB + 10 USD * 33.615 = 436.15 THB of 500.
	if b["category_name"] != "Food" || b["currency"] != "THB" || b["budget"] != "500.00" || b["spent"] != "436.15" ||
		b["remaining"] != "63.85" || b["percent"].(float64) != 87 || b["over_budget"] != false || b["count"].(float64) != 2 || b["error"] != nil {
		t.Errorf("food: %v", b)
	}
	if rates := body["rates"].([]any); len(rates) != 1 || rates[0].(map[string]any)["from"] != "USD" {
		t.Errorf("rates: %v", body["rates"])
	}

	// November: the 999 THB is over budget.
	_, body = do(t, h, "GET", "/api/reports/budgets?month=2026-11&tz=%2B07:00", "")
	b = body["budgets"].([]any)[0].(map[string]any)
	if b["spent"] != "999.00" || b["over_budget"] != true || b["remaining"] != "-499.00" || b["percent"].(float64) != 199 {
		t.Errorf("november: %v", b)
	}

	for _, q := range []string{"month=2026-13", "month=10-2026", "tz=Nowhere/City"} {
		if rec, b := do(t, h, "GET", "/api/reports/budgets?"+q, ""); rec.Code != 400 || b["fields"] == nil {
			t.Errorf("%s: %d %v", q, rec.Code, b)
		}
	}
}

func TestBudgetsReportEmpty(t *testing.T) {
	h := newTestServer(t)
	rec, body := do(t, h, "GET", "/api/reports/budgets", "")
	if rec.Code != 200 || len(body["budgets"].([]any)) != 0 || len(body["rates"].([]any)) != 0 {
		t.Fatalf("%d %v", rec.Code, body)
	}
	if rec, _ := do(t, h, "GET", "/reports/budgets", ""); rec.Code != 200 {
		t.Errorf("/reports/budgets page: %d", rec.Code)
	}
}

// TestBudgetCurrencyDefaultsAndMissingRates: issue #277. The base currency
// comes from the first balance, a new budget defaults to the currency spent
// in most, and with no exchange rates the budgets report still counts what
// needs no conversion and states the missing rate once.
func TestBudgetCurrencyDefaultsAndMissingRates(t *testing.T) {
	h := newTestServer(t) // no exchange-rate service
	defaultCur := func() any {
		t.Helper()
		_, body := do(t, h, "GET", "/api/categories", "")
		return body["default_budget_currency"]
	}
	if got := defaultCur(); got != "USD" {
		t.Errorf("default budget currency without data = %v, want USD", got)
	}
	thb := seedPayable(t, h, "KBank", "THB")
	if got := defaultCur(); got != "THB" {
		t.Errorf("default budget currency after a THB balance = %v, want THB (base currency)", got)
	}
	sgd := seedPayable(t, h, "DBS", "SGD")
	other := mkCat(t, h, "Other", "expense")["uid"].(string)
	now := time.Now().UTC()
	at := now.Format(time.RFC3339)
	for i := 0; i < 2; i++ {
		mustTx(t, h, `{"type":"expense","amount":"3","currency":"SGD","balance_uid":"`+sgd+`","category_uid":"`+other+`","spent_at":"`+at+`"}`)
	}
	if got := defaultCur(); got != "SGD" {
		t.Errorf("default budget currency = %v, want SGD (most expenses)", got)
	}
	rec, food := do(t, h, "POST", "/api/categories", `{"name":"Food","type":"expense","budget":"500"}`)
	if rec.Code != 201 || food["budget_currency"] != "SGD" {
		t.Fatalf("budget without currency: %d %v", rec.Code, food)
	}
	f := food["uid"].(string)
	if rec, b := do(t, h, "PUT", "/api/categories/"+f, `{"name":"Food","type":"expense","budget":"500","budget_currency":"THB"}`); rec.Code != 200 || b["budget_currency"] != "THB" {
		t.Fatalf("set THB: %d %v", rec.Code, b)
	}
	// A PUT without a currency keeps the budget's own.
	if rec, b := do(t, h, "PUT", "/api/categories/"+f, `{"name":"Food","type":"expense","budget":"600"}`); rec.Code != 200 || b["budget_currency"] != "THB" {
		t.Fatalf("PUT keeps currency: %d %v", rec.Code, b)
	}

	mustTx(t, h, `{"type":"expense","amount":"100","currency":"THB","balance_uid":"`+thb+`","category_uid":"`+f+`","spent_at":"`+at+`"}`)
	mustTx(t, h, `{"type":"expense","amount":"10","currency":"SGD","balance_uid":"`+sgd+`","category_uid":"`+f+`","spent_at":"`+at+`"}`)
	rec, body := do(t, h, "GET", "/api/reports/budgets?month="+now.Format("2006-01"), "")
	if rec.Code != 200 {
		t.Fatalf("budgets: %d %v", rec.Code, body)
	}
	if body["conversion_error"] != "no exchange rate to THB for SGD" {
		t.Errorf("conversion_error = %v", body["conversion_error"])
	}
	b := body["budgets"].([]any)[0].(map[string]any)
	unconv, _ := b["unconverted"].([]any)
	if b["spent"] != "100.00" || b["remaining"] != "500.00" || b["percent"].(float64) != 16 || b["error"] == nil || len(unconv) != 1 {
		t.Fatalf("food: %v", b)
	}
	if u := unconv[0].(map[string]any); u["currency"] != "SGD" || u["amount"] != "10.00" || u["amount_minor"] != "1000" {
		t.Errorf("unconverted: %v", u)
	}
}

// TestMeBaseCurrencyChosen: /api/auth/me says whether the base currency was
// set (issue #277); the first balance sets it.
func TestMeBaseCurrencyChosen(t *testing.T) {
	h := newTestServer(t)
	if _, me := do(t, h, "GET", "/api/auth/me", ""); me["base_currency_chosen"] != false {
		t.Fatalf("new user: %v", me)
	}
	seedPayable(t, h, "KBank", "THB")
	_, me := do(t, h, "GET", "/api/auth/me", "")
	if me["base_currency_chosen"] != true || me["preferences"].(map[string]any)["base_currency"] != "THB" {
		t.Fatalf("after first balance: %v", me)
	}
}

// TestBudgetsReportPlanned: issue #407. Planned expenses of the month are
// counted like spending, but apart from it, and posting one moves its amount
// from planned to spent.
func TestBudgetsReportPlanned(t *testing.T) {
	fake, _ := fakeFrankfurter(t) // no rate for EUR
	h, st := newFXServer(t, fake.URL)
	ctx := context.Background()
	_, me := do(t, h, "GET", "/api/auth/me", "")
	user := me["uid"].(string)
	thb := seedPayable(t, h, "Baht", "THB")
	usd := seedPayable(t, h, "Dollars", "USD")
	eur := seedPayable(t, h, "Euros", "EUR")
	card := seedCard(t, h, "Card", "THB")
	_, food := do(t, h, "POST", "/api/categories", `{"name":"Food","type":"expense","budget":"500","budget_currency":"THB"}`)
	f := food["uid"].(string)
	other := mkCat(t, h, "Other", "expense")["uid"].(string)

	plan := func(body string) transaction.Transaction {
		t.Helper()
		var in transaction.CreateInput
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatal(err)
		}
		e, err := in.Validate()
		if err != nil {
			t.Fatal(err)
		}
		name := "Balance" // set by the handler; reports don't use it
		e.Status, e.Account = transaction.Planned, name
		if e.ToBalanceUID != nil {
			e.ToAccount = &name
		}
		if err := st.Create(ctx, user, &e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	budget := func() (b, body map[string]any) {
		t.Helper()
		rec, body := do(t, h, "GET", "/api/reports/budgets?month=2026-10&tz=Asia/Bangkok", "")
		if rec.Code != 200 {
			t.Fatalf("budgets: %d %v", rec.Code, body)
		}
		return body["budgets"].([]any)[0].(map[string]any), body
	}
	want := func(b, fields map[string]any) {
		t.Helper()
		for k, v := range fields {
			if b[k] != v {
				t.Errorf("%s = %v, want %v", k, b[k], v)
			}
		}
	}
	expense := func(amount, cur, balance, at string) string {
		return `{"type":"expense","amount":"` + amount + `","currency":"` + cur + `","balance_uid":"` + balance + `","category_uid":"` + f + `","spent_at":"` + at + `"}`
	}

	mustTx(t, h, expense("100", "THB", thb, "2026-10-05T12:00:00+07:00"))
	b, body := budget()
	want(b, map[string]any{"spent": "100.00", "planned": "0.00", "planned_minor": "0", "planned_count": 0.0})
	if len(b["planned_unconverted"].([]any)) != 0 || len(body["rates"].([]any)) != 0 {
		t.Errorf("nothing planned: %v", body)
	}

	// The clock of the rates says 13 October: one date has passed, one is ahead.
	plan(expense("50", "THB", thb, "2026-10-06T12:00:00+07:00"))
	ahead := plan(expense("10", "USD", usd, "2026-10-28T12:00:00+07:00")) // 336.15 THB at the latest rate
	// A split counts its part, a repayment its interest and fee.
	plan(`{"type":"expense","amount":"30","currency":"THB","balance_uid":"` + thb + `","spent_at":"2026-10-20T12:00:00+07:00",` +
		`"splits":[{"category_uid":"` + f + `","amount":"20"},{"category_uid":"` + other + `","amount":"10"}]}`)
	plan(`{"type":"repay_debt","amount":"200","interest_amount":"5","fee_amount":"1","currency":"THB","balance_uid":"` + thb +
		`","to_balance_uid":"` + card + `","category_uid":"` + f + `","spent_at":"2026-10-21T12:00:00+07:00"}`)
	plan(expense("7", "EUR", eur, "2026-10-22T12:00:00+07:00"))   // no rate
	plan(expense("999", "THB", thb, "2026-11-01T00:30:00+07:00")) // another month
	b, body = budget()
	spentPart := map[string]any{
		"spent": "100.00", "remaining": "400.00", "percent": 20.0, "over_budget": false, "count": 1.0, "error": nil,
	}
	want(b, spentPart)
	want(b, map[string]any{"planned": "412.15", "planned_minor": "41215", "planned_count": 5.0})
	unconv := b["planned_unconverted"].([]any)
	if len(unconv) != 1 || len(b["unconverted"].([]any)) != 0 || body["conversion_error"] != nil {
		t.Fatalf("a planned amount without a rate: %v", body)
	}
	want(unconv[0].(map[string]any), map[string]any{"currency": "EUR", "amount": "7.00", "amount_minor": "700"})
	if rates := body["rates"].([]any); len(rates) != 1 || rates[0].(map[string]any)["date"] != "2026-10-12" {
		t.Errorf("rates: %v", rates)
	}

	// Posting one, as the server or the user does, moves it to spent.
	if _, err := st.UpdateWith(ctx, user, ahead.ID, store.WriteOptions{}, func(cur transaction.Transaction) (transaction.Transaction, error) {
		cur.Status = transaction.Posted
		return cur, nil
	}); err != nil {
		t.Fatal(err)
	}
	b, _ = budget()
	want(b, map[string]any{"spent": "436.15", "remaining": "63.85", "count": 2.0, "planned": "76.00", "planned_count": 4.0})
}
