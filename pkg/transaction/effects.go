package transaction

// Effect is the change one transaction makes to one balance, as a signed
// change in the balance's *value*: for an asset (payment_account,
// other_asset) value is its balance; for a liability (credit_card,
// other_liability) value is minus its debt. So a positive delta raises an
// asset's balance or lowers a liability's debt, and a negative delta lowers an
// asset's balance or raises a liability's debt.
//
// Sign rules (amount is always > 0):
//
//	expense   balance_uid      value -= amount  (asset balance down / card debt up)
//	income    balance_uid      value += amount  (asset balance up / card debt down;
//	                           a rebate larger than the debt leaves the card in credit)
//	transfer  balance_uid      value -= amount  (source: asset down / liability debt up)
//	          to_balance_uid   value += amount  (destination: asset up / liability debt down;
//	                           to_amount in to_currency for a cross-currency transfer)
//	asset_purchase balance_uid value -= amount  (source account down / card debt up, like an expense)
//	          to_balance_uid   value += amount  (destination other_asset up)
//	return_on_investment balance_uid value += amount (like income: account up / card debt down)
//	          to_balance_uid   none             (linked other_asset; link only, value unchanged)
//	repay_debt balance_uid     value -= amount + interest_amount + fee_amount
//	                           (payment_account balance down by everything paid)
//	          to_balance_uid   value += amount  (credit_card / other_liability debt down by
//	                           the principal only; overpaying leaves it in credit)
//	asset_sale balance_uid     value += amount + gain_loss (proceeds received, like income)
//	          to_balance_uid   value -= amount  (sold other_asset down by the principal)
//	balance_adjustment balance_uid amount ±= amount (ByAmount: increase raises an asset's
//	                           balance or a liability's debt; decrease lowers it)
//	beginning_balance balance_uid amount ±= amount (ByAmount, like balance_adjustment;
//	                           amount may be 0)
type Effect struct {
	BalanceUID UID
	Field      string // FieldBalanceUID or FieldToBalanceUID (for error messages)
	Delta      int64  // signed value change in minor units of Currency
	Currency   string // currency of Delta ("" = the transaction currency)
	// ByAmount means Delta changes the balance's amount as shown (balance
	// of an asset, debt of a liability) instead of its value; the value
	// change is -Delta for a liability. Only balance adjustments and
	// beginning balances use it,
	// since the transaction alone does not know the balance's kind.
	ByAmount bool
}

// ValueDelta is the change e makes to the value of a balance of kind
// liability (true) or asset (false). See Effect.ByAmount.
func (e Effect) ValueDelta(liability bool) int64 {
	if e.ByAmount && liability {
		return -e.Delta
	}
	return e.Delta
}

// DestinationCurrency is the currency the destination balance moves in:
// to_currency for a cross-currency transfer, else the transaction currency.
func (e Transaction) DestinationCurrency() string {
	if e.ToCurrency != nil {
		return *e.ToCurrency
	}
	return e.Currency
}

// Effects returns the balance changes of e, in order (source first).
func (e Transaction) Effects() []Effect {
	amt := e.AmountMinor
	switch e.Type {
	case BalanceAdjustment, BeginningBalance:
		if e.AdjustmentDirection != nil && *e.AdjustmentDirection == Decrease {
			amt = -amt
		}
		return []Effect{{BalanceUID: e.BalanceUID, Field: FieldBalanceUID, Delta: amt, ByAmount: true}}
	case Income, ReturnOnInvestment: // ROI: the linked asset is not moved
		return []Effect{{BalanceUID: e.BalanceUID, Field: FieldBalanceUID, Delta: amt}}
	case AssetSale:
		// The account receives the proceeds (principal + gain, or principal
		// - loss); the sold asset goes down by the principal only.
		out := []Effect{{BalanceUID: e.BalanceUID, Field: FieldBalanceUID, Delta: amt + e.GainLossValue()}}
		if e.ToBalanceUID != nil {
			out = append(out, Effect{BalanceUID: *e.ToBalanceUID, Field: FieldToBalanceUID, Delta: -amt})
		}
		return out
	case Transfer, AssetPurchase, RepayDebt:
		// repay_debt: the account also pays the interest and fees; only the
		// principal (amount) reduces the debt.
		out := []Effect{{BalanceUID: e.BalanceUID, Field: FieldBalanceUID, Delta: -(amt + e.ChargesMinor())}}
		if e.ToBalanceUID != nil {
			to := amt
			if e.ToAmountMinor != nil {
				to = *e.ToAmountMinor // cross-currency transfer: in to_currency
			}
			out = append(out, Effect{BalanceUID: *e.ToBalanceUID, Field: FieldToBalanceUID, Delta: to, Currency: e.DestinationCurrency()})
		}
		return out
	default: // expense ("" is treated as expense, as elsewhere)
		return []Effect{{BalanceUID: e.BalanceUID, Field: FieldBalanceUID, Delta: -amt}}
	}
}
