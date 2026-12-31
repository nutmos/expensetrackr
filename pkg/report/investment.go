package report

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// ---- Investment summary -------------------------------------------------------
//
// The overall return of each asset over its whole life (issue #497): income +
// sale results + value changes, also as a percentage of the money put in. The
// formula, sold assets and the totals are in docs/investment-summary.md.

// LedgerPos is a transaction's place in the order they happened: by spend
// time, then in the order they were recorded. The zero value is before all.
type LedgerPos struct {
	SpentAtUnix int64
	ID          int64
}

// After reports whether p comes after o.
func (p LedgerPos) After(o LedgerPos) bool {
	return p.SpentAtUnix > o.SpentAtUnix || (p.SpentAtUnix == o.SpentAtUnix && p.ID > o.ID)
}

// InvestmentRow is one aggregated group of an asset's posted transactions from
// the store. SumMinor and GainMinor are at Scale, in Currency.
type InvestmentRow struct {
	AssetUID common_type.UID // the other_asset the row is about
	// Type is beginning_balance, balance_adjustment, asset_purchase,
	// asset_sale, return_on_investment, transfer, or income paid into the asset
	// itself (allowed until November 2026, so only older data has it).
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
	GainMinor  *big.Int  // asset_sale only: the signed sum of gain_loss (0 without any); nil otherwise
	Last       LedgerPos // the last of them
	EntireSale LedgerPos // asset_sale only: the last sale of the whole asset; zero without one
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
	Sold    bool       `json:"sold"` // hidden, with a posted sale of the whole asset and nothing bought since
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

// percentScale is the number of decimals of return_percent.
const percentScale = 2

// InvestmentIncomeDays lists the daily rates BuildInvestmentSummary needs:
// for each asset currency, the days of each other currency its assets were
// paid returns in (days alphabetical, as dayRates in pkg/api takes them).
func InvestmentIncomeDays(assets []balance.Balance, rows []InvestmentRow) map[string]map[string][]string {
	currencies := assetCurrencies(assets)
	need := map[string]map[string]map[string]bool{} // asset currency, paid currency, day
	for _, r := range rows {
		cur, ok := currencies[r.AssetUID]
		if !ok || r.Type != transaction.ReturnOnInvestment || r.Currency == cur {
			continue
		}
		if need[cur] == nil {
			need[cur] = map[string]map[string]bool{}
		}
		if need[cur][r.Currency] == nil {
			need[cur][r.Currency] = map[string]bool{}
		}
		need[cur][r.Currency][r.Day] = true
	}
	out := make(map[string]map[string][]string, len(need))
	for cur, paid := range need {
		out[cur] = make(map[string][]string, len(paid))
		for from, days := range paid {
			out[cur][from] = sortedKeys(days)
		}
	}
	return out
}

// BuildInvestmentSummary works out the figures of assets (in any order) from
// rows. income holds the daily rates into each asset currency (see
// InvestmentIncomeDays); one that is missing leaves the figures that need it
// null. It fills Report, Assets and Currencies.
func BuildInvestmentSummary(assets []balance.Balance, rows []InvestmentRow, income map[string]DayRates) InvestmentSummary {
	out := InvestmentSummary{
		Report: InvestmentSummaryID, Assets: []InvestmentAsset{},
		Currencies: []InvestmentTotals{}, IncomeRates: []fx.Quote{},
	}
	ordered := slices.Clone(assets)
	slices.SortFunc(ordered, func(a, b balance.Balance) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(string(a.UID), string(b.UID)))
	})
	byAsset := map[common_type.UID][]InvestmentRow{}
	for _, r := range rows {
		byAsset[r.AssetUID] = append(byAsset[r.AssetUID], r)
	}
	internal := internalTransfers(rows, assetCurrencies(assets), true)

	type total struct {
		investmentSums
		scale, count int
	}
	totals := map[string]*total{}
	for _, b := range ordered {
		asset, sums, scale := buildInvestmentAsset(b, byAsset[b.UID], income[b.Currency])
		out.Assets = append(out.Assets, asset)

		t := totals[b.Currency]
		if t == nil {
			t = &total{}
			totals[b.Currency] = t
		}
		t.scale = max(t.scale, scale)
		t.count++
		t.add(&sums)
		if tr := internal[b.UID]; tr != nil {
			t.leaveOut(tr)
		}
	}
	for _, cur := range sortedKeys(totals) {
		t := totals[cur]
		out.Currencies = append(out.Currencies, InvestmentTotals{
			Currency: cur, Count: t.count, InvestmentFigures: t.figures(t.scale),
		})
	}
	return out
}

