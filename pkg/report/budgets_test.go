package report

import (
	"math/big"
	"reflect"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

func budgetCat(uid, name string, typ category.Type, minor int64, cur string) category.Category {
	c := category.Category{UID: common_type.UID(uid), Name: name, Type: typ}
	if cur != "" {
		c.BudgetMinor, c.BudgetCurrency = &minor, &cur
	}
	return c
}

func TestBuildBudgets(t *testing.T) {
	food, rent, fun, plain := common_type.UID("f"), common_type.UID("r"), common_type.UID("x"), common_type.UID("p")
	cats := []category.Category{
		budgetCat("f", "Food", category.TypeExpense, 50000, "THB"), // 500.00 THB
		budgetCat("r", "Rent", category.TypeExpense, 1000, "USD"),  // 10.00 USD
		budgetCat("x", "Fun", category.TypeExpense, 2000, "THB"),   // 20.00 THB, rate missing
		budgetCat("p", "Plain", category.TypeExpense, 0, ""),       // no budget
	}
	rows := []FlowRow{
		{Type: transaction.Expense, Currency: "THB", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(30000), Count: 2},
		{Type: transaction.Expense, Currency: "USD", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(600), Count: 1, Day: "2026-03-02"}, // 6 USD = 201.69 THB
		{Type: transaction.Expense, Currency: "USD", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(400), Count: 1, Day: "2026-03-03"}, // 4 USD = 134.46 THB
		{Type: transaction.Income, Currency: "THB", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(99999), Count: 1},                   // ignored
		{Type: transaction.Expense, Currency: "USD", CategoryUID: &rent, Scale: 2, SumMinor: big.NewInt(400), Count: 1},
		{Type: transaction.Expense, Currency: "SGD", CategoryUID: &fun, Scale: 2, SumMinor: big.NewInt(100), Count: 1, Day: "2026-03-02"},
		{Type: transaction.Expense, Currency: "THB", CategoryUID: &plain, Scale: 2, SumMinor: big.NewInt(100), Count: 1},
	}
	need := BudgetDays(cats, rows)
	if len(need) != 1 || len(need["THB"]) != 2 || len(need["THB"]["SGD"]) != 1 || len(need["THB"]["USD"]) != 2 || need["THB"]["USD"][1] != "2026-03-03" {
		t.Fatalf("BudgetDays = %v", need)
	}
	rates := map[string]DayRates{"THB": {"USD": {"2026-03-02": big.NewRat(33615, 1000), "2026-03-03": big.NewRat(33615, 1000)}}}
	got := BuildBudgets(cats, BudgetFlows{rows, rates}, BudgetFlows{})
	if len(got) != 3 {
		t.Fatalf("budgets: %+v", got)
	}
	f := got[0]
	if f.CategoryName != "Food" || *f.Spent != "636.15" || *f.Remaining != "-136.15" || !f.OverBudget || *f.Percent != 127 || f.Count != 4 ||
		f.Budget != "500.00" || len(f.OtherCurrencies) != 1 || f.Error != nil {
		t.Errorf("food: %+v", f)
	}
	r := got[1]
	if *r.Spent != "4.00" || *r.Remaining != "6.00" || r.OverBudget || *r.Percent != 40 || *r.SpentMinor != "400" {
		t.Errorf("rent: %+v", r)
	}
	x := got[2]
	// No SGD rate: the SGD spending is listed apart and spent counts the rest.
	if *x.Spent != "0.00" || *x.Remaining != "20.00" || x.Error == nil || *x.Error != "no exchange rate to THB for SGD" ||
		len(x.Unconverted) != 1 || x.Unconverted[0] != (UnconvertedAmount{Currency: "SGD", Amount: "1.00", AmountMinor: "100"}) {
		t.Errorf("fun: %+v", x)
	}
	if len(f.Unconverted) != 0 || len(r.Unconverted) != 0 {
		t.Errorf("unconverted on complete budgets: %+v / %+v", f.Unconverted, r.Unconverted)
	}
	if e := BudgetsConversionError(got); e == nil || *e != "no exchange rate to THB for SGD" {
		t.Errorf("conversion error = %v", e)
	}
}

// TestBuildBudgetsPartialWithoutRates: issue #277. With no rates at all,
// spending in the budget's own currency is still counted (and can put the
// budget over), the rest is listed per currency, and the missing rates are
// stated once for the report.
func TestBuildBudgetsPartialWithoutRates(t *testing.T) {
	food, rent := common_type.UID("f"), common_type.UID("r")
	cats := []category.Category{
		budgetCat("f", "Food", category.TypeExpense, 10000, "USD"), // 100.00 USD
		budgetCat("r", "Rent", category.TypeExpense, 5000, "USD"),  // 50.00 USD
	}
	rows := []FlowRow{
		{Type: transaction.Expense, Currency: "USD", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(12000), Count: 1},
		{Type: transaction.Expense, Currency: "THB", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(30000), Count: 1, Day: "2026-03-02"},
		{Type: transaction.Expense, Currency: "THB", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(5050), Count: 1, Day: "2026-03-03"},
		{Type: transaction.Expense, Currency: "JPY", CategoryUID: &rent, Scale: 0, SumMinor: big.NewInt(900), Count: 1, Day: "2026-03-02"},
		{Type: transaction.Expense, Currency: "SGD", CategoryUID: &rent, Scale: 2, SumMinor: big.NewInt(100), Count: 1, Day: "2026-03-02"},
	}
	got := BuildBudgets(cats, BudgetFlows{Rows: rows}, BudgetFlows{})
	f, r := got[0], got[1]
	if *f.Spent != "120.00" || !f.OverBudget || *f.Percent != 120 || len(f.Unconverted) != 1 ||
		f.Unconverted[0] != (UnconvertedAmount{Currency: "THB", Amount: "350.50", AmountMinor: "35050"}) {
		t.Errorf("food: %+v", f)
	}
	if *r.Spent != "0.00" || r.OverBudget || len(r.Unconverted) != 2 || r.Unconverted[0].Currency != "JPY" ||
		r.Unconverted[0].Amount != "900" || r.Unconverted[1].Amount != "1.00" || *r.Error != "no exchange rate to USD for JPY, SGD" {
		t.Errorf("rent: %+v", r)
	}
	if e := BudgetsConversionError(got); e == nil || *e != "no exchange rate to USD for JPY, SGD, THB" {
		t.Errorf("conversion error = %v", e)
	}
}

func TestBuildBudgetsNothingSpent(t *testing.T) {
	got := BuildBudgets([]category.Category{budgetCat("f", "Food", category.TypeExpense, 50000, "THB")}, BudgetFlows{}, BudgetFlows{})
	if len(got) != 1 || *got[0].Spent != "0.00" || *got[0].Remaining != "500.00" || *got[0].Percent != 0 || got[0].Count != 0 {
		t.Fatalf("%+v", got)
	}
}

// TestBuildBudgetsPlanned: planned rows are counted like spending, but only
// into the planned fields; one without a rate leaves the spent part complete.
func TestBuildBudgetsPlanned(t *testing.T) {
	food, plain := common_type.UID("f"), common_type.UID("p")
	cats := []category.Category{
		budgetCat("f", "Food", category.TypeExpense, 50000, "THB"), // 500.00 THB
		budgetCat("p", "Plain", category.TypeExpense, 0, ""),       // no budget
	}
	rates := map[string]DayRates{"THB": {"USD": {"2026-03-02": big.NewRat(33615, 1000)}}}
	posted := BudgetFlows{Rates: rates, Rows: []FlowRow{
		{Type: transaction.Expense, Currency: "THB", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(30000), Count: 2},
	}}
	planned := BudgetFlows{Rates: rates, Rows: []FlowRow{
		{Type: transaction.Expense, Currency: "THB", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(15000), Count: 1},
		{Type: transaction.Expense, Currency: "USD", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(1000), Count: 2, Day: "2026-03-02"}, // 336.15 THB
		{Type: transaction.Expense, Currency: "SGD", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(700), Count: 1, Day: "2026-03-02"},  // no rate
		{Type: transaction.Income, Currency: "THB", CategoryUID: &food, Scale: 2, SumMinor: big.NewInt(99999), Count: 1},                    // ignored
		{Type: transaction.Expense, Currency: "THB", CategoryUID: &plain, Scale: 2, SumMinor: big.NewInt(100), Count: 1},
	}}
	got := BuildBudgets(cats, posted, planned)
	if len(got) != 1 {
		t.Fatalf("budgets: %+v", got)
	}
	f := got[0]
	if f.Planned != "486.15" || f.PlannedMinor != "48615" || f.PlannedCount != 4 ||
		len(f.PlannedUnconverted) != 1 || f.PlannedUnconverted[0] != (UnconvertedAmount{Currency: "SGD", Amount: "7.00", AmountMinor: "700"}) {
		t.Errorf("planned: %+v", f)
	}
	if e := BudgetsConversionError(got); e != nil {
		t.Errorf("conversion error = %q for a planned amount", *e)
	}
	// Everything else is as without the planned rows.
	want := BuildBudgets(cats, posted, BudgetFlows{})[0]
	if want.Planned != "0.00" || want.PlannedMinor != "0" || want.PlannedCount != 0 || want.PlannedUnconverted == nil || len(want.PlannedUnconverted) != 0 {
		t.Errorf("nothing planned: %+v", want)
	}
	f.Planned, f.PlannedMinor, f.PlannedCount, f.PlannedUnconverted = want.Planned, want.PlannedMinor, want.PlannedCount, want.PlannedUnconverted
	if !reflect.DeepEqual(f, want) {
		t.Errorf("planned rows changed the spent part:\n got %+v\nwant %+v", f, want)
	}
}
