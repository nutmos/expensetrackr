// Package transaction holds the domain model and input validation.
package transaction

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// ParseTimestamp parses a strict RFC 3339 / ISO 8601 date-time that carries an
// explicit UTC offset ("Z" or "+08:00"). Values without an offset are rejected.
func ParseTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("is required")
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, errors.New("must be an RFC 3339 / ISO 8601 date-time with a timezone offset, e.g. 2026-10-06T21:06:00+08:00")
	}
	return t, nil
}

// normalizeType trims and lower-cases a type as sent by a client.
func normalizeType(s string) Type { return Type(helper.Normalize(s)) }

// ParseType normalizes a type a client may write; empty means Expense
// (backward compat). balance_adjustment and beginning_balance are not
// accepted (see ParseFilterType).
func ParseType(s string) (Type, bool) {
	switch t := normalizeType(s); t {
	case "":
		return Expense, true
	case Expense, Income, Transfer, AssetPurchase, ReturnOnInvestment, AssetSale, RepayDebt:
		return t, true
	}
	return "", false
}

// ParseFilterType parses a list filter type: any stored type, including
// balance_adjustment and beginning_balance. Empty is not valid here (the
// caller skips the filter).
func ParseFilterType(s string) (Type, bool) {
	switch t := normalizeType(s); t {
	case Expense, Income, Transfer, AssetPurchase, ReturnOnInvestment, AssetSale, RepayDebt, BalanceAdjustment, BeginningBalance:
		return t, true
	}
	return "", false
}

// IsPayableType reports whether a balance of this type can be used as a payment
// account on a transaction (payment accounts and credit cards only).
func IsPayableType(t balance.Type) bool {
	return t == balance.TypePaymentAccount || t == balance.TypeCreditCard
}

// SourceAllowed reports whether a balance type may be used as balance_uid for
// a transaction type:
//   - expense:  payment_account, credit_card (money is spent from it)
//   - income:   payment_account, credit_card (money received / cash rebate
//     credited back; other_asset and other_liability are not receivers)
//   - transfer: any balance type (source of the move)
//   - asset_purchase: payment_account, credit_card (money is spent from it)
//   - return_on_investment: payment_account, credit_card (the return is
//     received there; the linked other_asset is not a receiver)
//   - asset_sale: payment_account, credit_card (the proceeds are received
//     there; the sold other_asset is to_balance_uid)
//   - repay_debt: payment_account only (the money that pays the debt)
//   - balance_adjustment: any balance type (the adjusted balance)
//   - beginning_balance: any balance type (the balance it starts)
func SourceAllowed(tt Type, bt balance.Type) bool {
	if tt.ServerRecorded() {
		return bt.Valid()
	}

	switch tt {
	case Transfer:
		return bt.Valid()
	case RepayDebt:
		return bt == balance.TypePaymentAccount
	case Expense, Income, AssetPurchase, ReturnOnInvestment, AssetSale:
		return IsPayableType(bt)
	}
	return false
}

const (
	errSourceExpense       = "must refer to a payment_account or credit_card balance"
	errSourceIncome        = "must refer to a payment_account or credit_card balance (income)"
	errSourceAssetPurchase = "must refer to a payment_account or credit_card balance (asset purchase source)"
	errSourceROI           = "must refer to a payment_account or credit_card balance (return on investment)"
	errSourceAssetSale     = "must refer to a payment_account or credit_card balance (the account the sale proceeds are received in)"
	errSourceRepayDebt     = "must refer to a payment_account balance (the account the repayment is paid from)"
	errSourceGeneric       = "must refer to an existing balance"
)

var sourceRuleMap = map[Type]string{
	Expense:            errSourceExpense,
	Income:             errSourceIncome,
	AssetPurchase:      errSourceAssetPurchase,
	ReturnOnInvestment: errSourceROI,
	AssetSale:          errSourceAssetSale,
	RepayDebt:          errSourceRepayDebt,
}

func sourceRule(tt Type) string {
	if errMap, ok := sourceRuleMap[tt]; ok {
		return errMap
	}
	return errSourceGeneric
}

