package transaction

import (
	"strings"

	"github.com/nutmos/expensetrackr/pkg/money"
)

// errForeignTypes is the message for foreign_amount / foreign_currency sent
// with a type that does not allow them.
const errForeignTypes = "is only allowed when type is expense, income, asset_purchase or return_on_investment"

// checkForeignAmount checks the optional foreign-currency amount: both fields
// or neither, a known currency other than the transaction currency, and an
// amount > 0 with at most that currency's minor digits.
func (v *inputValidator) checkForeignAmount() {
	rawAmt := strings.TrimSpace(string(v.in.ForeignAmount))
	fc := money.NormalizeCode(v.in.ForeignCurrency)
	if rawAmt == "" && fc == "" {
		return
	}
	if !v.txn.Type.AllowsForeignAmount() {
		if rawAmt != "" {
			v.fieldsErr.Add(FieldForeignAmount, errForeignTypes)
		}
		if fc != "" {
			v.fieldsErr.Add(FieldForeignCurrency, errForeignTypes)
		}
		return
	}
	if fc == "" {
		v.fieldsErr.Add(FieldForeignCurrency, "is required when foreign_amount is set")
		return
	}
	_, exponent, msg := money.ParseCurrency(v.in.ForeignCurrency)
	known := msg == ""
	if !known {
		v.fieldsErr.Add(FieldForeignCurrency, msg)
	} else if fc == v.currency {
		v.fieldsErr.Add(FieldForeignCurrency,
			"must differ from currency (omit foreign_amount and foreign_currency for a transaction in its own currency)")
	}
	if rawAmt == "" {
		v.fieldsErr.Add(FieldForeignAmount, "is required when foreign_currency is set")
		return
	}
	if !known {
		return
	}
	minor, err := money.ParseAmount(rawAmt, exponent)
	if err != nil {
		v.fieldsErr.AddErr(FieldForeignAmount, err)
		return
	}
	if fc == v.currency {
		return
	}
	amt := money.FormatAmount(minor, exponent)
	v.txn.ForeignAmountMinor, v.txn.ForeignAmount, v.txn.ForeignCurrency = &minor, &amt, &fc
}
