package report

import (
	"math"
	"math/big"
	"slices"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

func TestBuildMovementProjection(t *testing.T) {
	loc := time.FixedZone("+07", 7*3600)
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	b := bal("Wallet", balance.TypePaymentAccount, "THB", 2, 100000) // 1000.00 now
	tx := func(typ transaction.Type, minor int64, when string) transaction.Transaction {
		return transaction.Transaction{Type: typ, BalanceUID: b.UID, AmountMinor: minor, SpentTime: at(when)}
	}
	endOf := func(day string) time.Time { return at(day+" 00:00").AddDate(0, 0, 1).Add(-time.Nanosecond) }
	inRange := []transaction.Transaction{
		tx(transaction.Expense, 5000, "2026-04-20 10:00"), // posted, dated in the future: in the current amount already
		tx(transaction.Income, 20000, "2026-03-02 10:00"),
	}
	after := []transaction.Transaction{tx(transaction.Expense, 7000, "2026-07-01 10:00")}
	planned := []transaction.Transaction{
		tx(transaction.Income, 200000, "2026-04-25 09:00"),
		tx(transaction.Expense, 130000, "2026-04-02 00:00"), // rent, before the salary of the same month
		tx(transaction.Expense, 1000, "2025-12-31 09:00"),   // its date has passed, even before the range
		tx(transaction.Expense, 500, "2026-03-10 08:00"),    // earlier today
	}
	start, end, today := at("2026-02-10 00:00"), endOf("2026-05-31"), at("2026-03-10 00:00")

	got := BuildMovementProjection(b, inRange, after, planned, start, end, today, IntervalMonth)
	want := []ProjectedPoint{
		{"2026-03-01", "2026-03-31", "1105.00", 2}, // 1120 recorded - 10 - 5
		{"2026-04-01", "2026-04-30", "1755.00", 2}, // 1070 recorded - 15 - 1300 + 2000
		{"2026-05-01", "2026-05-31", "1755.00", 0},
	}
	if got.Count != 4 || !slices.Equal(got.Points, want) {
		t.Errorf("points: %+v", got)
	}
	// Low is by day, so the rent shows although April ends well.
	if got.Low != (MovementExtreme{"-245.00", "2026-04-20"}) || got.High != (MovementExtreme{"1755.00", "2026-04-25"}) {
		t.Errorf("low %+v high %+v", got.Low, got.High)
	}

	// Nothing planned: the recorded points from today on.
	m, err := BuildBalanceMovement(b, inRange, after, start, end, IntervalWeek)
	if err != nil {
		t.Fatal(err)
	}
	got = BuildMovementProjection(b, inRange, after, nil, start, end, today, IntervalWeek)
	recorded := m.Points[len(m.Points)-len(got.Points):]
	if recorded[0].Date != "2026-03-09" { // the week today is in
		t.Errorf("first projected week: %+v", got.Points[0])
	}
	for i, p := range got.Points {
		if r := recorded[i]; p != (ProjectedPoint{r.Date, r.EndDate, r.Amount, 0}) {
			t.Errorf("point %d: projected %+v, recorded %+v", i, p, r)
		}
	}

	// A range after today starts with what is planned before it.
	start = at("2026-04-10 00:00")
	got = BuildMovementProjection(b, inRange, after, planned, start, end, today, IntervalMonth)
	if got.Points[0] != (ProjectedPoint{"2026-04-10", "2026-04-30", "1755.00", 4}) || got.Low.Date != "2026-04-20" ||
		got.High.Date != "2026-04-25" {
		t.Errorf("range after today: %+v", got)
	}

	// Today is the last day of the range, then the day after it.
	if got = BuildMovementProjection(b, nil, nil, planned[2:], today, endOf("2026-03-10"), today, IntervalDay); got == nil ||
		len(got.Points) != 1 || got.Points[0].Amount != "985.00" || got.Low != (MovementExtreme{"985.00", "2026-03-10"}) {
		t.Errorf("range ending today: %+v", got)
	}
	if got = BuildMovementProjection(b, nil, nil, planned, at("2026-03-01 00:00"), endOf("2026-03-09"), today, IntervalDay); got != nil {
		t.Errorf("range before today: %+v", got)
	}
}

// A debt goes the other way, and sums beyond 64 bits are exact.
func TestMovementProjectionDebt(t *testing.T) {
	debt := int64(math.MaxInt64)
	b := balance.Balance{UID: "card", Type: balance.TypeCreditCard, Currency: "USD", Scale: 2, DebtMinor: &debt}
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	planned := []transaction.Transaction{
		{Type: transaction.Expense, BalanceUID: "card", AmountMinor: math.MaxInt64, SpentTime: day.AddDate(0, 0, 1)},
		{Type: transaction.RepayDebt, BalanceUID: "cash", ToBalanceUID: &b.UID, AmountMinor: math.MaxInt64, SpentTime: day.AddDate(0, 0, 2)},
		{Type: transaction.Income, BalanceUID: "card", AmountMinor: 7, SpentTime: day.AddDate(0, 0, 2)},
	}
	got := BuildMovementProjection(b, nil, nil, planned, day, day.AddDate(0, 0, 3).Add(-time.Nanosecond), day, IntervalDay)
	if got.High != (MovementExtreme{"184467440737095516.14", "2026-03-11"}) || got.Low != (MovementExtreme{"92233720368547758.00", "2026-03-12"}) {
		t.Errorf("low %+v high %+v", got.Low, got.High)
	}
	conv, err := got.Convert("JPY", big.NewRat(100, 1))
	if err != nil {
		t.Fatal(err)
	}
	if conv.Currency != "JPY" || conv.Points[1].Amount != "18446744073709551614" || conv.High.Amount != conv.Points[1].Amount || conv.Low.Date != "2026-03-12" ||
		got.Points[1].Amount != "184467440737095516.14" {
		t.Errorf("converted: %+v", conv)
	}
}