// DestinationAllowed reports whether a balance type may be used as
// to_balance_uid: any type for a transfer (e.g. paying a credit card, saving
// into an other asset, repaying a loan), only other_asset for an asset
// purchase, for the investment a return on investment is tied to and for the
// asset sold by an asset sale, and only a liability (credit_card,
// other_liability) for a debt repayment.
func DestinationAllowed(tt Type, bt balance.Type) bool {
	switch tt {
	case Transfer:
		return bt.Valid()
	case AssetPurchase, ReturnOnInvestment, AssetSale:
		return bt == balance.TypeOtherAsset
	case RepayDebt:
		return bt == balance.TypeCreditCard || bt == balance.TypeOtherLiability
	}
	return false
}

// Validate checks the input and returns a normalized Transaction (without ID,
// CreatedAt, or Account). Account is filled later by AttachPaymentBalance once
// the balance_uid has been resolved against the store. Type
// balance_adjustment and beginning_balance are rejected (see
// ValidateAdjustment and ValidateBeginningBalance).
func (in CreateInput) Validate() (Transaction, error) {
	return in.validate("")
}

// ValidateAdjustment checks a PUT body for an existing balance_adjustment:
// type must be omitted or balance_adjustment, adjustment_direction is
// required, balance_uid may name any balance, and to_balance_uid,
// category_uid, to_amount/to_currency, foreign_amount/foreign_currency and
// import_ref are not allowed.
func (in CreateInput) ValidateAdjustment() (Transaction, error) {
	if t := normalizeType(in.Type); t != "" && t != BalanceAdjustment {
		return Transaction{}, validate.NewFieldError(FieldType, ErrAdjustmentTypeChange)
	}
	in.Type = string(BalanceAdjustment)
	return in.validate(BalanceAdjustment)
}

// ValidateBeginningBalance checks a PUT body for an existing
// beginning_balance: like ValidateAdjustment, except that type must be
// omitted or beginning_balance and the amount may be 0. Whether balance_uid
// is still the beginning balance's own balance is checked by the caller,
// which knows the stored row.
func (in CreateInput) ValidateBeginningBalance() (Transaction, error) {
	if t := normalizeType(in.Type); t != "" && t != BeginningBalance {
		return Transaction{}, validate.NewFieldError(FieldType, ErrBeginningBalanceTypeChange)
	}
	in.Type = string(BeginningBalance)
	return in.validate(BeginningBalance)
}

