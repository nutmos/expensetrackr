package report

import (
	"errors"
	"math/big"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// ---- Investment summary -------------------------------------------------------
//
// The overall return of each asset over its whole life (issue #497): income +
// sale results + value changes, also as a percentage of the money put in. The
// formula, sold assets and the totals are in docs/investment-summary.md.

// InvestmentRow is one aggregated group of an asset's posted transactions from
// the store. SumMinor and GainMinor are at Scale, in Currency.
type InvestmentRow struct {
	AssetUID common_type.UID // the other_asset the row is about
	// Type is beginning_balance, balance_adjustment, asset_purchase,
	// asset_sale, return_on_investment or transfer.
	Type transaction.Type
	// Out is true for a transfer out of the asset; a transfer between two
	// assets gives two rows, one for each.
	Out      bool
	OtherUID common_type.UID // transfers only: the balance at the other end; "" otherwise
	// Currency is the asset's currency (to_currency for a cross-currency
	// transfer in), except for a return on investment: what it was paid in.
	Currency string
	Day      string // return_on_investment only: the date part of spent_at (YYYY-MM-DD); "" otherwise
	Scale    int
	// SumMinor is the sum of the amounts: signed for beginning balances and
	// adjustments (a decrease is negative), the principal for a sale, and
	// what the asset received for a transfer in.
	SumMinor   *big.Int
	GainMinor  *big.Int // asset_sale only: the signed sum of gain_loss (0 without any); nil otherwise
	EntireSale bool     // asset_sale only: one of them sold the whole asset
	Count      int64
}

// InvestmentFigures are the figures of one asset, or of several together.
// Income, TotalReturn and ReturnPercent are null when an exchange rate for a
// return on investment is missing.
type InvestmentFigures struct {
	Invested      string  `json:"invested"`       // beginning balance + purchases + transfers in
	Value         string  `json:"value"`          // current balance; 0 for a sold asset
	TakenOut      string  `json:"taken_out"`      // sale proceeds + transfers out
	Income        *string `json:"income"`         // returns on investment
	SaleResult    string  `json:"sale_result"`    // gains - losses of sales
	ValueChange   string  `json:"value_change"`   // balance adjustments, less what a sold asset has left
	TotalReturn   *string `json:"total_return"`   // income + sale_result + value_change
	ReturnPercent *string `json:"return_percent"` // total_return / invested * 100, two decimals; also null when invested <= 0
}

// InvestmentIncome is the returns an asset paid in one currency.
type InvestmentIncome struct {
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
	Count    int64  `json:"count"`
}

// InvestmentAsset is the return of one asset, in its own currency.
type InvestmentAsset struct {
	Balance BalanceRef `json:"balance"`
	Sold    bool       `json:"sold"` // hidden, with a posted sale of the whole asset
	InvestmentFigures
	IncomeByCurrency []InvestmentIncome `json:"income_by_currency"` // alphabetical
	// Converted is the same figures in Conversion.Currency at the latest
	// rate; null when a rate is missing.
	Converted *InvestmentFigures `json:"converted"`
	Error     *string            `json:"error"` // why Income is null; null when it is not
}

// InvestmentTotals is the return of several assets together.
type InvestmentTotals struct {
	Currency string `json:"currency"`
	Count    int    `json:"count"` // assets
	InvestmentFigures
}

// InvestmentSummary is the body of GET /api/reports/investment-summary.
type InvestmentSummary struct {
	Report      string             `json:"report"`       // "investment-summary"
	AsOf        string             `json:"as_of"`        // server time (RFC 3339, UTC)
	Assets      []InvestmentAsset  `json:"assets"`       // by name
	HiddenCount int                `json:"hidden_count"` // hidden assets left out
	Currencies  []InvestmentTotals `json:"currencies"`   // alphabetical
	// Combined is every asset converted into Conversion.Currency; null when
	// there are no assets or a rate is missing.
	Combined   *InvestmentTotals `json:"combined"`
	Conversion *Conversion       `json:"conversion"` // null when there are no assets
	// IncomeRates are the daily rates used for returns paid in another
	// currency than their asset's.
	IncomeRates []fx.Quote `json:"income_rates"`
}

var errInvestmentTODO = errors.New("not implemented")

// InvestmentIncomeDays lists the daily rates BuildInvestmentSummary needs:
// for each asset currency, the days of each other currency its assets were
// paid returns in (days alphabetical, as dayRates in pkg/api takes them).
func InvestmentIncomeDays(assets []balance.Balance, rows []InvestmentRow) map[string]map[string][]string {
	return nil
}

// BuildInvestmentSummary works out the figures of assets (in any order) from
// rows. income holds the daily rates into each asset currency (see
// InvestmentIncomeDays); one that is missing leaves the figures that need it
// null. It fills Report, Assets and Currencies.
func BuildInvestmentSummary(assets []balance.Balance, rows []InvestmentRow, income map[string]DayRates) InvestmentSummary {
	return InvestmentSummary{Assets: []InvestmentAsset{}, Currencies: []InvestmentTotals{}, IncomeRates: []fx.Quote{}}
}

// CombineInvestments fills s.Combined and each asset's Converted in target,
// at rates (units of target per 1 unit of each other currency). An asset
// without Income has Converted null, and so is Combined then. rows are those
// s was built from, to leave out transfers between its assets.
func CombineInvestments(s *InvestmentSummary, rows []InvestmentRow, target string, rates map[string]*big.Rat) error {
	return errInvestmentTODO
}
