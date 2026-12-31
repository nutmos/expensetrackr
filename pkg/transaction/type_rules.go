package transaction

import (
	"strings"

	"github.com/nutmos/expensetrackr/pkg/helper"
)

// Type is the direction of a transaction. The amount is always positive.
type Type string

const (
	Expense  Type = "expense"
	Income   Type = "income"
	Transfer Type = "transfer"
	// AssetPurchase ("Asset Purchase") moves money from a payment account or
	// credit card (balance_uid, affected like an expense) into an other_asset
	// balance (to_balance_uid, value up). It may carry an optional expense
	// category; it is not counted as an expense or income.
	AssetPurchase Type = "asset_purchase"
	// ReturnOnInvestment ("Return on Investment") is investment income such
	// as a dividend or interest payment. It behaves like income: it credits
	// a payment account or credit card (balance_uid) and may carry an income
	// category. It must link the other_asset it came from (to_balance_uid);
	// that asset's value is not changed.
	ReturnOnInvestment Type = "return_on_investment"
	// RepayDebt ("Repay Debt") pays down a liability: money leaves a
	// payment_account (balance_uid, balance down) and the debt of a
	// credit_card or other_liability (to_balance_uid) goes down by the same
	// amount, in the same currency. Like a transfer it has no category and is
	// not counted as an expense or income. With close_account the repaid
	// balance is hidden when the transaction is saved.
	RepayDebt Type = "repay_debt"
	// AssetSale ("Asset Sale") sells all or part of an other_asset
	// (to_balance_uid): its value goes down by amount (the principal). The
	// proceeds, amount + gain_loss, are received by a payment account or
	// credit card (balance_uid), like income. Only the gain or loss is
	// counted as income or expense, under an optional income (gain) or
	// expense (loss) category. With entire_asset_sale the asset balance is
	// hidden when the transaction is saved.
	AssetSale Type = "asset_sale"
	// BalanceAdjustment ("Balance Adjustment") is recorded automatically when
	// a balance's amount is edited by hand (PUT /api/balances/:uid); the edit
	// itself sets the new value. It cannot be created through the
	// transactions API, but it can be edited (amount, direction, balance,
	// date, note) and deleted like any other transaction: deleting it
	// reverts its change and editing it moves the balance(s) by the
	// difference. Its effect is on the balance's amount as shown: increase
	// raises an asset's balance or a liability's debt.
	BalanceAdjustment Type = "balance_adjustment"
	// BeginningBalance ("Beginning Balance") is the amount a balance started
	// with. The server records exactly one per balance when the balance is
	// created (POST /api/balances); it cannot be created through the
	// transactions API and cannot be deleted (it goes only with its balance).
	// It can be edited like a balance adjustment (amount, direction, date,
	// note; not its balance), which moves the balance by the difference. Its
	// amount may be 0; direction decrease means a starting amount below zero.
	// It is always the balance's earliest transaction: recording a
	// transaction dated before it moves it back to that transaction's date
	// and time.
	BeginningBalance Type = "beginning_balance"
)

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

// ServerRecorded reports whether transactions of this type are written only
// by the server (balance_adjustment, beginning_balance): they cannot be
// created through the transactions API, and no transaction changes type to
// or from them.
func (t Type) ServerRecorded() bool { return t == BalanceAdjustment || t == BeginningBalance }

// CanBePlanned reports whether a transaction of this type may have status
// planned: every type a user can enter. The server records the others about
// a balance as it is now.
func (t Type) CanBePlanned() bool { return !t.ServerRecorded() }

// HasDirection reports whether the type carries adjustment_direction
// (balance_adjustment, beginning_balance).
func (t Type) HasDirection() bool { return t.ServerRecorded() }

// HasDestination reports whether the type uses to_balance_uid (transfer,
// asset_purchase, return_on_investment, asset_sale and repay_debt).
func (t Type) HasDestination() bool {
	return t == Transfer || t == AssetPurchase || t == ReturnOnInvestment || t == AssetSale || t == RepayDebt
}

// NeedsCategory reports whether a new or edited transaction of this type must
// have a category: every type except transfer, repay_debt, asset_sale (whose
// category is optional), balance_adjustment and beginning_balance (which may
// not have one). Transactions saved before categories were required may still
// have none.
func (t Type) NeedsCategory() bool {
	return t != Transfer && t != RepayDebt && t != AssetSale && !t.ServerRecorded()
}

// AllowsForeignAmount reports whether a transaction of this type may record
// a foreign-currency amount (foreign_amount / foreign_currency): the types
// that spend or receive money (expense, income, asset_purchase,
// return_on_investment). Transfers have their own cross-currency fields
// (to_amount / to_currency) that do move balances.
func (t Type) AllowsForeignAmount() bool {
	return t == Expense || t == Income || t == AssetPurchase || t == ReturnOnInvestment
}

// AllowsSplits reports whether a transaction of this type may be split
// into parts with their own categories: expense and income only.
func (t Type) AllowsSplits() bool { return t == Expense || t == Income }

// AllowsCharges reports whether a transaction of this type may record debt
// charges (interest_amount / fee_amount) and close_account: repay_debt only.
func (t Type) AllowsCharges() bool { return t == RepayDebt }

// AllowsSaleResult reports whether a transaction of this type may record a
// gain/loss and entire_asset_sale: asset_sale only.
func (t Type) AllowsSaleResult() bool { return t == AssetSale }

// withArticle is the type in words with its article, for messages: "an asset
// purchase", "a transfer".
func withArticle(t Type) string {
	return article(t) + " " + strings.ReplaceAll(string(t), "_", " ")
}

// article is "an" before the vowel-initial type names, else "a".
func article(t Type) string {
	if strings.ContainsRune("aeiou", rune(string(t)[0])) {
		return "an"
	}
	return "a"
}
