package report

import (
	"fmt"
	"math/big"
	"sort"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/money"
)

// ---- All currencies combined (issue #245) ------------------------------------
//
// The per-currency sections stay exact; the combined section converts every
// currency into one target currency (the user's base currency unless the
// request names another) at exchange rates looked up by the API layer. Each
// group of amounts is converted and rounded (half away from zero) to the
// target's minor units once, then summed, so the category amounts of the
// combined section still add up to its totals.
//
// Income and expenses (and budgets) convert at daily rates: a group is one
// currency, category and day, converted at the rate of that day, like the
// rate a transfer on that day would use. Assets and liabilities are balances
// as of now, converted at the latest rates. Balance movements use the latest
// rate for the whole range (ConvertBalanceMovement).

// Conversion methods (Conversion.Method).
const (
	MethodDaily  = "daily"  // each day's amounts at that day's rate
	MethodLatest = "latest" // everything at the latest rate
)

// Conversion describes how the combined section was made.
type Conversion struct {
	Currency string `json:"currency"` // the target currency
	Method   string `json:"method"`   // MethodDaily or MethodLatest
	// Rates are the rates used (to = Currency), by from currency and then
	// date: one per other currency with MethodLatest, one per distinct
	// rate date with MethodDaily.
	Rates []fx.Quote `json:"rates"`
	// Error says why the report has no combined section (a rate could not
	// be looked up); null when it has one.
	Error *string `json:"error"`
}

// DayRates are exchange rates into one target currency by day:
// DayRates[from][day] is the number of target units per 1 unit of from for
// amounts spent on day (YYYY-MM-DD).
type DayRates map[string]map[string]*big.Rat

func (d DayRates) get(cur, day string) (*big.Rat, bool) {
	r, ok := d[cur][day]
	return r, ok
}

// FlowDays maps each currency of rows other than target to the days it has
// rows on, alphabetical: the daily rates CombineIncomeExpense needs.
func FlowDays(rows []FlowRow, target string) map[string][]string {
	need := map[string]map[string]bool{}
	for _, r := range rows {
		if r.Currency == target {
			continue
		}
		if need[r.Currency] == nil {
			need[r.Currency] = map[string]bool{}
		}
		need[r.Currency][r.Day] = true
	}
	out := make(map[string][]string, len(need))
	for cur, days := range need {
		out[cur] = sortedKeys(days)
	}
	return out
}

// ParseDayRates turns the quotes looked up for each currency and day
// (quotes[from][day]) into DayRates, and returns the distinct quotes used,
// ordered by from currency and then date.
func ParseDayRates(quotes map[string]map[string]fx.Quote) (DayRates, []fx.Quote, error) {
	out := make(DayRates, len(quotes))
	used := []fx.Quote{}
	seen := map[fx.Quote]bool{}
	for cur, days := range quotes {
		out[cur] = make(map[string]*big.Rat, len(days))
		for day, q := range days {
			r, ok := new(big.Rat).SetString(q.Rate)
			if !ok || r.Sign() <= 0 {
				return nil, nil, fmt.Errorf("invalid rate %q for %s", q.Rate, cur)
			}
			out[cur][day] = r
			if !seen[q] {
				seen[q] = true
				used = append(used, q)
			}
		}
	}
	sort.Slice(used, func(i, j int) bool {
		if used[i].From != used[j].From {
			return used[i].From < used[j].From
		}
		return used[i].Date < used[j].Date
	})
	return out, used, nil
}

