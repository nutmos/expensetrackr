package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// TestListStatus: List and ListPage return posted transactions unless asked
// for others, together with the other filters and a cursor.
func TestListStatus(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	add := func(note, typ, spentAt string, plan bool) {
		e := at(t, f.tx(typ, "10", "THB", f.pay, nil), spentAt)
		e.Note = note
		if plan {
			e = planned(e)
		}
		f.create(e)
	}
	// Two at the same time, so the cursor has to compare ids too.
	add("lunch a", "expense", "2031-01-01T00:00:00Z", false)
	add("lunch b", "expense", "2031-01-02T00:00:00Z", true)
	add("lunch c", "expense", "2031-01-03T00:00:00Z", false)
	add("lunch d", "expense", "2031-01-03T00:00:00Z", true)
	add("salary e", "income", "2031-01-04T00:00:00Z", true)
	add("lunch f", "expense", "2031-01-05T00:00:00Z", true)

	from := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC) // leaves out the beginning balances
	jan2, jan4 := from.AddDate(0, 0, 1), from.AddDate(0, 0, 3)
	for _, c := range []struct {
		name string
		f    ListFilter
		want []string
	}{
		{"default", ListFilter{From: &from}, []string{"lunch c", "lunch a"}},
		{"posted", ListFilter{From: &from, Status: PostedOnly}, []string{"lunch c", "lunch a"}},
		{"unknown", ListFilter{From: &from, Status: StatusFilter(99)}, []string{"lunch c", "lunch a"}},
		{"planned", ListFilter{From: &from, Status: PlannedOnly}, []string{"lunch f", "salary e", "lunch d", "lunch b"}},
		{"any", ListFilter{From: &from, Status: AnyStatus}, []string{"lunch f", "salary e", "lunch d", "lunch c", "lunch b", "lunch a"}},
		{"planned, type", ListFilter{Status: PlannedOnly, Type: transaction.Income}, []string{"salary e"}},
		{"planned, range", ListFilter{Status: PlannedOnly, From: &jan2, To: &jan4}, []string{"salary e", "lunch d", "lunch b"}},
		{"planned, search, category and balance", ListFilter{Status: PlannedOnly, Search: "lunch", CategoryUID: testCategoryUID, BalanceUID: f.pay.UID}, []string{"lunch f", "lunch d", "lunch b"}},
		{"planned, other balance", ListFilter{Status: PlannedOnly, BalanceUID: f.card.UID}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			notes := func(items []transaction.Transaction) (out []string) {
				for _, e := range items {
					out = append(out, e.Note)
				}
				return out
			}
			items, err := f.st.List(ctx, f.userUID, c.f)
			if err != nil {
				t.Fatal(err)
			}
			if got := notes(items); !slices.Equal(got, c.want) {
				t.Errorf("List = %q, want %q", got, c.want)
			}
			var paged []string
			page := c.f
			page.Limit = 1
			for range len(c.want) + 1 {
				items, next, err := f.st.ListPage(ctx, f.userUID, page)
				if err != nil {
					t.Fatal(err)
				}
				paged = append(paged, notes(items)...)
				if page.After = next; next == nil {
					break
				}
			}
			if !slices.Equal(paged, c.want) {
				t.Errorf("ListPage one by one = %q, want %q", paged, c.want)
			}
		})
	}
}

// TestSumFlowsStatus: posted and planned flows are summed apart, also the
// interest of a repayment and the gain of a sale.
func TestSumFlowsStatus(t *testing.T) {
	f := newFixture(t)
	f.create(f.tx("expense", "10", "THB", f.pay, nil))
	f.create(planned(f.tx("expense", "20", "THB", f.pay, nil)))
	f.create(planned(withSale(f.tx("asset_sale", "100", "THB", f.pay, &f.gold), 500, false, true)))
	repay := f.tx("repay_debt", "50", "THB", f.pay, &f.card)
	interest, minor := "3.00", int64(300)
	repay.InterestAmount, repay.InterestAmountMinor = &interest, &minor
	f.create(planned(repay))

	for _, c := range []struct {
		name            string
		status          StatusFilter
		expense, income int64
	}{
		{"posted", PostedOnly, 1000, 0},
		{"unknown", StatusFilter(99), 1000, 0},
		{"planned", PlannedOnly, 2300, 500},
		{"any", AnyStatus, 3300, 500},
	} {
		t.Run(c.name, func(t *testing.T) {
			rows, err := f.st.SumFlows(context.Background(), f.userUID, c.status, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			sums := map[transaction.Type]int64{}
			for _, r := range rows {
				sums[r.Type] += r.SumMinor.Int64()
			}
			if sums[transaction.Expense] != c.expense || sums[transaction.Income] != c.income {
				t.Errorf("sums = %v, want expense %d, income %d", sums, c.expense, c.income)
			}
		})
	}
}

// TestTopExpenseCurrencyIgnoresPlanned: only money really spent decides the
// currency of a new budget.
func TestTopExpenseCurrencyIgnoresPlanned(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.st.now = func() time.Time { return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) }
	f.create(planned(f.tx("expense", "20", "THB", f.pay, nil)))
	if cur, err := f.st.TopExpenseCurrency(ctx, f.userUID); err != nil || cur != "" {
		t.Errorf("with only a planned expense: %q, %v; want none", cur, err)
	}
	f.create(f.tx("expense", "10", "THB", f.pay, nil))
	// More planned expenses in another currency than posted ones.
	usd := mustBalance(t, balance.Input{Name: "dollars", Type: "payment_account", Currency: "USD", Balance: dec("100")})
	if err := f.st.CreateBalance(ctx, f.userUID, &usd); err != nil {
		t.Fatal(err)
	}
	f.create(planned(f.tx("expense", "1", "USD", usd, nil)))
	f.create(planned(f.tx("expense", "2", "USD", usd, nil)))
	if cur, err := f.st.TopExpenseCurrency(ctx, f.userUID); err != nil || cur != "THB" {
		t.Errorf("with a posted expense: %q, %v; want THB", cur, err)
	}
}
