// Package category models transaction categories. A category is either an
// expense category or an income category; expense transactions may only use
// expense categories and income transactions income categories.
package category

import (
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/money"
)

// Type is the kind of category.
type Type string

const (
	TypeExpense Type = "expense"
	TypeIncome  Type = "income"
	TypeUnknown Type = "unknown"
)

// Types lists every type in display order.
var Types = []Type{TypeExpense, TypeIncome}

// Valid reports whether t is a known type.
func (t Type) Valid() bool { return t == TypeExpense || t == TypeIncome }

// ParseType normalizes s; ok is false for unknown or empty values.
func ParseType(s string) (Type, bool) {
	t := Type(helper.Normalize(s))
	return t, t.Valid()
}

// Category is a stored category record.
type Category struct {
	UID         common_type.UID `json:"uid"` // server-assigned UUID v4; immutable
	Name        string          `json:"name"`
	Type        Type            `json:"type"`
	Description string          `json:"description"`
	// Budget is the monthly spending budget of an expense category (issue
	// #250): a decimal string in BudgetCurrency. All three budget fields are
	// null when the category has no budget.
	Budget         *string `json:"budget"`
	BudgetMinor    *int64  `json:"budget_minor"`    // Budget in minor units of BudgetCurrency
	BudgetCurrency *string `json:"budget_currency"` // ISO 4217
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      *string `json:"updated_at"`
}

// HasBudget reports whether c has a budget.
func (c Category) HasBudget() bool {
	return c.BudgetMinor != nil && c.BudgetCurrency != nil
}

// Input returns the editable fields of c, e.g. to build a PUT body from a stored record.
func (c Category) Input() Input {
	in := Input{Name: c.Name, Type: string(c.Type), Description: c.Description}
	if c.Budget != nil && c.BudgetCurrency != nil {
		in.Budget, in.BudgetCurrency = money.DecimalInput(*c.Budget), *c.BudgetCurrency
	}
	return in
}