// validate checks the input. fixed is "" for an ordinary transaction (which
// may not be a server-recorded type), or the server-recorded type of the
// transaction being edited (BalanceAdjustment, BeginningBalance).
func (in CreateInput) validate(fixed Type) (Transaction, error) {
	fieldsErr := validate.Fields{}
	var txn Transaction

	// cur is the normalized currency even when it is invalid, so later checks
	// (validateForeign) compare against what the user sent.
	cur := money.NormalizeCode(in.Currency)
	fieldsErr.AddErr(FieldCurrency, txn.SetCurrency(in.Currency))
	exponent, known := money.MinorUnits(cur)

	// With splits, amount may be omitted: it is their sum (validateSplits).
	splitAmount := len(in.Splits) > 0 && strings.TrimSpace(string(in.Amount)) == ""
	if splitAmount { // Do Nothing
	} else if known {
		parse := money.ParseAmount
		if fixed == BeginningBalance {
			parse = money.ParseNonNegative // a balance may start at 0
		} else if fixed == "" && normalizeType(in.Type) == AssetSale {
			// The principal of an asset sale may be 0 (issue #257): the
			// whole principal was already recovered, so all of the
			// proceeds are a gain (checked in validateSaleResult).
			parse = money.ParseNonNegative
		}
		minor, err := parse(string(in.Amount), exponent)
		if err != nil {
			fieldsErr.AddErr(FieldAmount, err)
		} else {
			txn.AmountMinor = minor
			txn.Amount = money.FormatAmount(minor, exponent)
		}
	} else if strings.TrimSpace(string(in.Amount)) == "" {
		fieldsErr.Add(FieldAmount, "is required")
	}

	okType, typeErr := txn.SetType(in.Type, fixed)
	fieldsErr.AddErr(FieldType, typeErr)
	tt := txn.Type

	fieldsErr.AddErr(FieldBalanceUID, txn.SetBalanceUID(in.BalanceUID))

	// to_balance_uid is only checked once the type is known.
	if okType {
		fieldsErr.AddErr(FieldToBalanceUID, txn.SetToBalanceUID(in.ToBalanceUID, txn.Type))
	}

	// Splits; checked before the category, which a split transaction may
	// not have (each split has its own).
	if okType || len(in.Splits) > 0 {
		validateSplits(in, tt, okType, exponent, known, splitAmount, fieldsErr, &txn)
	}

	// Interest and fees of a debt repayment; checked before the category,
	// which a repayment may only have when it has charges.
	if okType {
		validateCharges(in, tt, exponent, known, fieldsErr, &txn)
		validateSaleResult(in, tt, exponent, known, fieldsErr, &txn)
	}

	// A category is required for every type but transfer, repay_debt and
	// asset_sale. A transfer may not have one; a repay_debt may have an
	// expense category for its interest and fees only when it has some; an
	// asset_sale may have one for its gain or loss only when it has one. A
	// balance_adjustment or beginning_balance may not have one.
	cat := common_type.NormalizeUID(in.CategoryUID)
	if len(in.Splits) > 0 {
		if cat != "" {
			fieldsErr.Add(FieldCategoryUID, errSplitCategory)
		}
	} else if cat == "" {
		if okType && tt.NeedsCategory() {
			fieldsErr.Add(FieldCategoryUID, "is required for "+article(tt)+" "+strings.ReplaceAll(string(tt), "_", " "))
		}
	} else if okType && tt == RepayDebt && txn.ChargesMinor() == 0 {
		if !fieldsErr.Has(FieldInterestAmount) {
			if !fieldsErr.Has(FieldFeeAmount) {
				fieldsErr.Add(FieldCategoryUID, errRepayCategory)
			}
		}
	} else if okType && tt == AssetSale && txn.GainLossValue() == 0 {
		if !fieldsErr.Has(FieldGainLoss) {
			fieldsErr.Add(FieldCategoryUID, errSaleCategory)
		}
	} else if okType && !tt.NeedsCategory() && tt != RepayDebt && tt != AssetSale {
		fieldsErr.Add(FieldCategoryUID, "is not allowed for "+article(tt)+" "+strings.ReplaceAll(string(tt), "_", " "))
	} else if !cat.Valid() {
		fieldsErr.Add(FieldCategoryUID, "must be a UUID (the uid of a category)")
	} else {
		txn.CategoryUID = &cat
	}

	if t, err := ParseTimestamp(in.SpentAt); err != nil {
		fieldsErr.AddErr(FieldSpentAt, err)
	} else {
		txn.SpentTime = t
		txn.SpentAt = t.Truncate(time.Second).Format(time.RFC3339)
	}

	if okType && tt != Transfer {
		if strings.TrimSpace(string(in.ToAmount)) != "" {
			fieldsErr.Add(FieldToAmount, "is only allowed when type is transfer")
		}
		if strings.TrimSpace(in.ToCurrency) != "" {
			fieldsErr.Add(FieldToCurrency, "is only allowed when type is transfer")
		}
	}

	if okType {
		validateForeign(in, tt, cur, fieldsErr, &txn)
	}

	dir := ""
	if in.AdjustmentDirection != nil {
		dir = helper.Normalize(*in.AdjustmentDirection)
	}
	if !tt.HasDirection() || !okType {
		if dir != "" {
			fieldsErr.Add(FieldAdjustmentDirection, "is only allowed when editing a balance_adjustment or beginning_balance")
		}
	} else if dir == "" {
		fieldsErr.Add(FieldAdjustmentDirection, "is required for "+article(tt)+" "+strings.ReplaceAll(string(tt), "_", " ")+" (increase or decrease)")
	} else if dir != string(Increase) && dir != string(Decrease) {
		fieldsErr.Add(FieldAdjustmentDirection, "must be increase or decrease")
	} else {
		d := Direction(dir)
		txn.AdjustmentDirection = &d
	}

	// An omitted status stays "" until ResolveStatus.
	if in.Status != nil {
		if st := Status(helper.Normalize(*in.Status)); st != "" && !st.Valid() {
			fieldsErr.Add(FieldStatus, fmt.Sprintf("must be one of: %s, %s", Posted, Planned))
		} else if st == Planned && okType && !tt.CanBePlanned() {
			fieldsErr.Add(FieldStatus, "cannot be planned for "+article(tt)+" "+strings.ReplaceAll(string(tt), "_", " "))
		} else {
			txn.Status = st
		}
	}

	var msg string
	txn.Note, msg = validate.Text(in.Note, false, MaxNoteLen)
	fieldsErr.Add(FieldNote, msg)

	// A nil ImportRef means none (create) / keep the stored ref (PUT).
	if in.ImportRef != nil {
		if ref := strings.TrimSpace(*in.ImportRef); ref != "" {
			if tt.ServerRecorded() {
				fieldsErr.Add(FieldImportRef, "is not allowed for "+article(tt)+" "+strings.ReplaceAll(string(tt), "_", " "))
			} else if msg := validate.TooLong(ref, MaxImportRefLen); msg != "" {
				fieldsErr.Add(FieldImportRef, msg)
			} else if strings.ContainsFunc(ref, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				fieldsErr.Add(FieldImportRef, "must not contain control characters")
			} else {
				txn.ImportRef = &ref
			}
		}
	}

	if err := fieldsErr.Err(); err != nil {
		return Transaction{}, err
	}
	return txn, nil
}