// CombineInvestments fills s.Combined and each asset's Converted in target,
// at rates (units of target per 1 unit of each other currency). An asset
// without Income has Converted null, and so is Combined then. rows are those
// s was built from, to leave out transfers between its assets. On an error s
// is left as it was.
func CombineInvestments(s *InvestmentSummary, rows []InvestmentRow, target string, rates map[string]*big.Rat) error {
	if len(s.Assets) == 0 {
		return nil
	}
	currencies := make(map[common_type.UID]string, len(s.Assets))
	for _, a := range s.Assets {
		currencies[a.Balance.UID] = a.Balance.Currency
	}
	internal := internalTransfers(rows, currencies, false)

	scale := targetScale(target)
	converted := make([]*InvestmentFigures, len(s.Assets))
	var combined investmentSums
	for i, a := range s.Assets {
		rate := big.NewRat(1, 1)
		if cur := a.Balance.Currency; cur != target {
			var ok bool
			if rate, ok = rates[cur]; !ok {
				return fmt.Errorf("no exchange rate from %s to %s", cur, target)
			}
		}
		if a.Income == nil {
			combined.noIncome = true
			continue
		}
		sums, err := parseInvestmentFigures(a.InvestmentFigures)
		if err != nil {
			return err
		}
		own := sums.converted(rate, scale)
		f := own.figures(scale)
		converted[i] = &f
		// The combined figures leave out transfers between the assets before
		// converting, so that each asset is still rounded only once.
		if tr := internal[a.Balance.UID]; tr != nil {
			sums.leaveOut(tr)
			own = sums.converted(rate, scale)
		}
		combined.add(&own)
	}

	for i := range s.Assets {
		s.Assets[i].Converted = converted[i]
	}
	s.Combined = nil
	if !combined.noIncome {
		s.Combined = &InvestmentTotals{Currency: target, Count: len(s.Assets), InvestmentFigures: combined.figures(scale)}
	}
	return nil
}

// assetCurrencies maps each asset to its currency.
func assetCurrencies(assets []balance.Balance) map[common_type.UID]string {
	out := make(map[common_type.UID]string, len(assets))
	for _, b := range assets {
		out[b.UID] = b.Currency
	}
	return out
}

