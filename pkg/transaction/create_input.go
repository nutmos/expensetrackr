package transaction

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/helper"
	"github.com/nutmos/expensetrackr/pkg/money"
)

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
		return Transaction{}, fieldError("type", ErrAdjustmentTypeChange)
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
		return Transaction{}, fieldError("type", ErrBeginningBalanceTypeChange)
	}
	in.Type = string(BeginningBalance)
	return in.validate(BeginningBalance)
}

// validate checks the input. fixed is "" for an ordinary transaction (which
// may not be a server-recorded type), or the server-recorded type of the
// transaction being edited (BalanceAdjustment, BeginningBalance).
func (in CreateInput) validate(fixed Type) (Transaction, error) {
	fields := map[string]string{}
	var exp Transaction

	cur := strings.ToUpper(strings.TrimSpace(in.Currency))
	exponent, known := money.MinorUnits(cur)
	if cur == "" {
		fields["currency"] = "is required"
	} else if !known {
		fields["currency"] = fmt.Sprintf("%q is not a recognised ISO 4217 currency code", in.Currency)
	}
	exp.Currency = cur

	if known {
		parse := money.ParseAmount
		if fixed == BeginningBalance {
			parse = money.ParseNonNegative // a balance may start at 0
		}
		minor, err := parse(string(in.Amount), exponent)
		if err != nil {
			fields["amount"] = err.Error()
		} else {
			exp.AmountMinor = minor
			exp.Amount = money.FormatAmount(minor, exponent)
		}
	} else if strings.TrimSpace(string(in.Amount)) == "" {
		fields["amount"] = "is required"
	}

	tt, okType := ParseType(in.Type)
	if fixed != "" {
		tt, okType = fixed, true
	} else if normalizeType(in.Type) == BalanceAdjustment {
		fields["type"] = ErrAdjustmentType
	} else if normalizeType(in.Type) == BeginningBalance {
		fields["type"] = ErrBeginningBalanceType
	} else if !okType {
		fields["type"] = "must be one of: expense, income, transfer, asset_purchase, return_on_investment, asset_sale, repay_debt"
	}
	exp.Type = tt

	uid := common_type.NormalizeUID(in.BalanceUID)

	if uid == "" {
		fields["balance_uid"] = "is required"
	} else if !uid.Valid() {
		fields["balance_uid"] = "must be a UUID (the uid of a balance)"
	}
	exp.BalanceUID = uid

	// to_balance_uid is only checked once the type is known.
	to := common_type.NormalizeUID(in.ToBalanceUID)
	if !okType { // Do Nothing
	} else if !tt.HasDestination() {
		if to != "" {
			fields["to_balance_uid"] = errDestTypes
		}
	} else if to == "" {
		fields["to_balance_uid"] = "is required for " + article(tt) + " " + strings.ReplaceAll(string(tt), "_", " ")
	} else if !to.Valid() {
		fields["to_balance_uid"] = "must be a UUID (the uid of a balance)"
	} else if to == uid {
		fields["to_balance_uid"] = "must differ from balance_uid"
	} else {
		exp.ToBalanceUID = &to
	}

	// Interest and fees of a debt repayment; checked before the category,
	// which a repayment may only have when it has charges.
	if okType {
		validateCharges(in, tt, exponent, known, fields, &exp)
		validateSaleResult(in, tt, exponent, known, fields, &exp)
	}

	// A category is required for every type but transfer, repay_debt and
	// asset_sale. A transfer may not have one; a repay_debt may have an
	// expense category for its interest and fees only when it has some; an
	// asset_sale may have one for its gain or loss only when it has one. A
	// balance_adjustment or beginning_balance may not have one.
	cat := common_type.NormalizeUID(in.CategoryUID)
	if cat == "" {
		if okType && tt.NeedsCategory() {
			fields["category_uid"] = "is required for " + article(tt) + " " + strings.ReplaceAll(string(tt), "_", " ")
		}
	} else if okType && tt == RepayDebt && exp.ChargesMinor() == 0 {
		if _, bad := fields["interest_amount"]; !bad {
			if _, bad := fields["fee_amount"]; !bad {
				fields["category_uid"] = errRepayCategory
			}
		}
	} else if okType && tt == AssetSale && exp.GainLossValue() == 0 {
		if _, bad := fields["gain_loss"]; !bad {
			fields["category_uid"] = errSaleCategory
		}
	} else if okType && !tt.NeedsCategory() && tt != RepayDebt && tt != AssetSale {
		fields["category_uid"] = "is not allowed for " + article(tt) + " " + strings.ReplaceAll(string(tt), "_", " ")
	} else if !cat.Valid() {
		fields["category_uid"] = "must be a UUID (the uid of a category)"
	} else {
		exp.CategoryUID = &cat
	}

	if t, err := ParseTimestamp(in.SpentAt); err != nil {
		fields["spent_at"] = err.Error()
	} else {
		exp.SpentTime = t
		exp.SpentAt = t.Truncate(time.Second).Format(time.RFC3339)
	}

	if okType && tt != Transfer {
		if strings.TrimSpace(string(in.ToAmount)) != "" {
			fields["to_amount"] = "is only allowed when type is transfer"
		}
		if strings.TrimSpace(in.ToCurrency) != "" {
			fields["to_currency"] = "is only allowed when type is transfer"
		}
	}

	if okType {
		validateForeign(in, tt, cur, fields, &exp)
	}

	dir := ""
	if in.AdjustmentDirection != nil {
		dir = helper.Normalize(*in.AdjustmentDirection)
	}
	if !tt.HasDirection() || !okType {
		if dir != "" {
			fields["adjustment_direction"] = "is only allowed when editing a balance_adjustment or beginning_balance"
		}
	} else if dir == "" {
		fields["adjustment_direction"] = "is required for " + article(tt) + " " + strings.ReplaceAll(string(tt), "_", " ") + " (increase or decrease)"
	} else if dir != string(Increase) && dir != string(Decrease) {
		fields["adjustment_direction"] = "must be increase or decrease"
	} else {
		d := Direction(dir)
		exp.AdjustmentDirection = &d
	}

	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > MaxNoteLen {
		fields["note"] = fmt.Sprintf("must be at most %d characters", MaxNoteLen)
	}
	exp.Note = note

	// A nil ImportRef means none (create) / keep the stored ref (PUT).
	if in.ImportRef != nil {
		if ref := strings.TrimSpace(*in.ImportRef); ref != "" {
			if tt.ServerRecorded() {
				fields["import_ref"] = "is not allowed for " + article(tt) + " " + strings.ReplaceAll(string(tt), "_", " ")
			} else if utf8.RuneCountInString(ref) > MaxImportRefLen {
				fields["import_ref"] = fmt.Sprintf("must be at most %d characters", MaxImportRefLen)
			} else if strings.ContainsFunc(ref, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				fields["import_ref"] = "must not contain control characters"
			} else {
				exp.ImportRef = &ref
			}
		}
	}

	if len(fields) > 0 {
		return Transaction{}, &ValidationError{Fields: fields}
	}
	return exp, nil
}
