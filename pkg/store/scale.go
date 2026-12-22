package store

import (
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/transaction"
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
