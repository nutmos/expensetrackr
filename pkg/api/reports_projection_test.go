package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/store/storetest"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// projectionServer is a server whose clock is at now, with the fake
// Frankfurter of fx_test.go, and a func that plans a transaction (straight
// in the store).
func projectionServer(t *testing.T, now time.Time) (http.Handler, func(body string)) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	fake, _ := fakeFrankfurter(t)
	st := storetest.Open(t)
	clock := func() time.Time { return now }
	client := &fx.Client{BaseURL: fake.URL, Cache: st, HTTP: &http.Client{Timeout: 2 * time.Second}, Clock: clock}
	h := loggedIn(t, (&Server{Store: st, Static: fstest.MapFS{"index.html": {Data: []byte("x")}}, FX: client, Clock: clock}).Router(), st)
	_, me := do(t, h, "GET", "/api/auth/me", "")
	user, _ := me["uid"].(string)
	if user == "" {
		t.Fatalf("no user uid in %v", me)
	}
	return h, func(body string) {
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
			src, err1 := st.GetBalanceByUID(context.Background(), user, e.BalanceUID)
			dst, err2 := st.GetBalanceByUID(context.Background(), user, *e.ToBalanceUID)
			if err := errors.Join(err1, err2, e.ConvertTransfer(in, src, dst, nil, nil)); err != nil { // to_amount is given: no rate
				t.Fatal(err)
			}
		}
		if err := st.Create(context.Background(), user, &e); err != nil {
			t.Fatal(err)
		}
	}
}

// amountsOf lists the points of a movement or projection as "end_date amount".
func amountsOf(v any) []string {
	m, _ := v.(map[string]any)
	points, _ := m["points"].([]any)
	var out []string
	for _, p := range points {
		p := p.(map[string]any)
		out = append(out, p["end_date"].(string)+" "+p["amount"].(string))
	}
	return out
}