// buildInvestmentAsset is the return of b from its rows, with the exact sums
// and the scale they are shown at: b's, or a finer one that b's currency or
// one of its stored amounts has, so that no digit is lost.
func buildInvestmentAsset(b balance.Balance, rows []InvestmentRow, rates DayRates) (InvestmentAsset, investmentSums, int) {
	type paidOn struct{ currency, day string }
	type paid struct {
		sum   big.Rat
		scale int
		count int64
	}
	var sums investmentSums
	scale := max(targetScale(b.Currency), b.Scale)
	returns := map[paidOn]*big.Rat{}
	byCurrency := map[string]*paid{}
	var sale, bought LedgerPos // the last sale of the whole asset, and the last money put in
	for _, r := range rows {
		if r.Currency == b.Currency {
			scale = max(scale, r.Scale)
		}
		v := minorRat(r.SumMinor, r.Scale)
		if (r.Type == transaction.AssetPurchase || (r.Type == transaction.Transfer && !r.Out)) && r.Last.After(bought) {
			bought = r.Last
		}
		switch r.Type {
		case transaction.BeginningBalance, transaction.AssetPurchase:
			sums.invested.Add(&sums.invested, v)
		case transaction.Transfer:
			if r.Out {
				sums.takenOut.Add(&sums.takenOut, v)
			} else {
				sums.invested.Add(&sums.invested, v)
			}
		case transaction.BalanceAdjustment, transaction.Income:
			sums.valueChange.Add(&sums.valueChange, v)
		case transaction.AssetSale:
			gain := new(big.Rat)
			if r.GainMinor != nil {
				gain = minorRat(r.GainMinor, r.Scale)
			}
			sums.saleResult.Add(&sums.saleResult, gain)
			sums.takenOut.Add(&sums.takenOut, v)
			sums.takenOut.Add(&sums.takenOut, gain)
			if r.EntireSale.After(sale) {
				sale = r.EntireSale
			}
		case transaction.ReturnOnInvestment:
			k := paidOn{r.Currency, r.Day}
			if returns[k] == nil {
				returns[k] = new(big.Rat)
			}
			returns[k].Add(returns[k], v)
			p := byCurrency[r.Currency]
			if p == nil {
				p = &paid{scale: targetScale(r.Currency)}
				byCurrency[r.Currency] = p
			}
			p.sum.Add(&p.sum, v)
			p.scale = max(p.scale, r.Scale)
			p.count += r.Count
		}
	}

	current := minorRat(currentValue(b), b.Scale)
	// Buying it again does not show the asset again, so being hidden is not enough.
	sold := b.Hidden && sale != (LedgerPos{}) && !bought.After(sale)
	if sold {
		// What is left on the balance of a sold asset is written off.
		sums.valueChange.Sub(&sums.valueChange, current)
	} else {
		sums.value.Set(current)
	}

	// Each currency and day is converted and rounded once. In order, so that
	// the error always names the same missing rate.
	var missing *string
	keys := slices.SortedFunc(maps.Keys(returns), func(a, b paidOn) int {
		return cmp.Or(strings.Compare(a.currency, b.currency), strings.Compare(a.day, b.day))
	})
	for _, k := range keys {
		v := returns[k]
		if k.currency != b.Currency {
			rate, ok := rates.get(k.currency, k.day)
			if !ok {
				msg := fmt.Sprintf("no exchange rate from %s to %s on %s", k.currency, b.Currency, k.day)
				missing, sums.noIncome = &msg, true
				break
			}
			v = minorRat(roundToMinor(new(big.Rat).Mul(v, rate), scale), scale)
		}
		sums.income.Add(&sums.income, v)
	}

	asset := InvestmentAsset{
		Balance: BalanceRef{
			UID: b.UID, Name: b.Name, Type: b.Type, Kind: b.Type.Kind(),
			Currency: b.Currency, Hidden: b.Hidden, Amount: formatRat(current, scale),
		},
		Sold:              sold,
		InvestmentFigures: sums.figures(scale),
		IncomeByCurrency:  []InvestmentIncome{},
		Error:             missing,
	}
	for _, cur := range sortedKeys(byCurrency) {
		p := byCurrency[cur]
		at := p.scale
		if cur == b.Currency {
			at = scale
		}
		asset.IncomeByCurrency = append(asset.IncomeByCurrency, InvestmentIncome{
			Currency: cur, Amount: formatRat(&p.sum, at), Count: p.count,
		})
	}
	return asset, sums, scale
}

// investmentSums are InvestmentFigures as exact amounts (in currency units,
// not minor units), so that amounts of different scales add up.
type investmentSums struct {
	invested, value, takenOut, income, saleResult, valueChange big.Rat
	noIncome                                                   bool // an exchange rate for income is missing
}

func (s *investmentSums) add(o *investmentSums) {
	s.invested.Add(&s.invested, &o.invested)
	s.value.Add(&s.value, &o.value)
	s.takenOut.Add(&s.takenOut, &o.takenOut)
	s.income.Add(&s.income, &o.income)
	s.saleResult.Add(&s.saleResult, &o.saleResult)
	s.valueChange.Add(&s.valueChange, &o.valueChange)
	s.noIncome = s.noIncome || o.noIncome
}