// ResolveStatus fills e.Status and e.AutoPost from in, a validated request, and
// prev, the stored transaction on PUT (nil on create). Call it before
// ConvertTransfer, which needs to know whether e is being posted.
func (e *Transaction) ResolveStatus(in CreateInput, prev *Transaction) {
	if e.Status == "" {
		e.Status = Posted
		if prev != nil {
			e.Status = prev.Status
		}
	}
	if e.Status != Planned {
		e.AutoPost = false
	} else if in.AutoPost != nil {
		e.AutoPost = *in.AutoPost
	} else {
		e.AutoPost = prev == nil || prev.Status != Planned || prev.AutoPost
	}
}

// errForeignTypes is the message for foreign_amount / foreign_currency sent
// with a type that does not allow them.
const errForeignTypes = "is only allowed when type is expense, income, asset_purchase or return_on_investment"

// validateForeign checks the optional foreign-currency amount: both fields or
// neither, a known currency other than the transaction currency, and an
// amount > 0 with at most that currency's minor digits. Problems are added to
// fieldsErr; a valid pair is set on exp.
func validateForeign(in CreateInput, tt Type, cur string, fieldsErr validate.Fields, exp *Transaction) {
	rawAmt := strings.TrimSpace(string(in.ForeignAmount))
	fc := money.NormalizeCode(in.ForeignCurrency)
	if rawAmt == "" && fc == "" {
		return
	}
	if !tt.AllowsForeignAmount() {
		if rawAmt != "" {
			fieldsErr.Add(FieldForeignAmount, errForeignTypes)
		}
		if fc != "" {
			fieldsErr.Add(FieldForeignCurrency, errForeignTypes)
		}
		return
	}
	if fc == "" {
		fieldsErr.Add(FieldForeignCurrency, "is required when foreign_amount is set")
		return
	}
	_, exponent, msg := money.ParseCurrency(in.ForeignCurrency)
	known := msg == ""
	if !known {
		fieldsErr.Add(FieldForeignCurrency, msg)
	} else if fc == cur {
		fieldsErr.Add(FieldForeignCurrency,
			"must differ from currency (omit foreign_amount and foreign_currency for a transaction in its own currency)")
	}
	if rawAmt == "" {
		fieldsErr.Add(FieldForeignAmount, "is required when foreign_currency is set")
		return
	}
	if !known {
		return
	}
	minor, err := money.ParseAmount(rawAmt, exponent)
	if err != nil {
		fieldsErr.AddErr(FieldForeignAmount, err)
		return
	}
	if fc == cur {
		return
	}
	amt := money.FormatAmount(minor, exponent)
	exp.ForeignAmountMinor, exp.ForeignAmount, exp.ForeignCurrency = &minor, &amt, &fc
}