// BalanceCurrencies returns the distinct currencies of the balances counted
// by the assets & liabilities report, alphabetical.
func BalanceCurrencies(items []balance.Balance) []string {
	seen := map[string]bool{}
	for _, b := range items {
		if positionAmount(b) != nil {
			seen[b.Currency] = true
		}
	}
	return sortedKeys(seen)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// positionAmount is the amount the assets & liabilities report counts for b
// (balance of an asset, debt of a liability), or nil if none.
func positionAmount(b balance.Balance) *int64 {
	if b.Type.IsAsset() {
		return b.BalanceMinor
	} else if b.Type.IsLiability() {
		return b.DebtMinor
	}
	return nil
}

// ParseRates turns quotes into the rate map the Combine functions take
// (units of the target per 1 unit of the quote's from currency).
func ParseRates(quotes []fx.Quote) (map[string]*big.Rat, error) {
	out := make(map[string]*big.Rat, len(quotes))
	for _, q := range quotes {
		r, ok := new(big.Rat).SetString(q.Rate)
		if !ok || r.Sign() <= 0 {
			return nil, fmt.Errorf("invalid rate %q for %s", q.Rate, q.From)
		}
		out[q.From] = r
	}
	return out, nil
}

// convertMinor converts v (minor units at scale from) at rate into minor
// units at scale to, rounding half away from zero.
func convertMinor(v *big.Int, from int, rate *big.Rat, to int) *big.Int {
	x := new(big.Rat).SetFrac(v, money.Pow10(from))
	return roundToMinor(x.Mul(x, rate), to)
}

// roundToMinor is the amount x in minor units at scale, rounded half away
// from zero.
func roundToMinor(x *big.Rat, scale int) *big.Int {
	x = new(big.Rat).Mul(x, new(big.Rat).SetInt(money.Pow10(scale)))
	num, den := new(big.Int).Abs(x.Num()), x.Denom()
	// floor(|x| + 1/2) = (2|num| + den) / (2 den)
	q := new(big.Int).Quo(new(big.Int).Add(new(big.Int).Lsh(num, 1), den), new(big.Int).Lsh(den, 1))
	if x.Sign() < 0 {
		q.Neg(q)
	}
	return q
}

// targetScale is the minor-unit digits of target (2 for an unknown code).
func targetScale(target string) int {
	if s, ok := money.MinorUnits(target); ok {
		return s
	}
	return 2
}

// CombineIncomeExpense is the income & expense report of rows with every
// currency converted into target, each row at the rate of its day. rates
// must hold a rate for every currency and day of rows other than target
// (see FlowDays). Returns nil when rows has nothing to report.
func CombineIncomeExpense(rows []FlowRow, names map[common_type.UID]string, target string, rates DayRates) (*CurrencyFlow, error) {
	scale := targetScale(target)
	conv := make([]FlowRow, 0, len(rows))
	for _, r := range rows {
		c := r
		c.Currency, c.Scale = target, scale
		if r.Currency == target {
			c.SumMinor = money.RescaleMinor(r.SumMinor, r.Scale, scale)
		} else {
			rate, ok := rates.get(r.Currency, r.Day)
			if !ok {
				return nil, fmt.Errorf("no exchange rate from %s to %s on %s", r.Currency, target, r.Day)
			}
			c.SumMinor = convertMinor(r.SumMinor, r.Scale, rate, scale)
		}
		conv = append(conv, c)
	}
	out := BuildIncomeExpense(conv, names)
	if len(out) == 0 {
		return nil, nil
	}
	return &out[0], nil
}

// CombineAssetsLiabilities is the assets & liabilities report of items with
// every balance converted into target (see CombineIncomeExpense). The
// accounts of other currencies carry their own amount and currency in
// original_amount / original_currency.
func CombineAssetsLiabilities(items []balance.Balance, target string, rates map[string]*big.Rat) (*CurrencyPosition, error) {
	scale := targetScale(target)
	conv := make([]balance.Balance, 0, len(items))
	orig := map[string]balance.Balance{}
	for _, b := range items {
		v := positionAmount(b)
		if v == nil {
			continue
		}
		var m *big.Int
		if b.Currency == target {
			m = money.RescaleMinor(big.NewInt(*v), b.Scale, scale)
		} else {
			rate, ok := rates[b.Currency]
			if !ok {
				return nil, fmt.Errorf("no exchange rate from %s to %s", b.Currency, target)
			}
			m = convertMinor(big.NewInt(*v), b.Scale, rate, scale)
		}
		if !m.IsInt64() {
			return nil, fmt.Errorf("%s converted to %s is out of range", b.Name, target)
		}
		n := m.Int64()
		c := b
		c.Currency, c.Scale = target, scale
		c.BalanceMinor, c.DebtMinor = nil, nil
		if b.Type.IsAsset() {
			c.BalanceMinor = &n
		} else {
			c.DebtMinor = &n
		}
		conv = append(conv, c)
		orig[string(b.UID)] = b
	}
	out := BuildAssetsLiabilities(conv)
	if len(out) == 0 {
		return nil, nil
	}
	p := &out[0]
	for i := range p.Accounts {
		a := &p.Accounts[i]
		b := orig[string(a.UID)]
		if b.Currency != target {
			cur, amt := b.Currency, money.FormatAmount(*positionAmount(b), b.Scale)
			a.OriginalCurrency, a.OriginalAmount = &cur, &amt
		}
	}
	return p, nil
}