// leaveOut removes transfers from the money put in and taken out.
func (s *investmentSums) leaveOut(t *transferSums) {
	s.invested.Sub(&s.invested, &t.in)
	s.takenOut.Sub(&s.takenOut, &t.out)
}

// converted is s at rate, each figure rounded once to scale.
func (s *investmentSums) converted(rate *big.Rat, scale int) investmentSums {
	out := investmentSums{noIncome: s.noIncome}
	conv := func(to, v *big.Rat) {
		to.Set(minorRat(roundToMinor(new(big.Rat).Mul(v, rate), scale), scale))
	}
	conv(&out.invested, &s.invested)
	conv(&out.value, &s.value)
	conv(&out.takenOut, &s.takenOut)
	conv(&out.income, &s.income)
	conv(&out.saleResult, &s.saleResult)
	conv(&out.valueChange, &s.valueChange)
	return out
}

// figures formats s at scale, which must hold every digit of its amounts, and
// adds the total return and its percentage.
func (s *investmentSums) figures(scale int) InvestmentFigures {
	f := InvestmentFigures{
		Invested:    formatRat(&s.invested, scale),
		Value:       formatRat(&s.value, scale),
		TakenOut:    formatRat(&s.takenOut, scale),
		SaleResult:  formatRat(&s.saleResult, scale),
		ValueChange: formatRat(&s.valueChange, scale),
	}
	if s.noIncome {
		return f
	}
	total := new(big.Rat).Add(&s.income, &s.saleResult)
	total.Add(total, &s.valueChange)
	f.Income, f.TotalReturn = new(formatRat(&s.income, scale)), new(formatRat(total, scale))
	if s.invested.Sign() > 0 {
		percent := new(big.Rat).Quo(total, &s.invested)
		percent.Mul(percent, big.NewRat(100, 1))
		f.ReturnPercent = new(formatRat(percent, percentScale))
	}
	return f
}

// parseInvestmentFigures reads back the amounts of figures that have Income.
func parseInvestmentFigures(f InvestmentFigures) (investmentSums, error) {
	var s investmentSums
	for _, p := range []struct {
		to     *big.Rat
		amount string
	}{
		{&s.invested, f.Invested}, {&s.value, f.Value}, {&s.takenOut, f.TakenOut},
		{&s.income, *f.Income}, {&s.saleResult, f.SaleResult}, {&s.valueChange, f.ValueChange},
	} {
		if _, ok := p.to.SetString(p.amount); !ok {
			return s, fmt.Errorf("invalid amount %q", p.amount)
		}
	}
	return s, nil
}

// transferSums are the transfers between one asset and others of the report.
type transferSums struct{ in, out big.Rat }

// internalTransfers sums, per asset, its transfers with the other assets of
// currencies; with sameCurrency only those with an asset of its own currency.
func internalTransfers(rows []InvestmentRow, currencies map[common_type.UID]string, sameCurrency bool) map[common_type.UID]*transferSums {
	out := map[common_type.UID]*transferSums{}
	for _, r := range rows {
		cur, ok := currencies[r.AssetUID]
		other, otherOK := currencies[r.OtherUID]
		if r.Type != transaction.Transfer || !ok || !otherOK || (sameCurrency && other != cur) {
			continue
		}
		t := out[r.AssetUID]
		if t == nil {
			t = &transferSums{}
			out[r.AssetUID] = t
		}
		to := &t.in
		if r.Out {
			to = &t.out
		}
		to.Add(to, minorRat(r.SumMinor, r.Scale))
	}
	return out
}

// minorRat is the amount of v minor units at scale.
func minorRat(v *big.Int, scale int) *big.Rat {
	return new(big.Rat).SetFrac(v, money.Pow10(scale))
}

// formatRat is x as a decimal string at scale, rounded half away from zero.
func formatRat(x *big.Rat, scale int) string {
	return money.FormatBigAmount(roundToMinor(x, scale), scale)
}