const (
	// errSplitCategory is the category_uid message for a split transaction.
	errSplitCategory = "is not allowed with splits (each split has its own category_uid)"

	// errSplitTypes is the splits message for a type that cannot be split.
	errSplitTypes = "are only allowed when type is expense or income"
)

// validateSplits checks the optional splits of an expense or income:
// MinSplits..MaxSplits items, each with an amount > 0 in the transaction
// currency (exponent; known is false for an unknown currency, already
// reported), a category_uid and an optional note. The transaction amount is
// their sum: when it was omitted (splitAmount) it is set from them, else it
// must equal it. Problems are added to fieldsErr under "splits" or
// "splits[i].<field>"; valid splits are set on exp.
func validateSplits(in CreateInput, tt Type, okType bool, exponent int, known, splitAmount bool, fieldsErr validate.Fields, exp *Transaction) {
	if len(in.Splits) == 0 {
		return
	}
	if okType && !tt.AllowsSplits() {
		fieldsErr.Add(FieldSplits, errSplitTypes)
		return
	}
	if len(in.Splits) < MinSplits {
		fieldsErr.Add(FieldSplits,
			fmt.Sprintf("must have at least %d items (for a single amount, send amount and category_uid instead)", MinSplits))
		return
	}
	if len(in.Splits) > MaxSplits {
		fieldsErr.Add(FieldSplits, fmt.Sprintf("must have at most %d items", MaxSplits))
		return
	}
	splits := make([]Split, len(in.Splits))
	var sum int64
	ok := true
	for i, sp := range in.Splits {
		key := func(f string) string { return fmt.Sprintf("%s[%d].%s", FieldSplits, i, f) }
		if known {
			minor, err := money.ParseAmount(string(sp.Amount), exponent)
			if err != nil {
				fieldsErr.AddErr(key(FieldAmount), err)
				ok = false
			} else if sum > math.MaxInt64-minor {
				fieldsErr.Add(FieldSplits, "the sum of the split amounts is out of range")
				ok = false
			} else {
				sum += minor
				splits[i].AmountMinor = minor
				splits[i].Amount = money.FormatAmount(minor, exponent)
			}
		} else if strings.TrimSpace(string(sp.Amount)) == "" {
			fieldsErr.Add(key(FieldAmount), "is required")
			ok = false
		}
		cat := common_type.NormalizeUID(sp.CategoryUID)
		if cat == "" {
			fieldsErr.Add(key(FieldCategoryUID), "is required")
			ok = false
		} else if !cat.Valid() {
			fieldsErr.Add(key(FieldCategoryUID), "must be a UUID (the uid of a category)")
			ok = false
		}
		splits[i].CategoryUID = cat
		note, msg := validate.Text(sp.Note, false, MaxSplitNoteLen)
		if msg != "" {
			fieldsErr.Add(key(FieldNote), msg)
			ok = false
		}
		splits[i].Note = note
	}
	if !ok || !known {
		return
	}
	if splitAmount {
		exp.AmountMinor = sum
		exp.Amount = money.FormatAmount(sum, exponent)
	} else if !fieldsErr.Has(FieldAmount) && exp.AmountMinor != sum {
		fieldsErr.Add(FieldAmount,
			fmt.Sprintf("must equal the sum of the split amounts (%s), or be omitted", money.FormatAmount(sum, exponent)))
		return
	}
	exp.Splits = splits
}

const (
	// errRepayCategory is the category_uid message for a repay_debt without
	// interest or fees.
	errRepayCategory = "is only allowed for a repay debt with interest_amount or fee_amount (it is the expense category of those charges)"

	// errChargesTypes is the message for interest_amount / fee_amount sent with a
	// type other than repay_debt.
	errChargesTypes = "is only allowed when type is repay_debt"
)

