package transaction

import (
	"strings"

	"github.com/nutmos/expensetrackr/pkg/money"
)

const (
	// errRepayCategory is the category_uid message for a repay_debt without
	// interest or fees.
	errRepayCategory = "is only allowed for a repay debt with interest_amount or fee_amount (it is the expense category of those charges)"

	// errChargesTypes is the message for interest_amount / fee_amount sent with a
	// type other than repay_debt.
	errChargesTypes = "is only allowed when type is repay_debt"
)

// ChargesMinor is the interest plus fees of a debt repayment in minor units
// of the transaction currency (0 when there are none).
func (e Transaction) ChargesMinor() int64 {
	var n int64
	if e.InterestAmountMinor != nil {
		n += *e.InterestAmountMinor
	}
	if e.FeeAmountMinor != nil {
		n += *e.FeeAmountMinor
	}
	return n
}

// checkCharges checks the optional interest_amount and fee_amount of a debt
// repayment: plain decimals of 0 or more in the transaction currency. Empty
// or 0 means none. close_account is allowed only on a repay_debt too.
func (v *inputValidator) checkCharges() {
	if v.txn.Type.AllowsCharges() {
		v.txn.CloseAccount = v.in.CloseAccount
	} else if v.in.CloseAccount {
		v.fieldsErr.Add(FieldCloseAccount, errChargesTypes)
	}
	for _, c := range []struct {
		field  string
		raw    DecimalInput
		amount **string
		minor  **int64
	}{
		{FieldInterestAmount, v.in.InterestAmount, &v.txn.InterestAmount, &v.txn.InterestAmountMinor},
		{FieldFeeAmount, v.in.FeeAmount, &v.txn.FeeAmount, &v.txn.FeeAmountMinor},
	} {
		raw := strings.TrimSpace(string(c.raw))
		if raw == "" {
			continue
		}
		if !v.txn.Type.AllowsCharges() {
			v.fieldsErr.Add(c.field, errChargesTypes)
			continue
		}
		if !v.known {
			continue
		}
		minor, err := money.ParseNonNegative(raw, v.exponent)
		if err != nil {
			v.fieldsErr.AddErr(c.field, err)
			continue
		}
		if minor == 0 {
			continue
		}
		amt := money.FormatAmount(minor, v.exponent)
		*c.amount, *c.minor = &amt, &minor
	}
}
