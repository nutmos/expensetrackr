package transaction

import (
	"fmt"
	"math"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// Split is one part of a split expense or income: an amount in the
// transaction currency with its own category (and an optional note). The
// transaction amount is the sum of its splits; reports count each split
// under its own category. See docs/data-model.md.
type Split struct {
	Amount      string `json:"amount"`       // decimal string in the transaction currency
	AmountMinor int64  `json:"amount_minor"` // amount in minor units
	CategoryUID UID    `json:"category_uid"` // category of the split (same type rules as category_uid)
	Note        string `json:"note"`         // optional, up to MaxSplitNoteLen characters
}

// SplitInput is one item of CreateInput.Splits.
type SplitInput struct {
	Amount      DecimalInput `json:"amount"`
	CategoryUID string       `json:"category_uid"`
	Note        string       `json:"note"`
	// IgnoredAmountMinor accepts the amount_minor of a previous response so
	// splits can be round-tripped; it is never used (amount is).
	IgnoredAmountMinor any `json:"amount_minor,omitempty"`
}

const (
	// errSplitCategory is the category_uid message for a split transaction.
	errSplitCategory = "is not allowed with splits (each split has its own category_uid)"

	// errSplitTypes is the splits message for a type that cannot be split.
	errSplitTypes = "are only allowed when type is expense or income"
)

// amountFromSplits reports whether amount was omitted on a split
// transaction: it is then the sum of the splits.
func (v *inputValidator) amountFromSplits() bool {
	return len(v.in.Splits) > 0 && strings.TrimSpace(string(v.in.Amount)) == ""
}

// checkSplits checks the optional splits of an expense or income:
// MinSplits..MaxSplits items, each with an amount > 0 in the transaction
// currency, a category_uid and an optional note. The transaction amount is
// their sum: when it was omitted (amountFromSplits) it is set from them, else
// it must equal it. Problems are reported under "splits" or
// "splits[i].<field>".
func (v *inputValidator) checkSplits() {
	if len(v.in.Splits) == 0 {
		return
	}
	if v.okType && !v.txn.Type.AllowsSplits() {
		v.fieldsErr.Add(FieldSplits, errSplitTypes)
		return
	}
	if len(v.in.Splits) < MinSplits {
		v.fieldsErr.Add(FieldSplits,
			fmt.Sprintf("must have at least %d items (for a single amount, send amount and category_uid instead)", MinSplits))
		return
	}
	if len(v.in.Splits) > MaxSplits {
		v.fieldsErr.Add(FieldSplits, fmt.Sprintf("must have at most %d items", MaxSplits))
		return
	}
	splits := make([]Split, len(v.in.Splits))
	var sum int64
	ok := true
	for i, sp := range v.in.Splits {
		key := func(f string) string { return fmt.Sprintf("%s[%d].%s", FieldSplits, i, f) }
		if v.known {
			minor, err := money.ParseAmount(string(sp.Amount), v.exponent)
			if err != nil {
				v.fieldsErr.AddErr(key(FieldAmount), err)
				ok = false
			} else if sum > math.MaxInt64-minor {
				v.fieldsErr.Add(FieldSplits, "the sum of the split amounts is out of range")
				ok = false
			} else {
				sum += minor
				splits[i].AmountMinor = minor
				splits[i].Amount = money.FormatAmount(minor, v.exponent)
			}
		} else if strings.TrimSpace(string(sp.Amount)) == "" {
			v.fieldsErr.Add(key(FieldAmount), "is required")
			ok = false
		}
		cat := common_type.NormalizeUID(sp.CategoryUID)
		if cat == "" {
			v.fieldsErr.Add(key(FieldCategoryUID), "is required")
			ok = false
		} else if !cat.Valid() {
			v.fieldsErr.Add(key(FieldCategoryUID), "must be a UUID (the uid of a category)")
			ok = false
		}
		splits[i].CategoryUID = cat
		note, msg := validate.Text(sp.Note, false, MaxSplitNoteLen)
		if msg != "" {
			v.fieldsErr.Add(key(FieldNote), msg)
			ok = false
		}
		splits[i].Note = note
	}
	if !ok || !v.known {
		return
	}
	if v.amountFromSplits() {
		v.txn.AmountMinor = sum
		v.txn.Amount = money.FormatAmount(sum, v.exponent)
	} else if !v.fieldsErr.Has(FieldAmount) && v.txn.AmountMinor != sum {
		v.fieldsErr.Add(FieldAmount,
			fmt.Sprintf("must equal the sum of the split amounts (%s), or be omitted", money.FormatAmount(sum, v.exponent)))
		return
	}
	v.txn.Splits = splits
}
