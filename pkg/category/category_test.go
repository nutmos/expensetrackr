package category

import (
	"errors"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/validate"
)

func TestValidate(t *testing.T) {
	c, err := Input{Name: "  Food ", Type: "EXPENSE", Description: " x "}.Validate()
	if err != nil || c.Name != "Food" || c.Type != TypeExpense || c.Description != "x" {
		t.Fatalf("got %+v %v", c, err)
	}
	_, err = Input{Type: "refund"}.Validate()
	var ve *validate.ValidationError
	if !errors.As(err, &ve) || ve.Fields["name"] == "" || ve.Fields["type"] == "" {
		t.Fatalf("want name+type errors, got %v", err)
	}
}

func TestValidateBudget(t *testing.T) {
	c, err := Input{Name: "Food", Type: "expense", Budget: "500", BudgetCurrency: " thb "}.Validate()
	if err != nil || c.Budget == nil || *c.Budget != "500.00" || *c.BudgetMinor != 50000 || *c.BudgetCurrency != "THB" || !c.HasBudget() {
		t.Fatalf("got %+v %v", c, err)
	}
	// JPY has no minor unit.
	c, err = Input{Name: "Food", Type: "expense", Budget: "3000", BudgetCurrency: "JPY"}.Validate()
	if err != nil || *c.Budget != "3000" || *c.BudgetMinor != 3000 {
		t.Fatalf("JPY: %+v %v", c, err)
	}
	// No budget: the currency alone is ignored.
	c, err = Input{Name: "Food", Type: "expense", BudgetCurrency: "USD"}.Validate()
	if err != nil || c.HasBudget() || c.Budget != nil || c.BudgetCurrency != nil {
		t.Fatalf("no budget: %+v %v", c, err)
	}
	for _, tc := range []struct {
		in    Input
		field string
	}{
		{Input{Name: "Pay", Type: "income", Budget: "10", BudgetCurrency: "USD"}, "budget"},
		{Input{Name: "Food", Type: "expense", Budget: "10"}, "budget_currency"},
		{Input{Name: "Food", Type: "expense", Budget: "10", BudgetCurrency: "XYZ"}, "budget_currency"},
		{Input{Name: "Food", Type: "expense", Budget: "0", BudgetCurrency: "USD"}, "budget"},
		{Input{Name: "Food", Type: "expense", Budget: "-5", BudgetCurrency: "USD"}, "budget"},
		{Input{Name: "Food", Type: "expense", Budget: "1.234", BudgetCurrency: "USD"}, "budget"},
	} {
		_, err := tc.in.Validate()
		var ve *validate.ValidationError
		if !errors.As(err, &ve) || ve.Fields[tc.field] == "" {
			t.Errorf("%+v: want %s error, got %v", tc.in, tc.field, err)
		}
	}
}

func TestInputRoundTripsBudget(t *testing.T) {
	c, err := Input{Name: "Food", Type: "expense", Budget: "12.50", BudgetCurrency: "USD"}.Validate()
	if err != nil {
		t.Fatal(err)
	}
	in := c.Input()
	if in.Budget != "12.50" || in.BudgetCurrency != "USD" {
		t.Fatalf("Input() = %+v", in)
	}
	if (Category{Name: "x", Type: TypeExpense}).Input().Budget != "" {
		t.Fatal("no budget should give an empty budget")
	}
}
