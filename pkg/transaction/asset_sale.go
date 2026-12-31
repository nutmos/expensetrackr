package transaction

import (
	"math"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/money"
)

const (
	// errSaleCategory is the category_uid message for an asset_sale without a
	// gain or loss.
	errSaleCategory = "is only allowed for an asset sale with a gain_loss other than 0 (it is the income category of a gain or the expense category of a loss)"

	// errSaleTypes is the message for gain_loss / entire_asset_sale sent with a
	// type other than asset_sale.
	errSaleTypes = "is only allowed when type is asset_sale"

	// errSaleZeroPrincipal is the gain_loss message for an asset_sale with a
	// principal (amount) of 0 and no gain.
	errSaleZeroPrincipal = "must be a gain (greater than 0) when the principal (amount) is 0: the whole proceeds are then profit"
)

// GainLossValue is the signed gain (> 0) or loss (< 0) of an asset sale in
// minor units of the transaction currency (0 when there is none).
func (e Transaction) GainLossValue() int64 {
	if e.GainLossMinor == nil {
		return 0
	}
	return *e.GainLossMinor
}

// checkSaleResult checks the optional gain_loss and entire_asset_sale of an
// asset sale: gain_loss is a signed plain decimal in the transaction
// currency, empty or 0 meaning neither gain nor loss, and the proceeds
// (amount + gain_loss) may not be negative: a loss is at most the principal.
// A principal of 0 (the asset's principal was already recovered) needs a
// gain: the whole proceeds are then profit (issue #257).
func (v *inputValidator) checkSaleResult() {
	raw := strings.TrimSpace(string(v.in.GainLoss))
	if !v.txn.Type.AllowsSaleResult() {
		if raw != "" {
			v.fieldsErr.Add(FieldGainLoss, errSaleTypes)
		}
		if v.in.EntireAssetSale {
			v.fieldsErr.Add(FieldEntireAssetSale, errSaleTypes)
		}
		return
	}
	v.txn.EntireAssetSale = v.in.EntireAssetSale
	badAmount := v.fieldsErr.Has(FieldAmount)
	zeroPrincipal := !badAmount && v.known && strings.TrimSpace(string(v.in.Amount)) != "" && v.txn.AmountMinor == 0
	if raw == "" || !v.known {
		if zeroPrincipal {
			v.fieldsErr.Add(FieldGainLoss, errSaleZeroPrincipal)
		}
		return
	}
	minor, err := money.ParseSigned(raw, v.exponent)
	if err != nil {
		v.fieldsErr.AddErr(FieldGainLoss, err)
		return
	}
	if zeroPrincipal && minor <= 0 {
		v.fieldsErr.Add(FieldGainLoss, errSaleZeroPrincipal)
		return
	}
	if minor == 0 {
		return
	}
	if !badAmount && minor < 0 && -minor > v.txn.AmountMinor {
		v.fieldsErr.Add(FieldGainLoss,
			"a loss may not be larger than the principal (amount): the account cannot receive less than 0")
		return
	}
	if minor > 0 && v.txn.AmountMinor > math.MaxInt64-minor {
		v.fieldsErr.Add(FieldGainLoss, "amount + gain_loss is out of range")
		return
	}
	amt := money.FormatAmount(minor, v.exponent)
	v.txn.GainLoss, v.txn.GainLossMinor = &amt, &minor
}