func TestBalanceMovementProjection(t *testing.T) {
	// 01:00 on 10 March in Bangkok, still 9 March in UTC.
	h, plan := projectionServer(t, time.Date(2026, 3, 9, 18, 0, 0, 0, time.UTC))
	cash := seedPayable(t, h, "Cash", "THB") // 10000.00
	card := seedCard(t, h, "Card", "THB")    // debt 0
	usd := seedPayable(t, h, "Dollars", "USD")
	tx := func(typ, amount, from, at, more string) string {
		return `{"type":"` + typ + `","amount":"` + amount + `","currency":"THB","balance_uid":"` + from + `","spent_at":"` + at + `T12:00:00+07:00"` + more + `}`
	}
	to := func(uid string) string { return `,"to_balance_uid":"` + uid + `"` }
	food := `,"category_uid":"` + mkCat(t, h, "Food", "expense")["uid"].(string) + `"`

	mustTx(t, h, tx("expense", "100", cash, "2026-03-01", food)) // cash 9900
	mustTx(t, h, tx("expense", "500", card, "2026-03-01", food)) // debt 500
	mustTx(t, h, `{"type":"expense","amount":"1","currency":"USD","balance_uid":"`+usd+`","spent_at":"2026-03-01T12:00:00+07:00"}`)
	mustTx(t, h, tx("expense", "50", cash, "2026-03-12", food)) // posted, in the future: 9850 in the balance already

	const base = "/api/reports/balance-movement?tz=Asia/Bangkok&interval=day&balance_uid="
	get := func(uid, query string) map[string]any {
		t.Helper()
		rec, body := do(t, h, "GET", base+uid+query, "")
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body)
		}
		return body
	}
	const march = "&from=2026-03-08&to=2026-03-14"
	rec, _ := do(t, h, "GET", base+cash+march, "")
	before := rec.Body.String()

	plan(tx("expense", "200", cash, "2026-03-05", food)) // its date has passed
	plan(tx("transfer", "1000", cash, "2026-03-11", to(card)))
	plan(tx("repay_debt", "300", cash, "2026-03-13", to(card)+food+`,"interest_amount":"20","fee_amount":"5"`))
	plan(tx("expense", "9000", card, "2026-03-13", food))
	plan(tx("income", "7777", cash, "2026-03-15", `,"category_uid":"`+mkCat(t, h, "Salary", "income")["uid"].(string)+`"`)) // after the range
	plan(`{"type":"transfer","amount":"100","to_amount":"3300","currency":"USD","balance_uid":"` + usd + `","to_balance_uid":"` + cash + `","spent_at":"2026-03-14T12:00:00+07:00"}`)

	// Without the parameter nothing changes, not even a new key.
	for _, q := range []string{"", "&projected=false", "&projected="} {
		if rec, _ := do(t, h, "GET", base+cash+march+q, ""); rec.Body.String() != before {
			t.Errorf("%q changed the report:\nbefore %s\nafter  %s", q, before, rec.Body)
		}
	}
	if strings.Contains(before, "projection") {
		t.Errorf("projection not asked for: %s", before)
	}

	body := get(cash, march+"&projected=true")
	recorded := []string{"2026-03-08 9900.00", "2026-03-09 9900.00", "2026-03-10 9900.00", "2026-03-11 9900.00", "2026-03-12 9850.00", "2026-03-13 9850.00", "2026-03-14 9850.00"}
	if got := amountsOf(body); !slices.Equal(got, recorded) {
		t.Errorf("recorded points: %v", got)
	}
	want := []string{"2026-03-10 9700.00", "2026-03-11 8700.00", "2026-03-12 8650.00", "2026-03-13 8325.00", "2026-03-14 11625.00"}
	p, _ := body["projection"].(map[string]any)
	if got := amountsOf(p); !slices.Equal(got, want) || p["count"].(float64) != 4 {
		t.Errorf("projection: %v %v", p["count"], got)
	}
	if low := p["low"].(map[string]any); low["amount"] != "8325.00" || low["date"] != "2026-03-13" {
		t.Errorf("low: %v", low)
	}
	// THB is the base currency.
	if c, _ := p["converted"].(map[string]any); c == nil || c["currency"] != "THB" || !slices.Equal(amountsOf(c), want) {
		t.Errorf("converted: %v", p["converted"])
	}

	// The other side of the transfer and the repayment: the debt. Its worst
	// day is the highest one.
	p = get(card, march+"&projected=true")["projection"].(map[string]any)
	want = []string{"2026-03-10 500.00", "2026-03-11 -500.00", "2026-03-12 -500.00", "2026-03-13 8200.00", "2026-03-14 8200.00"}
	if got := amountsOf(p); !slices.Equal(got, want) {
		t.Errorf("card: %v", got)
	}
	if low, high := p["low"].(map[string]any), p["high"].(map[string]any); low["amount"] != "-500.00" || low["date"] != "2026-03-11" ||
		high["amount"] != "8200.00" || high["date"] != "2026-03-13" {
		t.Errorf("card low/high: %v %v", low, high)
	}

	// The dollar side of the cross-currency transfer, in dollars and baht.
	p = get(usd, march+"&projected=true")["projection"].(map[string]any)
	if got := amountsOf(p); got[4] != "2026-03-14 9899.00" {
		t.Errorf("dollars: %v", got)
	}
	if got := amountsOf(p["converted"]); got[4] != "2026-03-14 332754.89" { // * 33.615
		t.Errorf("dollars in baht: %v", got)
	}
	// No rate: like the report's converted.
	body = get(usd, march+"&projected=true&currency=VND")
	if p = body["projection"].(map[string]any); body["converted"] != nil || p["converted"] != nil || len(amountsOf(p)) != 5 {
		t.Errorf("missing rate: %v", body)
	}

	// A range after today starts with everything planned before it.
	p = get(cash, "&from=2026-03-13&to=2026-03-14&projected=true")["projection"].(map[string]any)
	if got := amountsOf(p); !slices.Equal(got, []string{"2026-03-13 8325.00", "2026-03-14 11625.00"}) {
		t.Errorf("range after today: %v", got)
	}
	// Today is the day in tz: the 9th is over in Bangkok, not in UTC.
	body = get(cash, "&from=2026-03-08&to=2026-03-09&projected=true")
	if v, ok := body["projection"]; !ok || v != nil {
		t.Errorf("range before today: %v", body)
	}
	if rec, body := do(t, h, "GET", "/api/reports/balance-movement?from=2026-03-08&to=2026-03-09&projected=TRUE&balance_uid="+cash, ""); rec.Code != 200 ||
		!slices.Equal(amountsOf(body["projection"]), []string{"2026-03-09 9700.00"}) {
		t.Errorf("range ending today in UTC: %d %v", rec.Code, body)
	}

	if rec, body := do(t, h, "GET", base+cash+"&projected=yes", ""); rec.Code != 400 || fieldsOf(body)["projected"] == nil {
		t.Errorf("bad value: %d %v", rec.Code, body)
	}
}

// Another user's balance is not found with projected=true either.
func TestBalanceMovementProjectionPerUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	st := storetest.Open(t)
	router := (&Server{Store: st, Static: fstest.MapFS{"index.html": {Data: []byte("x")}}}).Router()
	cash := seedPayable(t, asUser(t, router, st, "alice"), "Cash", "THB")
	if rec, _ := do(t, asUser(t, router, st, "bob"), "GET", "/api/reports/balance-movement?projected=true&balance_uid="+cash, ""); rec.Code != 404 {
		t.Errorf("bob: %d", rec.Code)
	}
}
