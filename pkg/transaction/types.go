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

// UID identifies a transaction, balance or category.
type UID = common_type.UID

// DecimalInput keeps the literal text of a JSON string or number amount.
type DecimalInput = money.DecimalInput

// ValidationError and RequestError are shared with other domain packages.
type (
	ValidationError = validate.ValidationError
	RequestError    = validate.RequestError
)
