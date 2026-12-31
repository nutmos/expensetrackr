package api

import (
	"context"
	"encoding/json"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/store/storetest"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// TestPlannedNotInReports: planned transactions before, in and after the
// range change nothing in any report, the balances or the transaction list
// (issue #398), except the budgets' own planned fields (issue #407). Balance reports work back from the current amount, so one
// planned row would shift every opening and closing amount.
func TestPlannedNotInReports(t *testing.T) {
	gin.SetMode(gin.TestMode)
	st := storetest.Open(t)
	h := loggedIn(t, (&Server{Store: st, Static: fstest.MapFS{"index.html": {Data: []byte("x")}}}).Router(), st)
	_, me := do(t, h, "GET", "/api/auth/me", "")
	user, _ := me["uid"].(string)
	if user == "" {
		t.Fatalf("no user uid in %v", me)
	}

	cash := seedPayable(t, h, "Cash", "THB")
	card := seedCard(t, h, "Card", "THB")
	rec, food := do(t, h, "POST", "/api/categories", `{"name":"Food","type":"expense","budget":"1000","budget_currency":"THB"}`)
	if rec.Code != 201 {
		t.Fatalf("category: %d %s", rec.Code, rec.Body)
	}
	foodUID := food["uid"].(string)
	expense := func(balance, spentAt string) string {
		return `{"type":"expense","amount":"50","currency":"THB","balance_uid":"` + balance + `","category_uid":"` + foodUID + `","spent_at":"` + spentAt + `"}`
	}
	repay := func(spentAt string) string {
		return `{"type":"repay_debt","amount":"20","interest_amount":"5","currency":"THB","balance_uid":"` + cash + `","to_balance_uid":"` + card + `","category_uid":"` + foodUID + `","spent_at":"` + spentAt + `"}`
	}
	dates := []string{"2026-10-15T12:00:00+07:00", "2026-11-15T12:00:00+07:00", "2026-12-15T12:00:00+07:00"}
	for _, d := range dates {
		mustTx(t, h, expense(cash, d))
		mustTx(t, h, repay(d))
	}

	const november = "from=2026-11-01T00:00:00%2B07:00&to=2026-11-30T23:59:59%2B07:00"
	paths := []string{
		"/api/reports/income-expense",
		"/api/reports/income-expense?" + november,
		"/api/reports/assets-liabilities",
		"/api/reports/budgets?month=2026-11",
		"/api/balances",
		"/api/transactions",
		"/api/transactions?" + november,
	}
	for _, uid := range []string{cash, card} {
		paths = append(paths,
			"/api/reports/balance-transactions?"+november+"&balance_uid="+uid,
			"/api/reports/balance-movement?"+november+"&balance_uid="+uid)
	}
	read := func() map[string]string {
		out := map[string]string{}
		for _, p := range paths {
			rec, body := do(t, h, "GET", p, "")
			if rec.Code != 200 {
				t.Fatalf("%s: %d %s", p, rec.Code, rec.Body)
			}
			delete(body, "as_of") // the time of the request
			if budgets, ok := body["budgets"].([]any); ok {
				for _, b := range budgets {
					for _, f := range []string{"planned", "planned_minor", "planned_count"} {
						delete(b.(map[string]any), f)
					}
				}
			}
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			out[p] = string(b)
		}
		return out
	}

	before := read()
	for _, d := range append(dates, time.Now().AddDate(1, 0, 0).Format(time.RFC3339)) {
		for _, body := range []string{expense(cash, d), expense(card, d), repay(d)} {
			// Written straight to the store, apart from the API under test.
			var in transaction.CreateInput
			if err := json.Unmarshal([]byte(body), &in); err != nil {
				t.Fatal(err)
			}
			e, err := in.Validate()
			if err != nil {
				t.Fatal(err)
			}
			// The names are set by the handler; reports don't use them.
			name := "Balance"
			e.Status, e.Account = transaction.Planned, name
			if e.ToBalanceUID != nil {
				e.ToAccount = &name
			}
			if err := st.Create(context.Background(), user, &e); err != nil {
				t.Fatal(err)
			}
		}
	}
	if items, err := st.List(context.Background(), user, store.ListFilter{Status: store.PlannedOnly}); err != nil || len(items) != 12 {
		t.Fatalf("%d planned transactions, %v; want 12", len(items), err)
	}
	after := read()
	for _, p := range paths {
		if after[p] != before[p] {
			t.Errorf("%s changed:\nbefore %s\nafter  %s", p, before[p], after[p])
		}
	}
}