// validateCharges checks the optional interest_amount and fee_amount of a
// debt repayment: plain decimals of 0 or more in the transaction currency
// (exponent; known is false for an unknown currency, already reported).
// Empty or 0 means none. close_account is allowed only on a repay_debt too.
// Problems are added to fieldsErr; positive values are set on exp.
func validateCharges(in CreateInput, tt Type, exponent int, known bool, fieldsErr validate.Fields, exp *Transaction) {
	if tt.AllowsCharges() {
		exp.CloseAccount = in.CloseAccount
	} else if in.CloseAccount {
		fieldsErr.Add(FieldCloseAccount, errChargesTypes)
	}
	for _, c := range []struct {
		field  string
		raw    DecimalInput
		amount **string
		minor  **int64
	}{
		{FieldInterestAmount, in.InterestAmount, &exp.InterestAmount, &exp.InterestAmountMinor},
		{FieldFeeAmount, in.FeeAmount, &exp.FeeAmount, &exp.FeeAmountMinor},
	} {
		raw := strings.TrimSpace(string(c.raw))
		if raw == "" {
			continue
		}
		if !tt.AllowsCharges() {
			fieldsErr.Add(c.field, errChargesTypes)
			continue
		}
		if !known {
			continue
		}
		minor, err := money.ParseNonNegative(raw, exponent)
		if err != nil {
			fieldsErr.AddErr(c.field, err)
			continue
		}
		if minor == 0 {
			continue
		}
		amt := money.FormatAmount(minor, exponent)
		*c.amount, *c.minor = &amt, &minor
	}
}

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

// validateSaleResult checks the optional gain_loss and entire_asset_sale of
// an asset sale: gain_loss is a signed plain decimal in the transaction
// currency (exponent; known is false for an unknown currency, already
// reported), empty or 0 meaning neither gain nor loss, and the proceeds
// (amount + gain_loss) may not be negative: a loss is at most the principal.
// A principal of 0 (the asset's principal was already recovered) needs a
// gain: the whole proceeds are then profit (issue #257).
// Problems are added to fieldsErr; valid values are set on exp.
func validateSaleResult(in CreateInput, tt Type, exponent int, known bool, fieldsErr validate.Fields, exp *Transaction) {
	raw := strings.TrimSpace(string(in.GainLoss))
	if !tt.AllowsSaleResult() {
		if raw != "" {
			fieldsErr.Add(FieldGainLoss, errSaleTypes)
		}
		if in.EntireAssetSale {
			fieldsErr.Add(FieldEntireAssetSale, errSaleTypes)
		}
		return
	}
	exp.EntireAssetSale = in.EntireAssetSale
	badAmount := fieldsErr.Has(FieldAmount)
	zeroPrincipal := !badAmount && known && strings.TrimSpace(string(in.Amount)) != "" && exp.AmountMinor == 0
	if raw == "" || !known {
		if zeroPrincipal {
			fieldsErr.Add(FieldGainLoss, errSaleZeroPrincipal)
		}
		return
	}
	minor, err := money.ParseSigned(raw, exponent)
	if err != nil {
		fieldsErr.AddErr(FieldGainLoss, err)
		return
	}
	if zeroPrincipal && minor <= 0 {
		fieldsErr.Add(FieldGainLoss, errSaleZeroPrincipal)
		return
	}
	if minor == 0 {
		return
	}
	if !badAmount && minor < 0 && -minor > exp.AmountMinor {
		fieldsErr.Add(FieldGainLoss,
			"a loss may not be larger than the principal (amount): the account cannot receive less than 0")
		return
	}
	if minor > 0 && exp.AmountMinor > math.MaxInt64-minor {
		fieldsErr.Add(FieldGainLoss, "amount + gain_loss is out of range")
		return
	}
	amt := money.FormatAmount(minor, exponent)
	exp.GainLoss, exp.GainLossMinor = &amt, &minor
}

