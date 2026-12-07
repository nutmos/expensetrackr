package report

import (
	"math/big"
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
	got := BuildBudgets(cats, rows, rates)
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
	if x.Spent != nil || x.Percent != nil || x.Error == nil || *x.Error != "no exchange rate to THB for SGD" {
		t.Errorf("fun: %+v", x)
	}
}

func TestBuildBudgetsNothingSpent(t *testing.T) {
	got := BuildBudgets([]category.Category{budgetCat("f", "Food", category.TypeExpense, 50000, "THB")}, nil, nil)
	if len(got) != 1 || *got[0].Spent != "0.00" || *got[0].Remaining != "500.00" || *got[0].Percent != 0 || got[0].Count != 0 {
		t.Fatalf("%+v", got)
	}
}
