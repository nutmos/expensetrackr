package transaction

import (
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// Validate checks the input and returns a normalized Transaction (without ID,
// CreatedAt, or Account). Account is filled later by AttachPaymentBalance once
// the balance_uid has been resolved against the store. Type
// balance_adjustment and beginning_balance are rejected (see
// ValidateAdjustment and ValidateBeginningBalance).
func (in CreateInput) Validate() (Transaction, error) {
	return in.validate("")
}

// inputValidator checks one CreateInput. Each check method covers one topic:
// it adds the problems it finds to fieldsErr and sets valid values on txn.
type inputValidator struct {
	in CreateInput
	// fixed is "" for an ordinary transaction (which may not be a
	// server-recorded type), or the server-recorded type of the transaction
	// being edited (BalanceAdjustment, BeginningBalance).
	fixed Type

	txn       Transaction
	fieldsErr validate.Fields

	// Set by checkCurrency. currency is normalized even when it is invalid, so
	// later checks compare against what the client sent. exponent is its number
	// of decimals, meaningful only when it is known; an unknown currency is
	// already reported.
	currency string
	exponent int
	known    bool

	// okType is set by checkType: whether txn.Type is usable. When it is
	// false, the type is already reported and checks that depend on it are
	// skipped.
	okType bool
}

// validate runs every check on the input, so all problems are reported at
// once. See inputValidator.fixed for fixed.
//
// The order matters: the currency and type come first because most checks
// need them, the balances go source first, and the category goes after the
// splits, charges and sale result that decide whether it is allowed.
func (in CreateInput) validate(fixed Type) (Transaction, error) {
	v := &inputValidator{in: in, fixed: fixed, fieldsErr: validate.Fields{}}
	v.checkCurrency()
	v.checkType()
	v.checkAmount()
	v.checkBalances()
	if v.okType || len(in.Splits) > 0 {
		v.checkSplits()
	}
	if v.okType {
		v.checkCharges()
		v.checkSaleResult()
		v.checkTransferInput()
		v.checkForeignAmount()
	}
	v.checkCategory()
	v.checkSpentAt()
	v.checkDirection()
	v.checkStatus()
	v.checkNote()
	v.checkImportRef()

	if err := v.fieldsErr.Err(); err != nil {
		return Transaction{}, err
	}
	return v.txn, nil
}

func (v *inputValidator) checkCurrency() {
	v.currency = money.NormalizeCode(v.in.Currency)
	v.exponent, v.known = money.MinorUnits(v.currency)
	v.fieldsErr.AddErr(FieldCurrency, v.txn.SetCurrency(v.in.Currency))
}

func (v *inputValidator) checkType() {
	var err error
	v.okType, err = v.txn.SetType(v.in.Type, v.fixed)
	v.fieldsErr.AddErr(FieldType, err)
}

// checkAmount checks amount, unless it is left to checkSplits.
func (v *inputValidator) checkAmount() {
	if v.amountFromSplits() {
		return
	}
	if !v.known {
		if strings.TrimSpace(string(v.in.Amount)) == "" {
			v.fieldsErr.Add(FieldAmount, "is required")
		}
		return
	}
	parse := money.ParseAmount
	if v.txn.Type == BeginningBalance || v.txn.Type == AssetSale {
		// A balance may start at 0. The principal of an asset sale may be 0
		// (issue #257): the whole principal was already recovered, so all of
		// the proceeds are a gain (see checkSaleResult).
		parse = money.ParseNonNegative
	}
	minor, err := parse(string(v.in.Amount), v.exponent)
	if err != nil {
		v.fieldsErr.AddErr(FieldAmount, err)
		return
	}
	v.txn.AmountMinor = minor
	v.txn.Amount = money.FormatAmount(minor, v.exponent)
}

// checkBalances checks balance_uid and, once the type is known,
// to_balance_uid.
func (v *inputValidator) checkBalances() {
	v.fieldsErr.AddErr(FieldBalanceUID, v.txn.SetBalanceUID(v.in.BalanceUID))
	if v.okType {
		v.fieldsErr.AddErr(FieldToBalanceUID, v.txn.SetToBalanceUID(v.in.ToBalanceUID, v.txn.Type))
	}
}

func (v *inputValidator) checkSpentAt() {
	t, err := ParseTimestamp(v.in.SpentAt)
	if err != nil {
		v.fieldsErr.AddErr(FieldSpentAt, err)
		return
	}
	v.txn.SpentTime = t
	v.txn.SpentAt = t.Truncate(time.Second).Format(time.RFC3339)
}

func (v *inputValidator) checkNote() {
	note, msg := validate.Text(v.in.Note, false, MaxNoteLen)
	v.fieldsErr.Add(FieldNote, msg)
	v.txn.Note = note
}

// checkImportRef checks the optional import_ref. nil means none (create) or
// keep the stored ref (PUT).
func (v *inputValidator) checkImportRef() {
	if v.in.ImportRef == nil {
		return
	}
	ref := strings.TrimSpace(*v.in.ImportRef)
	if ref == "" {
		return
	}
	if v.txn.Type.ServerRecorded() {
		v.fieldsErr.Add(FieldImportRef, "is not allowed for "+withArticle(v.txn.Type))
	} else if msg := validate.TooLong(ref, MaxImportRefLen); msg != "" {
		v.fieldsErr.Add(FieldImportRef, msg)
	} else if strings.ContainsFunc(ref, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		v.fieldsErr.Add(FieldImportRef, "must not contain control characters")
	} else {
		v.txn.ImportRef = &ref
	}
}