// AttachPaymentBalance checks that b is allowed as balance_uid for e.Type and
// copies its name into Account as a denormalized snapshot. Call after
// Validate, once the uid has been loaded from the store.
func (e *Transaction) AttachPaymentBalance(b balance.Balance) error {
	tt := e.Type
	if tt == "" {
		tt = Expense
	}
	if b.UID == "" || !SourceAllowed(tt, b.Type) {
		return validate.NewFieldError(FieldBalanceUID, sourceRule(tt))
	}
	if e.BalanceUID != "" && !e.BalanceUID.Matches(b.UID.String()) {
		return validate.NewFieldError(FieldBalanceUID, "does not match the resolved balance")
	}
	e.BalanceUID = b.UID
	e.Account = b.Name
	return nil
}

const (
	errDestAssetPurchase = "must refer to an other_asset balance (asset purchase destination)"
	errDestROI           = "must refer to an other_asset balance (the investment this return is tied to)"
	errDestAssetSale     = "must refer to an other_asset balance (the asset being sold)"
	errDestRepayDebt     = "must refer to a credit_card or other_liability balance (the debt being repaid)"
	errDestGeneric       = "must refer to an existing balance"
)

var destinationRuleMap = map[Type]string{
	AssetPurchase:      errDestAssetPurchase,
	ReturnOnInvestment: errDestROI,
	AssetSale:          errDestAssetSale,
	RepayDebt:          errDestRepayDebt,
}

// destinationRule is the to_balance_uid message when DestinationAllowed fails.
func destinationRule(tt Type) string {
	if ruleErr, ok := destinationRuleMap[tt]; ok {
		return ruleErr
	}
	return errDestGeneric
}

// errDestTypes is the to_balance_uid message for a type without a destination.
const errDestTypes = "is only allowed when type is transfer, asset_purchase, return_on_investment, asset_sale or repay_debt"

// AttachDestinationBalance checks that b is allowed as to_balance_uid for
// e.Type (see DestinationAllowed) and sets the destination snapshot.
func (e *Transaction) AttachDestinationBalance(b balance.Balance) error {
	if !e.Type.HasDestination() || e.ToBalanceUID == nil {
		return validate.NewFieldError(FieldToBalanceUID, errDestTypes)
	}
	if b.UID == "" || !e.ToBalanceUID.Matches(b.UID.String()) {
		return validate.NewFieldError(FieldToBalanceUID, "does not match any balance")
	}
	if !DestinationAllowed(e.Type, b.Type) {
		return validate.NewFieldError(FieldToBalanceUID, destinationRule(e.Type))
	}
	uid, name := b.UID, b.Name
	e.ToBalanceUID, e.ToAccount = &uid, &name
	return nil
}

// NeedsCategory reports whether a new or edited transaction of this type must
// have a category: every type except transfer, repay_debt, asset_sale (whose
// category is optional), balance_adjustment and beginning_balance (which may
// not have one). Transactions saved before categories were required may still
// have none.
func (t Type) NeedsCategory() bool {
	return t != Transfer && t != RepayDebt && t != AssetSale && !t.ServerRecorded()
}

// article is "an" before the vowel-initial type names, else "a".
func article(t Type) string {
	if strings.ContainsRune("aeiou", rune(string(t)[0])) {
		return "an"
	}
	return "a"
}

// categoryType is the category type a transaction needs: expense for asset
// purchases and for the charges of a debt repayment, income for returns on
// investment, income for the gain and expense for the loss of an asset sale,
// else the type itself.
func (e Transaction) categoryType() string {
	switch e.Type {
	case AssetPurchase, RepayDebt:
		return string(Expense)
	case ReturnOnInvestment:
		return string(Income)
	case AssetSale:
		if e.GainLossValue() < 0 {
			return string(Expense)
		}
		return string(Income)
	}
	return string(e.Type)
}

// AttachSplitCategories checks that every split's category_uid is one of
// cats (the user's categories, by uid) and matches the transaction type
// (expense categories for an expense, income categories for income).
// Problems are reported as "splits[i].category_uid".
func (e *Transaction) AttachSplitCategories(cats map[UID]category.Category) error {
	fieldsErr := validate.Fields{}
	want := e.categoryType()
	for i, sp := range e.Splits {
		key := fmt.Sprintf("%s[%d].%s", FieldSplits, i, FieldCategoryUID)
		c, ok := cats[sp.CategoryUID]
		if !ok {
			fieldsErr.Add(key, "does not match any category")
		} else if string(c.Type) != want {
			fieldsErr.Add(key, fmt.Sprintf("must be an %s category (this one is %s)", want, c.Type))
		} else {
			e.Splits[i].CategoryUID = c.UID
		}
	}
	return fieldsErr.Err()
}

