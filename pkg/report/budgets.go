package report

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// ---- Budgets (issue #250) -----------------------------------------------------
//
// An expense category may have a monthly budget in one currency. The budgets
// report compares each budget with what was spent in that category in one
// month: the category's expense rows of the income & expense report (so
// split parts, debt charges and asset sale losses count the same way),
// converted into the budget's currency when they are in another one.

// BudgetStatus is one budgeted category in the budgets report.
type BudgetStatus struct {
	CategoryUID     common_type.UID     `json:"category_uid"`
	CategoryName    string              `json:"category_name"`
	Currency        string              `json:"currency"`     // the budget's currency; spent and remaining are in it too
	Budget          string              `json:"budget"`       // decimal string
	BudgetMinor     string              `json:"budget_minor"` // integer minor units, as a string
	Spent           *string             `json:"spent"`        // what could be counted in currency: without the unconverted amounts
	SpentMinor      *string             `json:"spent_minor"`
	Remaining       *string             `json:"remaining"` // budget - spent; negative when over budget
	RemainingMinor  *string             `json:"remaining_minor"`
	Percent         *int64              `json:"percent"`          // spent as a whole percentage of the budget (rounded down); may exceed 100
	OverBudget      bool                `json:"over_budget"`      // spent > budget (true for sure even when amounts are unconverted)
	Count           int64               `json:"count"`            // expense transactions in the category (a split counts once per part)
	OtherCurrencies []string            `json:"other_currencies"` // currencies of expenses converted (or to be converted) into currency
	Unconverted     []UnconvertedAmount `json:"unconverted"`      // spending left out of spent for want of an exchange rate, per currency
	Error           *string             `json:"error"`            // why some spending is unconverted; null otherwise
	// Planned expenses of the month, counted like spent. No field above
	// includes them (docs/planned-transactions.md).
	Planned            string              `json:"planned"` // decimal string, without the planned_unconverted amounts
	PlannedMinor       string              `json:"planned_minor"`
	PlannedCount       int64               `json:"planned_count"`       // like count
	PlannedUnconverted []UnconvertedAmount `json:"planned_unconverted"` // planned expenses left out of planned for want of an exchange rate, per currency
}

// UnconvertedAmount is spending (or planned spending) in one currency that a budget could not count
// because no exchange rate into the budget's currency was available.
type UnconvertedAmount struct {
	Currency    string `json:"currency"`
	Amount      string `json:"amount"`       // decimal string, in currency
	AmountMinor string `json:"amount_minor"` // integer minor units of currency, as a string
}

// Budgets is the body of GET /api/reports/budgets.
type Budgets struct {
	Report  string         `json:"report"` // "budgets"
	Month   string         `json:"month"`  // YYYY-MM
	From    string         `json:"from"`   // RFC 3339, the first instant of the month in the requested time zone
	To      string         `json:"to"`     // RFC 3339, the last instant of the month
	Budgets []BudgetStatus `json:"budgets"`
	Rates   []fx.Quote     `json:"rates"` // the exchange rates used, one per (from, to) pair
	// ConversionError states once every missing exchange rate (e.g. "no
	// exchange rate to USD for SGD, THB"); null when every amount was
	// converted. The budgets it affects have unconverted amounts. Planned
	// expenses are not part of it: see planned_unconverted.
	ConversionError *string `json:"conversion_error"`
}

// BudgetsConversionError is the report's conversion_error for budgets: one
// clause per budget currency with unconverted spending, or nil.
func BudgetsConversionError(budgets []BudgetStatus) *string {
	missing := map[string]map[string]bool{}
	for _, b := range budgets {
		for _, u := range b.Unconverted {
			if missing[b.Currency] == nil {
				missing[b.Currency] = map[string]bool{}
			}
			missing[b.Currency][u.Currency] = true
		}
	}
	if len(missing) == 0 {
		return nil
	}
	parts := make([]string, 0, len(missing))
	for _, target := range sortedKeys(missing) {
		parts = append(parts, missingRateText(target, sortedKeys(missing[target])))
	}
	msg := strings.Join(parts, "; ")
	return &msg
}

func missingRateText(target string, curs []string) string {
	return fmt.Sprintf("no exchange rate to %s for %s", target, strings.Join(curs, ", "))
}

// BudgetDays maps each budget currency of cats to the other currencies in
// which rows have expenses in a category with that budget, and those to the
// days they were spent on (alphabetical): the daily exchange rates
// BuildBudgets needs.
func BudgetDays(cats []category.Category, rows []FlowRow) map[string]map[string][]string {
	need := map[string]map[string]map[string]bool{}
	byUID := budgetsByUID(cats)
	for _, r := range rows {
		c, ok := budgetRowCategory(r, byUID)
		if !ok {
			continue
		}
		target := *c.BudgetCurrency
		if r.Currency == target {
			continue
		}
		if need[target] == nil {
			need[target] = map[string]map[string]bool{}
		}
		if need[target][r.Currency] == nil {
			need[target][r.Currency] = map[string]bool{}
		}
		need[target][r.Currency][r.Day] = true
	}
	out := make(map[string]map[string][]string, len(need))
	for t, curs := range need {
		out[t] = make(map[string][]string, len(curs))
		for cur, days := range curs {
			out[t][cur] = sortedKeys(days)
		}
	}
	return out
}

