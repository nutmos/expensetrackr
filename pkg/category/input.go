package category

import (
	"strings"

	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// Input is the payload for POST /api/categories and PUT /api/categories/:uid.
type Input struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	// Budget is the optional monthly budget (expense categories only); empty
	// or null means no budget. BudgetCurrency is its currency, required with
	// a budget (the API fills in the user's base currency when it is left
	// out) and ignored without one.
	Budget         money.DecimalInput `json:"budget"`
	BudgetCurrency string             `json:"budget_currency"`

	// IgnoredUID and IgnoredBudgetMinor let a previous response's fields be
	// sent back; never used (budget_minor is derived from budget).
	IgnoredUID         string `json:"uid,omitempty"`
	IgnoredBudgetMinor any    `json:"budget_minor,omitempty"`
}

const (
	MaxNameLen        = validate.MaxNameLen
	MaxDescriptionLen = validate.MaxDescriptionLen
)

// Validate checks the input and returns a normalized Category (no UID/ID/times).
func (in Input) Validate() (Category, error) {
	fields := validate.Fields{}
	var c Category
	var msg string

	c.Name, msg = validate.Text(in.Name, true, MaxNameLen)
	fields.Add("name", msg)
	fields.Add("type", c.inputTypeField(in.Type))
	c.Description, msg = validate.Text(in.Description, false, MaxDescriptionLen)
	fields.Add("description", msg)
	c.inputBudgetFields(in.Budget, in.BudgetCurrency, fields)

	if err := fields.Err(); err != nil {
		return Category{}, err
	}
	return c, nil
}

func (c *Category) inputTypeField(in string) string {
	if t, ok := ParseType(in); ok {
		c.Type = t
		return ""
	}
	if strings.TrimSpace(in) == "" {
		return "is required (expense or income)"
	} else {
		return "must be one of: expense, income"
	}
}

// inputBudgetFields sets the budget of c (whose Type is already parsed, or
// empty when invalid) and adds errors to fields under "budget" and
// "budget_currency".
func (c *Category) inputBudgetFields(amount money.DecimalInput, currency string, fields validate.Fields) {
	raw := strings.TrimSpace(string(amount))
	if raw == "" {
		return // no budget; a budget_currency alone is ignored
	}
	if c.Type == TypeIncome {
		fields["budget"] = "only expense categories can have a budget"
		return
	}
	cur := strings.ToUpper(strings.TrimSpace(currency))
	exp, ok := money.MinorUnits(cur)
	if cur == "" {
		fields["budget_currency"] = "is required with budget"
		return
	} else if !ok {
		fields["budget_currency"] = "must be a supported ISO 4217 currency code (see /api/currencies)"
		return
	}
	minor, err := money.ParseAmount(raw, exp)
	if err != nil {
		fields["budget"] = err.Error()
		return
	}
	formatted := money.FormatAmount(minor, exp)
	c.Budget, c.BudgetMinor, c.BudgetCurrency = &formatted, &minor, &cur
}
