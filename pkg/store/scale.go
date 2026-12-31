package store

import (
	"fmt"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// currentScale brings amounts read from one row (minor units of currency at
// the row's stored scale; nil ones are skipped) to the scale the currency has
// in this build, in place, and returns the scale they are at now.
//
// A row keeps the scale it was written with, but the number of decimals of a
// currency can change between builds (money.MinorUnits). Converting on read
// means everything after it (balance effects, edits, adjustments, totals)
// adds amounts of one currency at one scale (issue #347).
//
// The amounts stay as they are, at the stored scale, when the currency is no
// longer known or when any of them cannot be converted exactly (the currency
// lost decimals that the amount uses).
func currentScale(currency string, stored int, amounts ...*int64) int {
	scale, ok := money.MinorUnits(currency)
	if !ok || scale == stored {
		return stored
	}
	converted := make([]int64, len(amounts))
	for i, a := range amounts {
		if a == nil {
			continue
		}
		if converted[i], ok = money.RescaleExact(*a, stored, scale); !ok {
			return stored
		}
	}
	for i, a := range amounts {
		if a != nil {
			*a = converted[i]
		}
	}
	return scale
}

// effectScale is the scale of ef.Delta, an effect of e.
func effectScale(e transaction.Transaction, ef transaction.Effect) int {
	if ef.Currency != "" && e.ToCurrency != nil {
		return e.ToScale
	}
	return e.Scale
}

// checkWriteScales refuses to write an amount of e that is not at the scale
// it would be stored with: one read from a row that currentScale could not
// convert and passed on unchanged. Writing its minor units at the new scale
// would change its value by a power of ten. (The API parses every amount
// again, so there such an amount is already a validation error.)
func checkWriteScales(e transaction.Transaction) error {
	fields := validate.Fields{}
	check := func(field, currency string, amount *string) {
		if amount == nil || *amount == "" {
			return
		}
		scale, ok := money.MinorUnits(currency)
		if _, frac, _ := strings.Cut(*amount, "."); ok && len(frac) != scale {
			fields[field] = scaleMessage(*amount, currency, scale)
		}
	}
	check("amount", e.Currency, &e.Amount)
	check("interest_amount", e.Currency, e.InterestAmount)
	check("fee_amount", e.Currency, e.FeeAmount)
	check("gain_loss", e.Currency, e.GainLoss)
	for i := range e.Splits {
		check("splits", e.Currency, &e.Splits[i].Amount)
	}
	if e.ToCurrency != nil {
		check("to_amount", *e.ToCurrency, e.ToAmount)
	}
	if e.ForeignCurrency != nil {
		check("foreign_amount", *e.ForeignCurrency, e.ForeignAmount)
	}
	return fields.Err()
}

// checkBalanceWriteScale is checkWriteScales for a balance to be stored at
// scale.
func checkBalanceWriteScale(b balance.Balance, scale int) error {
	if b.Scale == scale {
		return nil
	}
	field, amount := "balance", b.Balance
	if b.Type.IsLiability() {
		field, amount = "debt", b.Debt
	}
	if amount == nil {
		return fmt.Errorf("balance %q has no amount", b.Name)
	}
	return validate.NewFieldError(field, scaleMessage(*amount, b.Currency, scale))
}

func scaleMessage(amount, currency string, scale int) string {
	return fmt.Sprintf("%s does not have the %d decimals %s uses now; enter it again", amount, scale, currency)
}
