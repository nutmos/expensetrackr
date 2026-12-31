package transaction

import (
	"errors"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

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
		return errors.New("is required for " + withArticle(tt))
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
