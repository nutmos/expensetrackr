package report

import (
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

func TestBuildBalanceMovementMonths(t *testing.T) {
	loc := time.FixedZone("+07", 7*3600)
	at := func(s string) time.Time { v, _ := time.ParseInLocation("2006-01-02 15:04", s, loc); return v }
	b := bal("Wallet", balance.TypePaymentAccount, "THB", 2, 100000) // 1000.00 now
	tx := func(typ transaction.Type, minor int64, when string) transaction.Transaction {
		return transaction.Transaction{Type: typ, BalanceUID: b.UID, AmountMinor: minor, SpentTime: at(when)}
	}
	inRange := []transaction.Transaction{
		tx(transaction.Expense, 5000, "2026-03-31 23:59"), // listed out of order on purpose
		tx(transaction.Income, 20000, "2026-01-20 10:00"),
		tx(transaction.Expense, 1000, "2026-02-01 00:00"),
	}
	after := []transaction.Transaction{tx(transaction.Income, 10000, "2026-04-02 09:00")}
	start, end := at("2026-01-15 00:00"), at("2026-04-01 00:00").Add(-time.Nanosecond)

	got, err := BuildBalanceMovement(b, inRange, after, start, end, IntervalMonth)
	if err != nil {
		t.Fatal(err)
	}
	// closing = 1000 - 100 (after) = 900; net = 200 - 10 - 50 = 140; opening = 760.
	if got.OpeningAmount != "760.00" || got.ClosingAmount != "900.00" || got.Net != "140.00" || got.Count != 3 {
		t.Errorf("totals: %+v", got)
	}
	want := []MovementPoint{
		{Date: "2026-01-15", EndDate: "2026-01-31", Amount: "960.00", MoneyIn: "200.00", MoneyOut: "0.00", Count: 1},
		{Date: "2026-02-01", EndDate: "2026-02-28", Amount: "950.00", MoneyIn: "0.00", MoneyOut: "10.00", Count: 1},
		{Date: "2026-03-01", EndDate: "2026-03-31", Amount: "900.00", MoneyIn: "0.00", MoneyOut: "50.00", Count: 1},
	}
	if len(got.Points) != len(want) {
		t.Fatalf("points: %+v", got.Points)
	}
	for i := range want {
		if got.Points[i] != want[i] {
			t.Errorf("point %d: got %+v, want %+v", i, got.Points[i], want[i])
		}
	}
	if got.Low != (MovementExtreme{"900.00", "2026-03-31"}) || got.High != (MovementExtreme{"960.00", "2026-01-31"}) {
		t.Errorf("low %+v high %+v", got.Low, got.High)
	}

	if _, err := BuildBalanceMovement(b, nil, nil, at("2020-01-01 00:00"), end, IntervalDay); !errors.Is(err, ErrTooManyPoints) {
		t.Errorf("too many days: %v", err)
	}
	if AutoInterval(start, start.Add(24*time.Hour)) != IntervalDay || AutoInterval(start, start.AddDate(1, 0, 0)) != IntervalWeek ||
		AutoInterval(start, start.AddDate(3, 0, 0)) != IntervalMonth {
		t.Error("AutoInterval")
	}
}

func TestConvertBalanceMovement(t *testing.T) {
	m := BalanceMovement{
		Balance:       BalanceRef{Type: balance.TypeCreditCard, Currency: "USD"},
		OpeningAmount: "0.05", ClosingAmount: "-0.05", MoneyIn: "0.10", MoneyOut: "0.00", Net: "0.10",
		Low: MovementExtreme{"-0.05", "2026-01-02"}, High: MovementExtreme{"0.05", "2026-01-01"},
		Points: []MovementPoint{{Date: "2026-01-02", EndDate: "2026-01-02", Amount: "-0.05", MoneyIn: "0.10", MoneyOut: "0.00", Count: 1}},
	}
	got, err := ConvertBalanceMovement(m, "JPY", big.NewRat(150, 1)) // no minor units; 7.5 rounds away from zero
	if err != nil {
		t.Fatal(err)
	}
	// The debt went from 8 to -8, so the value went up by 16 (money in is 15).
	if got.Currency != "JPY" || got.OpeningAmount != "8" || got.ClosingAmount != "-8" || got.Net != "16" || got.MoneyIn != "15" ||
		got.Low != (MovementExtreme{"-8", "2026-01-02"}) || got.High != (MovementExtreme{"8", "2026-01-01"}) {
		t.Errorf("converted: %+v", got)
	}
	if want := (MovementPoint{Date: "2026-01-02", EndDate: "2026-01-02", Amount: "-8", MoneyIn: "15", MoneyOut: "0", Count: 1}); len(got.Points) != 1 || got.Points[0] != want {
		t.Errorf("points: %+v", got.Points)
	}
	if m.Points[0].Amount != "-0.05" {
		t.Errorf("the original points changed: %+v", m.Points)
	}
}
