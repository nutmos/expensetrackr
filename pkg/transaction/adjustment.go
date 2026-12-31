package transaction

import (
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// Direction is the sign of a balance adjustment.
type Direction string

const (
	Increase Direction = "increase"
	Decrease Direction = "decrease"
)

const (
	// ErrAdjustmentType is the field message for an attempt to create a
	// balance_adjustment, or turn another transaction into one, through
	// POST/PUT /api/transactions.
	ErrAdjustmentType = "balance_adjustment transactions are created automatically when a balance amount is edited (PUT /api/balances/:uid); they cannot be created here, and other transactions cannot be turned into one"

	// ErrAdjustmentTypeChange is the field message for a PUT that tries to give
	// an existing balance_adjustment another type.
	ErrAdjustmentTypeChange = "a balance adjustment keeps type balance_adjustment (omit type or send balance_adjustment); delete it and record a new transaction instead"

	// ErrBeginningBalanceType is the field message for an attempt to create a
	// beginning_balance, or turn another transaction into one, through
	// POST/PUT /api/transactions.
	ErrBeginningBalanceType = "beginning_balance transactions are created automatically when a balance is created (POST /api/balances); they cannot be created here, and other transactions cannot be turned into one"

	// ErrBeginningBalanceTypeChange is the field message for a PUT that tries to
	// give an existing beginning_balance another type.
	ErrBeginningBalanceTypeChange = "a beginning balance keeps type beginning_balance (omit type or send beginning_balance)"

	// ErrBeginningBalanceMove is the balance_uid message for a PUT that tries to
	// move a beginning balance to another balance.
	ErrBeginningBalanceMove = "a beginning balance belongs to the balance it was created with and cannot be moved to another balance"
)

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

// checkDirection checks adjustment_direction: required for a type that has
// one (Type.HasDirection), not allowed for the others.
func (v *inputValidator) checkDirection() {
	var dir Direction
	if v.in.AdjustmentDirection != nil {
		dir = Direction(helper.Normalize(*v.in.AdjustmentDirection))
	}
	if !v.okType || !v.txn.Type.HasDirection() {
		if dir != "" {
			v.fieldsErr.Add(FieldAdjustmentDirection, "is only allowed when editing a balance_adjustment or beginning_balance")
		}
		return
	}
	switch dir {
	case "":
		v.fieldsErr.Add(FieldAdjustmentDirection, "is required for "+withArticle(v.txn.Type)+" (increase or decrease)")
	case Increase, Decrease:
		v.txn.AdjustmentDirection = &dir
	default:
		v.fieldsErr.Add(FieldAdjustmentDirection, "must be increase or decrease")
	}
}
