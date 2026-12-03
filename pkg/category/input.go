package category

import (
	"fmt"
	"strings"
	"unicode/utf8"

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
	MaxNameLen        = 100
	MaxDescriptionLen = 1000
)

// Validate checks the input and returns a normalized Category (no UID/ID/times).
func (in Input) Validate() (Category, error) {
	fields := map[string]string{}
	var c Category

	if nameErr := c.inputNameField(in.Name); nameErr != "" {
		fields["name"] = nameErr
	}

	if typeErr := c.inputTypeField(in.Type); typeErr != "" {
		fields["type"] = typeErr
	}

	if descErr := c.inputDescriptionField(in.Description); descErr != "" {
		fields["description"] = descErr
	}

	c.inputBudgetFields(in.Budget, in.BudgetCurrency, fields)

	if len(fields) > 0 {
		return Category{}, &validate.ValidationError{Fields: fields}
	}
	return c, nil
}

func (c *Category) inputNameField(in string) string {
	c.Name = strings.TrimSpace(in)
	if c.Name == "" {
		return "is required"
	}
	if utf8.RuneCountInString(c.Name) > MaxNameLen {
		return fmt.Sprintf("must be at most %d characters", MaxNameLen)
	}
	return ""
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

func (c *Category) inputDescriptionField(in string) string {
	c.Description = strings.TrimSpace(in)
	if utf8.RuneCountInString(c.Description) > MaxDescriptionLen {
		return fmt.Sprintf("must be at most %d characters", MaxDescriptionLen)
	}
	return ""
}

// inputBudgetFields sets the budget of c (whose Type is already parsed, or
// empty when invalid) and adds errors to fields under "budget" and
// "budget_currency".
func (c *Category) inputBudgetFields(amount money.DecimalInput, currency string, fields map[string]string) {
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
