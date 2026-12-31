package report

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/timerange"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// ---- Balance movement ---------------------------------------------------------
//
// How one balance moved over a time range (issue #246), drawn as a line graph:
// the balance (asset) or debt (liability) at the end of every day, week or
// month of the range, with the money in and out of each period.

// Movement intervals: the length of one point of the line.
const (
	IntervalAuto  = "auto"
	IntervalDay   = "day"
	IntervalWeek  = "week" // ISO weeks, Monday to Sunday
	IntervalMonth = "month"
)

// Intervals are the accepted ?interval= values.
var Intervals = []string{IntervalAuto, IntervalDay, IntervalWeek, IntervalMonth}

// MaxMovementPoints bounds the points of one balance movement report.
const MaxMovementPoints = 1000

// ErrTooManyPoints is returned when the range holds more than
// MaxMovementPoints periods of the requested interval.
var ErrTooManyPoints = errors.New("too many points")

// AutoInterval is the interval used for interval=auto: days up to about two
// months, weeks up to about two years, months beyond.
func AutoInterval(start, end time.Time) string {
	days := end.Sub(start).Hours() / 24
	switch {
	case days <= 62:
		return IntervalDay
	case days <= 731:
		return IntervalWeek
	default:
		return IntervalMonth
	}
}

// MovementPoint is the balance at the end of one period.
type MovementPoint struct {
	Date     string `json:"date"`      // first day of the period (YYYY-MM-DD, in tz; the range start for the first period)
	EndDate  string `json:"end_date"`  // last day of the period (YYYY-MM-DD, in tz; the range end for the last period)
	Amount   string `json:"amount"`    // balance (asset) or debt (liability) at the end of the period
	MoneyIn  string `json:"money_in"`  // value added in the period (for a liability: repayments)
	MoneyOut string `json:"money_out"` // value taken in the period (for a liability: charges)
	Count    int    `json:"count"`     // transactions in the period
}

// MovementExtreme is the lowest or highest end-of-period amount.
type MovementExtreme struct {
	Amount string `json:"amount"`
	Date   string `json:"date"` // end_date of the period it was reached in (the first one on a tie)
}

// BalanceMovement is the body of GET /api/reports/balance-movement.
type BalanceMovement struct {
	Report        string          `json:"report"` // "balance-movement"
	Balance       BalanceRef      `json:"balance"`
	From          string          `json:"from"`     // start of the first period (RFC 3339, in tz)
	To            string          `json:"to"`       // end of the last period (RFC 3339, in tz)
	Interval      string          `json:"interval"` // day, week or month (auto resolved)
	OpeningAmount string          `json:"opening_amount"`
	ClosingAmount string          `json:"closing_amount"`
	MoneyIn       string          `json:"money_in"`
	MoneyOut      string          `json:"money_out"`
	Net           string          `json:"net"` // money_in - money_out (change in value)
	Count         int             `json:"count"`
	Low           MovementExtreme `json:"low"`
	High          MovementExtreme `json:"high"`
	Points        []MovementPoint `json:"points"` // oldest first, one per period
	// Converted is the same movement in Conversion.Currency (issue #381);
	// null when the exchange rate could not be looked up.
	Converted  *MovementAmounts `json:"converted"`
	Conversion *Conversion      `json:"conversion"`
}

// MovementAmounts are the amounts of a balance movement converted into
// another currency, all at one rate, so that the line moves only when money
// does and balances in different currencies can share one axis.
type MovementAmounts struct {
	Currency      string          `json:"currency"`
	OpeningAmount string          `json:"opening_amount"`
	ClosingAmount string          `json:"closing_amount"`
	MoneyIn       string          `json:"money_in"`
	MoneyOut      string          `json:"money_out"`
	Net           string          `json:"net"` // change in value between the converted opening and closing amounts
	Low           MovementExtreme `json:"low"`
	High          MovementExtreme `json:"high"`
	Points        []MovementPoint `json:"points"`
}

