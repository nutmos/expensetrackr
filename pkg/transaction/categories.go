package transaction

import (
	"fmt"

	"github.com/nutmos/expensetrackr/pkg/category"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// checkCategory checks category_uid. A category is required for every type
// but transfer, repay_debt and asset_sale. A transfer may not have one; a
// repay_debt may have an expense category for its interest and fees only when
// it has some; an asset_sale may have one for its gain or loss only when it
// has one. A balance_adjustment or beginning_balance may not have one, nor
// may a split transaction (each split has its own).
//
// Call it after checkCharges and checkSaleResult, whose results it needs.
func (v *inputValidator) checkCategory() {
	tt := v.txn.Type
	cat := common_type.NormalizeUID(v.in.CategoryUID)
	if cat == "" {
		if len(v.in.Splits) == 0 && v.okType && tt.NeedsCategory() {
			v.fieldsErr.Add(FieldCategoryUID, "is required for "+withArticle(tt))
		}
		return
	}
	if len(v.in.Splits) > 0 {
		v.fieldsErr.Add(FieldCategoryUID, errSplitCategory)
		return
	}
	if v.okType && tt == RepayDebt && v.txn.ChargesMinor() == 0 {
		// Invalid charges are reported on their own fields.
		if !v.fieldsErr.Has(FieldInterestAmount) && !v.fieldsErr.Has(FieldFeeAmount) {
			v.fieldsErr.Add(FieldCategoryUID, errRepayCategory)
		}
		return
	}
	if v.okType && tt == AssetSale && v.txn.GainLossValue() == 0 {
		if !v.fieldsErr.Has(FieldGainLoss) {
			v.fieldsErr.Add(FieldCategoryUID, errSaleCategory)
		}
		return
	}
	if v.okType && !tt.NeedsCategory() && tt != RepayDebt && tt != AssetSale {
		v.fieldsErr.Add(FieldCategoryUID, "is not allowed for "+withArticle(tt))
		return
	}
	if !cat.Valid() {
		v.fieldsErr.Add(FieldCategoryUID, "must be a UUID (the uid of a category)")
		return
	}
	v.txn.CategoryUID = &cat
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