// AttachCategory checks that c is the referenced category and matches the
// transaction type (expense categories for expenses, asset purchases, debt
// repayment charges and asset sale losses, income categories for income,
// returns on investment and asset sale gains). Only the uid is stored on the transaction;
// the name is looked up from the categories table (or GET /api/categories)
// when needed.
func (e *Transaction) AttachCategory(c category.Category) error {
	if e.CategoryUID == nil || c.UID == "" || !e.CategoryUID.Matches(c.UID.String()) {
		return validate.NewFieldError(FieldCategoryUID, "does not match any category")
	}
	want := e.categoryType()
	if string(c.Type) != want {
		return validate.NewFieldError(FieldCategoryUID, fmt.Sprintf("must be an %s category (this one is %s)", want, c.Type))
	}
	uid := c.UID
	e.CategoryUID = &uid
	return nil
}

// SetCurrency sets e.Currency to raw, trimmed and upper-cased, when it is a
// known ISO 4217 code. Otherwise it returns the currency field's problem and
// leaves e unchanged.
func (e *Transaction) SetCurrency(raw string) error {
	cur, _, msg := money.ParseCurrency(raw)
	if msg != "" {
		return errors.New(msg)
	}

	e.Currency = cur
	return nil
}

// SetBalanceUID sets e.BalanceUID to uid, normalized, when it is a valid
// UID. Otherwise it returns the balance_uid field's problem and leaves e
// unchanged.
func (e *Transaction) SetBalanceUID(uid string) error {
	nUID := common_type.NormalizeUID(uid)
	if nUID == "" {
		return errors.New("is required")
	}

	if !nUID.Valid() {
		return errors.New("must be a UUID (the uid of a balance)")
	}
	e.BalanceUID = nUID
	return nil
}

// SetType sets e.Type from the request's type string. When fixedType is
// non-empty (an endpoint that only creates one kind of transaction), it is
// used as is and inType is ignored. Otherwise inType is parsed; the
// system-only balance_adjustment and beginning_balance types and unknown
// types are rejected. The bool reports whether the type was accepted, and is
// false whenever the returned error is non-nil.
func (e *Transaction) SetType(inType string, fixedType Type) (bool, error) {
	tt, okType := ParseType(inType)
	if fixedType != "" {
		e.Type = fixedType
		return true, nil
	}
	e.Type = tt
	switch normalizeType(inType) {
	case BalanceAdjustment:
		return false, errors.New(ErrAdjustmentType)
	case BeginningBalance:
		return false, errors.New(ErrBeginningBalanceType)
	}
	if !okType {
		return false, errors.New("must be one of: expense, income, transfer, asset_purchase, return_on_investment, asset_sale, repay_debt")
	}
	return true, nil
}

// SetToBalanceUID validates uid as the destination balance for a
// transaction of type tt and stores it in e.ToBalanceUID. Types without a
// destination must leave uid empty; types with one require a valid balance
// UUID that differs from e.BalanceUID. Call SetBalanceUID first, because the
// "must differ" check compares against the source balance already set on e.
func (e *Transaction) SetToBalanceUID(uid string, tt Type) error {
	toBal := common_type.NormalizeUID(uid)
	if !tt.HasDestination() {
		if toBal != "" {
			return errors.New(errDestTypes)
		}
		return nil
	}
	if toBal == "" {
		return errors.New("is required for " + article(tt) + " " + strings.ReplaceAll(string(tt), "_", " "))
	}
	if !toBal.Valid() {
		return errors.New("must be a UUID (the uid of a balance)")
	}
	if toBal == e.BalanceUID {
		return errors.New("must differ from balance_uid")
	}
	e.ToBalanceUID = &toBal
	return nil
}