// ConvertBalanceMovement converts the amounts of m into target at rate
// (units of target per 1 unit of the balance's currency). Each amount is
// rounded on its own, half away from zero; the net is the difference of the
// converted opening and closing amounts, so those three always agree.
func ConvertBalanceMovement(m BalanceMovement, target string, rate *big.Rat) (*MovementAmounts, error) {
	scale := targetScale(target)
	var firstErr error
	minor := func(amount string) *big.Int {
		v, err := convertAmount(amount, rate, scale)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return v
	}
	conv := func(amount string) string { return money.FormatBigAmount(minor(amount), scale) }

	net := new(big.Int).Sub(minor(m.ClosingAmount), minor(m.OpeningAmount))
	if m.Balance.Type.IsLiability() { // the amounts are debts
		net.Neg(net)
	}
	out := &MovementAmounts{
		Currency:      target,
		OpeningAmount: conv(m.OpeningAmount),
		ClosingAmount: conv(m.ClosingAmount),
		MoneyIn:       conv(m.MoneyIn),
		MoneyOut:      conv(m.MoneyOut),
		Net:           money.FormatBigAmount(net, scale),
		Low:           MovementExtreme{Amount: conv(m.Low.Amount), Date: m.Low.Date},
		High:          MovementExtreme{Amount: conv(m.High.Amount), Date: m.High.Date},
		Points:        make([]MovementPoint, 0, len(m.Points)),
	}
	for _, p := range m.Points {
		p.Amount, p.MoneyIn, p.MoneyOut = conv(p.Amount), conv(p.MoneyIn), conv(p.MoneyOut)
		out.Points = append(out.Points, p)
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// convertAmount is a decimal amount at rate, in minor units of scale (0 on
// error).
func convertAmount(amount string, rate *big.Rat, scale int) (*big.Int, error) {
	r, ok := new(big.Rat).SetString(amount)
	if !ok {
		return new(big.Int), fmt.Errorf("invalid amount %q", amount)
	}
	return roundToMinor(r.Mul(r, rate), scale), nil
}

// currentValue is b's current value in minor units: a debt is negative.
func currentValue(b balance.Balance) *big.Int {
	v := new(big.Int)
	if b.BalanceMinor != nil {
		v.SetInt64(*b.BalanceMinor)
	} else if b.DebtMinor != nil {
		v.SetInt64(*b.DebtMinor)
		v.Neg(v)
	}
	return v
}

// nextBoundary is the start of the period after the one t is in.
func nextBoundary(t time.Time, interval string) time.Time {
	loc := t.Location()
	switch interval {
	case IntervalWeek:
		wd := (int(t.Weekday()) + 6) % 7 // Monday = 0
		return time.Date(t.Year(), t.Month(), t.Day()-wd+7, 0, 0, 0, 0, loc)
	case IntervalMonth:
		return timerange.NextMonth(t)
	default:
		return timerange.NextDay(t)
	}
}

// MovementPeriods counts the periods of interval in [start, end], or returns
// ErrTooManyPoints past MaxMovementPoints.
func MovementPeriods(start, end time.Time, interval string) (int, error) {
	n := 0
	for cur := start; !cur.After(end); cur = nextBoundary(cur, interval) {
		n++
		if n > MaxMovementPoints {
			return n, fmt.Errorf("%w: more than %d %ss", ErrTooManyPoints, MaxMovementPoints, interval)
		}
	}
	return n, nil
}

// BuildBalanceMovement builds the movement of b over [start, end] (both in
// the report's time zone, start <= end) with one point per period of
// interval (day, week or month). inRange holds the transactions that use b
// spent in the range, after those spent after it (to work back from b's
// current amount); both may be in any order.
func BuildBalanceMovement(b balance.Balance, inRange, after []transaction.Transaction, start, end time.Time, interval string) (BalanceMovement, error) {
	if _, err := MovementPeriods(start, end, interval); err != nil {
		return BalanceMovement{}, err
	}
	liability := b.Type.IsLiability()
	f := func(v *big.Int) string { return money.FormatBigAmount(v, b.Scale) }
	shown := func(v *big.Int) string {
		if liability {
			return f(new(big.Int).Neg(v))
		}
		return f(v)
	}

	current := currentValue(b)
	closing := new(big.Int).Set(current)
	for _, tx := range after {
		closing.Sub(closing, valueDelta(b, tx))
	}

	txs := append([]transaction.Transaction(nil), inRange...)
	sort.SliceStable(txs, func(i, j int) bool { return txs[i].SpentTime.Before(txs[j].SpentTime) })

	var in, out big.Int
	for _, tx := range txs {
		if d := valueDelta(b, tx); d.Sign() >= 0 {
			in.Add(&in, d)
		} else {
			out.Sub(&out, d)
		}
	}
	net := new(big.Int).Sub(&in, &out)
	opening := new(big.Int).Sub(closing, net)

	// Value compares in the user's terms: a lower debt is a lower amount.
	cmpShown := func(a, b *big.Int) int {
		if liability {
			return b.Cmp(a)
		}
		return a.Cmp(b)
	}

	res := BalanceMovement{
		Report: BalanceMovementID,
		Balance: BalanceRef{
			UID: b.UID, Name: b.Name, Type: b.Type, Kind: b.Type.Kind(),
			Currency: b.Currency, Hidden: b.Hidden, Amount: shown(current),
		},
		From:          start.Format(time.RFC3339),
		To:            end.Format(time.RFC3339),
		Interval:      interval,
		OpeningAmount: shown(opening),
		ClosingAmount: shown(closing),
		MoneyIn:       f(&in),
		MoneyOut:      f(&out),
		Net:           f(net),
		Count:         len(txs),
		Points:        []MovementPoint{},
	}

	running := new(big.Int).Set(opening)
	var low, high *big.Int
	i := 0
	for cur := start; !cur.After(end); {
		next := nextBoundary(cur, interval)
		last := next.Add(-time.Nanosecond)
		if last.After(end) {
			last = end
		}
		var pin, pout big.Int
		n := 0
		for ; i < len(txs) && txs[i].SpentTime.Before(next); i++ {
			d := valueDelta(b, txs[i])
			running.Add(running, d)
			if d.Sign() >= 0 {
				pin.Add(&pin, d)
			} else {
				pout.Sub(&pout, d)
			}
			n++
		}
		p := MovementPoint{
			Date:     cur.Format(time.DateOnly),
			EndDate:  last.Format(time.DateOnly),
			Amount:   shown(running),
			MoneyIn:  f(&pin),
			MoneyOut: f(&pout),
			Count:    n,
		}
		if low == nil || cmpShown(running, low) < 0 {
			low = new(big.Int).Set(running)
			res.Low = MovementExtreme{Amount: p.Amount, Date: p.EndDate}
		}
		if high == nil || cmpShown(running, high) > 0 {
			high = new(big.Int).Set(running)
			res.High = MovementExtreme{Amount: p.Amount, Date: p.EndDate}
		}
		res.Points = append(res.Points, p)
		cur = next
	}
	return res, nil
}
