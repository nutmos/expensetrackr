package transaction

import (
	"time"

	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

const (
	MaxNoteLen      = 1000
	MaxImportRefLen = 200 // characters
	// MinSplits and MaxSplits bound the number of splits of a split
	// transaction; MaxSplitNoteLen is the longest split note (characters).
	MinSplits       = 2
	MaxSplits       = 50
	MaxSplitNoteLen = 200
)

// Field names of CreateInput (and SplitInput) as clients send them, used as
// the keys of validation errors. Keep them equal to the structs' json tags,
// which cannot refer to constants.
const (
	FieldType                = "type"
	FieldCurrency            = "currency"
	FieldAmount              = "amount"
	FieldBalanceUID          = "balance_uid"
	FieldToBalanceUID        = "to_balance_uid"
	FieldCategoryUID         = "category_uid"
	FieldSpentAt             = "spent_at"
	FieldNote                = "note"
	FieldStatus              = "status"
	FieldImportRef           = "import_ref"
	FieldToAmount            = "to_amount"
	FieldToCurrency          = "to_currency"
	FieldForeignAmount       = "foreign_amount"
	FieldForeignCurrency     = "foreign_currency"
	FieldAdjustmentDirection = "adjustment_direction"
	FieldSplits              = "splits"
	FieldInterestAmount      = "interest_amount"
	FieldFeeAmount           = "fee_amount"
	FieldCloseAccount        = "close_account"
	FieldGainLoss            = "gain_loss"
	FieldEntireAssetSale     = "entire_asset_sale"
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

// Transaction is a stored transaction record.
type Transaction struct {
	ID           int64   `json:"-"`              // internal row id; the API identifies transactions by UID
	UID          UID     `json:"uid"`            // server-assigned UUID v7, immutable
	Amount       string  `json:"amount"`         // decimal string, e.g. "120.50"
	AmountMinor  int64   `json:"amount_minor"`   // integer minor units, e.g. 12050
	Scale        int     `json:"-"`              // minor-unit digits of the amounts in Currency; set by the store
	Currency     string  `json:"currency"`       // ISO 4217, e.g. "THB"
	Type         Type    `json:"type"`           // expense | income | transfer | asset_purchase | return_on_investment | asset_sale | repay_debt | balance_adjustment | beginning_balance
	BalanceUID   UID     `json:"balance_uid"`    // paying (expense, asset_purchase), receiving (income, return_on_investment, asset_sale) or source (transfer) balance
	Account      string  `json:"account"`        // denormalized balance name at write time
	ToBalanceUID *UID    `json:"to_balance_uid"` // transfer / asset_purchase destination, return_on_investment linked asset, asset_sale sold asset; null otherwise
	ToAccount    *string `json:"to_account"`     // denormalized destination name; null otherwise
	CategoryUID  *UID    `json:"category_uid"`   // optional link to categories.uid; null for none / transfers
	SpentAt      string  `json:"spent_at"`       // RFC 3339 with the offset as entered
	Note         string  `json:"note"`
	CreatedAt    string  `json:"created_at"` // RFC 3339, UTC
	UpdatedAt    *string `json:"updated_at"` // RFC 3339, UTC; null until edited
	// Version starts at 1 and is incremented on every change. PUT must
	// send the version they last read (If-Match or "version"); see docs/balances.md.
	Version int64 `json:"version"`
	// Status says whether the transaction happened (posted) or is only
	// planned. See docs/planned-transactions.md.
	Status Status `json:"status"`
	// AutoPost is true for a planned transaction that the server posts when
	// its spent_at arrives, false for one the user confirms and for every
	// posted transaction.
	AutoPost bool `json:"auto_post"`
	// AdjustsBalances is true when this transaction's effect is reflected in
	// its balances (every posted transaction, no planned one; for a balance_adjustment the manual
	// edit that recorded it already set the value). Editing or deleting a row
	// with false leaves balances alone.
	AdjustsBalances bool `json:"adjusts_balances"`
	// AdjustmentDirection is set only for types balance_adjustment and
	// beginning_balance: whether the manual edit increased or decreased the
	// edited amount (balance for an asset, debt for a liability), or for a
	// beginning balance the sign of the starting amount (decrease = below
	// zero, e.g. an overdrawn account). Amount is the positive difference
	// (a beginning balance may be 0).
	AdjustmentDirection *Direction `json:"adjustment_direction"`
	// Cross-currency transfers only (null otherwise): the amount credited to
	// the destination in its own currency, the rate used (destination units
	// per 1 source unit) and where the rate came from. See docs/exchange-rates.md.
	ToAmount      *string `json:"to_amount"`       // decimal string in to_currency
	ToAmountMinor *int64  `json:"to_amount_minor"` // to_amount in minor units of to_currency
	ToScale       int     `json:"-"`               // minor-unit digits of to_amount_minor; set by the store
	ToCurrency    *string `json:"to_currency"`     // destination balance currency
	ExchangeRate  *string `json:"exchange_rate"`   // decimal string, to_currency per 1 currency
	RateSource    *string `json:"rate_source"`     // "frankfurter" | "currency_api" | "manual"
	RateDate      *string `json:"rate_date"`       // YYYY-MM-DD of the Frankfurter rate; null for manual
	// ImportRef is an optional client-chosen idempotency key (e.g. a bank
	// reference, or a hash of date+amount+description made by an importing
	// agent). Unique per balance_uid; null when not set. See docs/bulk-import.md.
	ImportRef *string `json:"import_ref"`
	// Foreign-currency amount (optional; expense, income, asset_purchase and
	// return_on_investment only, null otherwise): what the transaction was
	// worth in another currency, e.g. the USD price of a purchase paid from a
	// THB account. It is informational only: balances and totals always use
	// amount/currency. See docs/data-model.md.
	ForeignAmount      *string `json:"foreign_amount"`       // decimal string in foreign_currency
	ForeignAmountMinor *int64  `json:"foreign_amount_minor"` // foreign_amount in minor units of foreign_currency
	ForeignCurrency    *string `json:"foreign_currency"`     // ISO 4217, never equal to currency
	// Debt charges (optional; repay_debt only, null otherwise): interest and
	// other fees paid together with the repayment, in the transaction
	// currency. amount is the principal (what the debt goes down by); the
	// payment account pays amount + interest_amount + fee_amount. The charges
	// are counted as expenses in reports (under category_uid, if set). See
	// docs/data-model.md.
	InterestAmount      *string `json:"interest_amount"`       // decimal string in currency
	InterestAmountMinor *int64  `json:"interest_amount_minor"` // interest_amount in minor units
	FeeAmount           *string `json:"fee_amount"`            // decimal string in currency
	FeeAmountMinor      *int64  `json:"fee_amount_minor"`      // fee_amount in minor units
	// CloseAccount (repay_debt only, false otherwise) records that this was
	// the last repayment of the debt: saving such a transaction hides the
	// repaid balance (to_balance_uid), like a closed account.
	CloseAccount bool `json:"close_account"`
	// Asset sale result (asset_sale only, null / false otherwise). amount is
	// the principal: what the sold asset's value goes down by. gain_loss is
	// the signed result of the sale in the transaction currency (positive =
	// gain, negative = loss); the receiving account gets amount + gain_loss.
	// A gain is counted as income and a loss as expense in reports (under
	// category_uid, if set). EntireAssetSale records that the whole asset was
	// sold: saving such a transaction hides the asset balance. See
	// docs/data-model.md.
	GainLoss        *string `json:"gain_loss"`         // signed decimal string in currency
	GainLossMinor   *int64  `json:"gain_loss_minor"`   // gain_loss in minor units (negative = loss)
	EntireAssetSale bool    `json:"entire_asset_sale"` // asset_sale only: the whole asset was sold (it is hidden)
	// Splits (expense and income only; null otherwise) divide the amount
	// into parts with their own categories, e.g. one supermarket receipt
	// that is partly groceries and partly household. amount is their sum and
	// category_uid is null; reports count each split under its category.
	Splits []Split `json:"splits"`
	// ConversionRates is response-only and never stored: for a cross-currency
	// transfer, both directions of the effective rate (to_amount / amount and
	// amount / to_amount), computed by MarshalJSON on every encode; null
	// otherwise. Clients must not send it (unknown field, 400). See
	// ComputeConversionRates and docs/exchange-rates.md.
	ConversionRates []ConversionRate `json:"conversion_rates"`
	SpentTime       time.Time        `json:"-"`
}

// CreateInput is the payload accepted by POST /api/transactions and
// PUT /api/transactions/:id (full replace). Payment account is identified by
// balance_uid (not free text). The read-only "account" name is filled in by
// the API from the balance after validation.
type CreateInput struct {
	Amount       DecimalInput `json:"amount"`
	Currency     string       `json:"currency"`
	Type         string       `json:"type"` // optional on create/PUT; defaults to "expense"
	BalanceUID   string       `json:"balance_uid"`
	ToBalanceUID string       `json:"to_balance_uid"` // transfer / asset_purchase / return_on_investment only
	CategoryUID  string       `json:"category_uid"`   // optional; not allowed for a transfer
	SpentAt      string       `json:"spent_at"`
	Note         string       `json:"note"`
	// ToAmount (transfer only) is the amount received by the destination, in
	// its currency. Required to match amount for a same-currency transfer;
	// for a cross-currency transfer it sets a manual rate, and when omitted the
	// server converts with the Frankfurter rate of the spent_at date.
	ToAmount DecimalInput `json:"to_amount"`
	// ToCurrency is optional; if sent it must equal the destination balance currency.
	ToCurrency string `json:"to_currency"`
	// ImportRef is an optional idempotency key, at most MaxImportRefLen
	// characters, unique per balance_uid. On create, nil or "" means none.
	// On PUT, nil (omitted or null) keeps the stored ref and "" clears it.
	ImportRef *string `json:"import_ref"`
	// ForeignAmount and ForeignCurrency optionally record the original amount
	// in another currency (see Transaction.ForeignAmount). Send both or
	// neither; only for types where Type.AllowsForeignAmount is true. They
	// never affect balances. On PUT, omitted means none (full replace).
	ForeignAmount   DecimalInput `json:"foreign_amount"`
	ForeignCurrency string       `json:"foreign_currency"`
	// InterestAmount and FeeAmount (repay_debt only) are the interest and
	// other fees paid on top of the principal (amount), in the transaction
	// currency. Empty or 0 means none. On PUT, omitted means none (full
	// replace).
	InterestAmount DecimalInput `json:"interest_amount"`
	FeeAmount      DecimalInput `json:"fee_amount"`
	// CloseAccount (repay_debt only) marks the last repayment of the debt:
	// saving the transaction hides the repaid card or loan (to_balance_uid).
	// On PUT, omitted means false; un-setting it does not show the balance
	// again (POST /api/balances/:uid/unhide does).
	CloseAccount bool `json:"close_account"`
	// GainLoss (asset_sale only) is the signed gain (positive) or loss
	// (negative) of the sale, in the transaction currency; amount is the
	// principal. Empty or 0 means neither. The receiving account gets
	// amount + gain_loss, which may not be negative. On PUT, omitted means
	// none (full replace).
	GainLoss DecimalInput `json:"gain_loss"`
	// EntireAssetSale (asset_sale only) marks the sale of the whole asset:
	// saving the transaction hides the asset balance (to_balance_uid). On
	// PUT, omitted means false; un-setting it does not show the balance
	// again (POST /api/balances/:uid/unhide does).
	EntireAssetSale bool `json:"entire_asset_sale"`
	// Splits (expense and income only) divide the transaction into
	// MinSplits..MaxSplits parts, each with its own amount and category.
	// With splits, amount may be omitted (it is their sum; if sent it must
	// equal the sum) and category_uid must be omitted. On PUT, omitted
	// means none (full replace).
	Splits []SplitInput `json:"splits"`
	// AdjustmentDirection ("increase" | "decrease") is required when editing
	// a balance_adjustment or beginning_balance (PUT only; see
	// ValidateAdjustment and ValidateBeginningBalance) and must be empty or
	// null otherwise.
	AdjustmentDirection *string `json:"adjustment_direction"`
	// Status is "posted" or "planned". Omitted (or "") means posted on create
	// and keeps the stored status on PUT (see ResolveStatus). "planned" is not
	// allowed for a balance_adjustment or beginning_balance.
	Status *string `json:"status"`
	// AutoPost says whether a planned transaction is posted by the server on
	// its date. Omitted means true when it becomes planned and keeps the
	// stored value when it already is. Ignored for a posted transaction.
	AutoPost *bool `json:"auto_post"`

	// IgnoredUID accepts a "uid" in PUT bodies so a previous response can be
	// round-tripped; it is never used (the uid is server-assigned, immutable).
	IgnoredUID string `json:"uid,omitempty"`
	// Version is the optimistic-locking version for PUT (alternative to the
	// If-Match header). Ignored on create.
	Version *int64 `json:"version,omitempty"`
}

// Status is whether a transaction has happened.
type Status string

const (
	// Posted is a transaction that happened: its effect is in its balances.
	Posted Status = "posted"
	// Planned is a transaction that has not happened yet: it moves no
	// balance until it is posted.
	Planned Status = "planned"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool { return s == Posted || s == Planned }

// Direction is the sign of a balance adjustment.
type Direction string

const (
	Increase Direction = "increase"
	Decrease Direction = "decrease"
)

// UID identifies a transaction, balance or category.
type UID = common_type.UID

// DecimalInput keeps the literal text of a JSON string or number amount.
type DecimalInput = money.DecimalInput

// ValidationError and RequestError are shared with other domain packages.
type (
	ValidationError = validate.ValidationError
	RequestError    = validate.RequestError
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

// GainLossValue is the signed gain (> 0) or loss (< 0) of an asset sale in
// minor units of the transaction currency (0 when there is none).
func (e Transaction) GainLossValue() int64 {
	if e.GainLossMinor == nil {
		return 0
	}
	return *e.GainLossMinor
}

// ChargesMinor is the interest plus fees of a debt repayment in minor units
// of the transaction currency (0 when there are none).
func (e Transaction) ChargesMinor() int64 {
	var n int64
	if e.InterestAmountMinor != nil {
		n += *e.InterestAmountMinor
	}
	if e.FeeAmountMinor != nil {
		n += *e.FeeAmountMinor
	}
	return n
}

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

// ConversionRate is one direction of the conversion a cross-currency
// transfer actually made: Rate units of To per 1 From. It has the same
// from/to/rate shape as GET /api/exchange-rates.
type ConversionRate struct {
	From string `json:"from"` // ISO 4217
	To   string `json:"to"`   // ISO 4217
	Rate string `json:"rate"` // decimal string, up to fx.RateSigDigits significant digits
}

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