func budgetsByUID(cats []category.Category) map[common_type.UID]category.Category {
	m := map[common_type.UID]category.Category{}
	for _, c := range cats {
		if c.Type == category.TypeExpense && c.HasBudget() {
			m[c.UID] = c
		}
	}
	return m
}

// budgetRowCategory is the budgeted category an expense row counts against.
func budgetRowCategory(r FlowRow, byUID map[common_type.UID]category.Category) (category.Category, bool) {
	if r.Type != transaction.Expense || r.CategoryUID == nil {
		return category.Category{}, false
	}
	c, ok := byUID[*r.CategoryUID]
	return c, ok
}

// budgetSum is what the rows of one budgeted category add up to.
type budgetSum struct {
	total   big.Int // in the budget's currency
	count   int64
	others  map[string]bool
	missing map[string]*big.Int // currency -> unconverted sum, at its targetScale
}

// unconverted lists the sums without an exchange rate, by currency.
func (a *budgetSum) unconverted() []UnconvertedAmount {
	out := []UnconvertedAmount{}
	for _, cur := range sortedKeys(a.missing) {
		sum := a.missing[cur]
		out = append(out, UnconvertedAmount{
			Currency: cur, Amount: money.FormatBigAmount(sum, targetScale(cur)), AmountMinor: sum.String(),
		})
	}
	return out
}

// sumBudgets adds up the rows of each budgeted category; a category without
// rows has no entry. See BuildBudgets for rates.
func sumBudgets(byUID map[common_type.UID]category.Category, rows []FlowRow, rates map[string]DayRates) map[common_type.UID]*budgetSum {
	sums := map[common_type.UID]*budgetSum{}
	for _, r := range rows {
		c, ok := budgetRowCategory(r, byUID)
		if !ok {
			continue
		}
		a := sums[c.UID]
		if a == nil {
			a = &budgetSum{others: map[string]bool{}, missing: map[string]*big.Int{}}
			sums[c.UID] = a
		}
		a.count += r.Count
		target := *c.BudgetCurrency
		scale := targetScale(target)
		if r.Currency == target {
			a.total.Add(&a.total, money.RescaleMinor(r.SumMinor, r.Scale, scale))
			continue
		}
		a.others[r.Currency] = true
		rate, ok := rates[target].get(r.Currency, r.Day)
		if !ok {
			sum := a.missing[r.Currency]
			if sum == nil {
				sum = new(big.Int)
				a.missing[r.Currency] = sum
			}
			sum.Add(sum, money.RescaleMinor(r.SumMinor, r.Scale, targetScale(r.Currency)))
			continue
		}
		a.total.Add(&a.total, convertMinor(r.SumMinor, r.Scale, rate, scale))
	}
	return sums
}

// BudgetFlows are expense rows with their exchange rates: Rates[target] are
// the daily rates into a budget currency (see BudgetDays).
type BudgetFlows struct {
	Rows  []FlowRow
	Rates map[string]DayRates
}

// BuildBudgets returns the status of every budgeted expense category of cats,
// in the order of cats; each row is converted at the rate of its day.
// Spending without a rate is left out of spent and listed in unconverted (in
// its own currency), with an error naming the missing rates; spent still
// counts everything else, so a budget in the currency the money is spent in
// stays useful while the rate service is unreachable. The planned rows are
// counted the same way, into the planned fields only.
func BuildBudgets(cats []category.Category, posted, planned BudgetFlows) []BudgetStatus {
	byUID := budgetsByUID(cats)
	spending := sumBudgets(byUID, posted.Rows, posted.Rates)
	plans := sumBudgets(byUID, planned.Rows, planned.Rates)

	out := []BudgetStatus{}
	for _, c := range cats {
		if _, ok := byUID[c.UID]; !ok {
			continue
		}
		target := *c.BudgetCurrency
		scale := targetScale(target)
		budget := big.NewInt(*c.BudgetMinor)
		st := BudgetStatus{
			CategoryUID:     c.UID,
			CategoryName:    c.Name,
			Currency:        target,
			Budget:          money.FormatBigAmount(budget, scale),
			BudgetMinor:     budget.String(),
			OtherCurrencies: []string{},
		}
		a := spending[c.UID]
		if a == nil {
			a = &budgetSum{}
		}
		p := plans[c.UID]
		if p == nil {
			p = &budgetSum{}
		}
		st.Count = a.count
		st.OtherCurrencies = append(st.OtherCurrencies, sortedKeys(a.others)...)
		if len(a.missing) > 0 {
			msg := missingRateText(target, sortedKeys(a.missing))
			st.Error = &msg
		}
		st.Unconverted, st.PlannedUnconverted = a.unconverted(), p.unconverted()
		st.Planned, st.PlannedMinor, st.PlannedCount = money.FormatBigAmount(&p.total, scale), p.total.String(), p.count
		spent := &a.total
		remaining := new(big.Int).Sub(budget, spent)
		strp := func(s string) *string { return &s }
		st.Spent, st.SpentMinor = strp(money.FormatBigAmount(spent, scale)), strp(spent.String())
		st.Remaining, st.RemainingMinor = strp(money.FormatBigAmount(remaining, scale)), strp(remaining.String())
		st.OverBudget = remaining.Sign() < 0
		if budget.Sign() > 0 {
			pct := new(big.Int).Quo(new(big.Int).Mul(spent, big.NewInt(100)), budget)
			if pct.IsInt64() {
				v := pct.Int64()
				st.Percent = &v
			}
		}
		out = append(out, st)
	}
	return out
}
