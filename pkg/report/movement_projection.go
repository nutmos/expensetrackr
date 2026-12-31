package report

import (
	"math/big"
	"sort"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/timerange"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// ProjectedMovement is the body of GET /api/reports/balance-movement with
// ?projected=true (issue #409): the same report and where the balance is
// heading.
type ProjectedMovement struct {
	BalanceMovement
	Projection *MovementProjection `json:"projection"` // null when the range ends before today
}

// MovementProjection is the recorded movement from today on, plus the effect
// of the planned transactions.
type MovementProjection struct {
	Count int `json:"count"` // planned transactions counted
	// Low and High are end-of-day amounts whatever the interval, so that a
	// month doesn't hide the day an account runs short. For a liability they
	// are debts: High is its worst day.
	Low    MovementExtreme  `json:"low"`
	High   MovementExtreme  `json:"high"`
	Points []ProjectedPoint `json:"points"` // from the period today is in; the same periods as the report's points
	// Converted is null when the exchange rate could not be looked up.
	Converted *ProjectionAmounts `json:"converted"`
}

// ProjectedPoint is the projected balance at the end of one period.
type ProjectedPoint struct {
	Date    string `json:"date"`
	EndDate string `json:"end_date"`
	Amount  string `json:"amount"`
	Count   int    `json:"count"` // planned transactions first counted in the period
}

// ProjectionAmounts are the amounts of a projection in another currency.
type ProjectionAmounts struct {
	Currency string           `json:"currency"`
	Low      MovementExtreme  `json:"low"`
	High     MovementExtreme  `json:"high"`
	Points   []ProjectedPoint `json:"points"`
}

// BuildMovementProjection projects b from today (the start of the day, in the
// report's time zone) to end, or returns nil when end is before today. The
// other arguments are those of BuildBalanceMovement, whose limit on the
// number of points must have been checked, and planned: every planned
// transaction that uses b up to end, however old. One dated before today has
// not been posted yet, so it counts from today.
func BuildMovementProjection(b balance.Balance, inRange, after, planned []transaction.Transaction, start, end, today time.Time, interval string) *MovementProjection {
	if end.Before(today) {
		return nil
	}
	liability := b.Type.IsLiability()

	type change struct {
		at      time.Time
		delta   *big.Int
		planned int // 1 for a planned transaction
	}
	// Work back from the current amount to the start of the range, like
	// BuildBalanceMovement: it already includes posted transactions dated in
	// the future.
	opening := currentValue(b)
	for _, tx := range after {
		opening.Sub(opening, valueDelta(b, tx))
	}
	changes := make([]change, 0, len(inRange)+len(planned))
	for _, tx := range inRange {
		d := valueDelta(b, tx)
		opening.Sub(opening, d)
		changes = append(changes, change{at: tx.SpentTime, delta: d})
	}
	first := today // the first projected day
	if start.After(first) {
		first = start
	}
	for _, tx := range planned {
		at := tx.SpentTime
		if at.Before(first) {
			at = first
		}
		changes = append(changes, change{at: at, delta: valueDelta(b, tx), planned: 1})
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].at.Before(changes[j].at) })
	if liability { // from here on amounts are as shown: a debt goes the other way
		opening.Neg(opening)
		for _, c := range changes {
			c.delta.Neg(c.delta)
		}
	}

	f := func(v *big.Int) string { return money.FormatBigAmount(v, b.Scale) }
	res := &MovementProjection{Count: len(planned), Points: []ProjectedPoint{}}

	// The amount at the end of the first day and of every later day with a
	// change.
	day, running := first, new(big.Int).Set(opening)
	var low, high *big.Int
	endOfDay := func() {
		e := MovementExtreme{Amount: f(running), Date: day.Format(time.DateOnly)}
		if low == nil || running.Cmp(low) < 0 {
			low, res.Low = new(big.Int).Set(running), e
		}
		if high == nil || running.Cmp(high) > 0 {
			high, res.High = new(big.Int).Set(running), e
		}
	}
	for _, c := range changes {
		if !c.at.Before(timerange.NextDay(day)) {
			endOfDay()
			day = timerange.StartOfDay(c.at.In(end.Location()))
		}
		running.Add(running, c.delta)
	}
	endOfDay()

	running.Set(opening)
	i := 0
	for cur := start; !cur.After(end); {
		next := nextBoundary(cur, interval)
		last := next.Add(-time.Nanosecond)
		if last.After(end) {
			last = end
		}
		n := 0
		for ; i < len(changes) && changes[i].at.Before(next); i++ {
			running.Add(running, changes[i].delta)
			n += changes[i].planned
		}
		if !last.Before(today) {
			res.Points = append(res.Points, ProjectedPoint{
				Date: cur.Format(time.DateOnly), EndDate: last.Format(time.DateOnly), Amount: f(running), Count: n,
			})
		}
		cur = next
	}
	return res
}

// Convert returns the amounts of p in target at rate (units of target per 1
// unit of the balance's currency), rounded like ConvertBalanceMovement.
func (p MovementProjection) Convert(target string, rate *big.Rat) (*ProjectionAmounts, error) {
	scale := targetScale(target)
	var firstErr error
	conv := func(amount string) string {
		v, err := convertAmount(amount, rate, scale)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return money.FormatBigAmount(v, scale)
	}
	out := &ProjectionAmounts{
		Currency: target,
		Low:      MovementExtreme{Amount: conv(p.Low.Amount), Date: p.Low.Date},
		High:     MovementExtreme{Amount: conv(p.High.Amount), Date: p.High.Date},
		Points:   make([]ProjectedPoint, 0, len(p.Points)),
	}
	for _, pt := range p.Points {
		pt.Amount = conv(pt.Amount)
		out.Points = append(out.Points, pt)
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}
