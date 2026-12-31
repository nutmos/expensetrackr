package report

import (
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

// asset is an other_asset whose uid is its name.
func asset(name, cur string, scale int, v int64) balance.Balance {
	return bal(name, balance.TypeOtherAsset, cur, scale, v)
}

func hidden(b balance.Balance) balance.Balance { b.Hidden = true; return b }

// flow is a row of asset in cur at scale.
func flow(assetUID common_type.UID, typ transaction.Type, cur string, scale int, sum int64) InvestmentRow {
	return InvestmentRow{AssetUID: assetUID, Type: typ, Currency: cur, Scale: scale, SumMinor: big.NewInt(sum), Count: 1}
}

// on is a place in the ledger on day d of the month (sales are on the 10th,
// with id 100).
func on(d int, id int64) LedgerPos {
	return LedgerPos{SpentAtUnix: time.Date(2026, 11, d, 12, 0, 0, 0, time.UTC).Unix(), ID: id}
}

// lastOn is r with its last transaction on day d, recorded before the sales.
func lastOn(d int, r InvestmentRow) InvestmentRow { r.Last = on(d, 50); return r }

func sale(assetUID common_type.UID, cur string, scale int, principal, gain int64, entire bool) InvestmentRow {
	r := flow(assetUID, transaction.AssetSale, cur, scale, principal)
	r.GainMinor, r.Last = big.NewInt(gain), on(10, 100)
	if entire {
		r.EntireSale = r.Last
	}
	return r
}

func returned(assetUID common_type.UID, cur, day string, scale int, sum int64) InvestmentRow {
	r := flow(assetUID, transaction.ReturnOnInvestment, cur, scale, sum)
	r.Day = day
	return r
}

// moved is the two rows of a transfer between two balances.
func moved(from, to common_type.UID, fromCur string, sent int64, toCur string, received int64) []InvestmentRow {
	out := flow(from, transaction.Transfer, fromCur, 2, sent)
	out.Out, out.OtherUID = true, to
	in := flow(to, transaction.Transfer, toCur, 2, received)
	in.OtherUID = from
	return []InvestmentRow{out, in}
}

// figures lists f for comparison; "null" for a missing figure.
func figures(f InvestmentFigures) [8]string {
	opt := func(p *string) string {
		if p == nil {
			return "null"
		}
		return *p
	}
	return [8]string{f.Invested, f.Value, f.TakenOut, opt(f.Income), f.SaleResult, f.ValueChange,
		opt(f.TotalReturn), opt(f.ReturnPercent)}
}

// checkIdentity asserts total_return = value + taken_out + income - invested.
func checkIdentity(t *testing.T, assets []InvestmentAsset) {
	t.Helper()
	num := func(s string) *big.Rat {
		r, ok := new(big.Rat).SetString(s)
		if !ok {
			t.Fatalf("amount %q", s)
		}
		return r
	}
	for _, a := range assets {
		if a.TotalReturn == nil {
			continue
		}
		want := new(big.Rat).Add(num(a.Value), num(a.TakenOut))
		want.Add(want, num(*a.Income))
		want.Sub(want, num(a.Invested))
		if want.Cmp(num(*a.TotalReturn)) != 0 {
			t.Errorf("%s: total_return %s, but value + taken_out + income - invested = %s",
				a.Balance.Name, *a.TotalReturn, want.FloatString(4))
		}
	}
}

func TestBuildInvestmentSummaryAsset(t *testing.T) {
	const day = "2026-11-03"
	rates := map[string]DayRates{
		"THB": {"USD": {day: big.NewRat(335, 10)}, "JPY": {day: big.NewRat(2, 9)}},
	}
	tests := []struct {
		name  string
		asset balance.Balance
		rows  []InvestmentRow
		sold  bool
		// invested, value, taken_out, income, sale_result, value_change,
		// total_return, return_percent
		want [8]string
	}{
		{
			name:  "design example",
			asset: asset("fund", "THB", 2, 950000),
			rows: []InvestmentRow{
				flow("fund", transaction.AssetPurchase, "THB", 2, 1000000),
				flow("fund", transaction.Transfer, "THB", 2, 200000),
				returned("fund", "THB", day, 2, 30000),
				returned("fund", "USD", day, 2, 1000),
				flow("fund", transaction.BalanceAdjustment, "THB", 2, 150000),
				sale("fund", "THB", 2, 400000, 60000, false),
			},
			want: [8]string{"12000.00", "9500.00", "4600.00", "635.00", "600.00", "1500.00", "2735.00", "22.79"},
		},
		{
			name:  "loss",
			asset: asset("a", "THB", 2, 30000),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "THB", 2, 100000),
				flow("a", transaction.BalanceAdjustment, "THB", 2, -20000),
				sale("a", "THB", 2, 50000, -10000, false),
			},
			want: [8]string{"1000.00", "300.00", "400.00", "0.00", "-100.00", "-200.00", "-300.00", "-30.00"},
		},
		{
			name:  "income paid into the asset itself (older data)",
			asset: asset("a", "THB", 2, 110000),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "THB", 2, 100000),
				flow("a", transaction.Income, "THB", 2, 10000),
			},
			want: [8]string{"1000.00", "1100.00", "0.00", "0.00", "0.00", "100.00", "100.00", "10.00"},
		},
		{
			name:  "percent rounds half away from zero",
			asset: asset("a", "THB", 2, 79999),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "THB", 2, 80000),
				flow("a", transaction.BalanceAdjustment, "THB", 2, -1),
			},
			want: [8]string{"800.00", "799.99", "0.00", "0.00", "0.00", "-0.01", "-0.01", "0.00"},
		},
		{
			name:  "percent of a half",
			asset: asset("a", "THB", 2, 19999),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "THB", 2, 20000),
				flow("a", transaction.BalanceAdjustment, "THB", 2, -1),
			},
			want: [8]string{"200.00", "199.99", "0.00", "0.00", "0.00", "-0.01", "-0.01", "-0.01"},
		},
		{
			name:  "sale with principal 0",
			asset: asset("a", "THB", 2, 0),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "THB", 2, 10000),
				sale("a", "THB", 2, 10000, 0, false),
				sale("a", "THB", 2, 0, 2500, false),
			},
			want: [8]string{"100.00", "0.00", "125.00", "0.00", "25.00", "0.00", "25.00", "25.00"},
		},
		{
			name:  "sold with an amount left",
			asset: hidden(asset("a", "THB", 2, 10000)),
			rows: []InvestmentRow{
				flow("a", transaction.AssetPurchase, "THB", 2, 50000),
				flow("a", transaction.BalanceAdjustment, "THB", 2, 10000),
				sale("a", "THB", 2, 50000, 10000, true),
			},
			sold: true,
			want: [8]string{"500.00", "0.00", "600.00", "0.00", "100.00", "0.00", "100.00", "20.00"},
		},
		{
			name:  "the same asset unhidden",
			asset: asset("a", "THB", 2, 10000),
			rows: []InvestmentRow{
				flow("a", transaction.AssetPurchase, "THB", 2, 50000),
				flow("a", transaction.BalanceAdjustment, "THB", 2, 10000),
				sale("a", "THB", 2, 50000, 10000, true),
			},
			want: [8]string{"500.00", "100.00", "600.00", "0.00", "100.00", "100.00", "200.00", "40.00"},
		},
		{
			name:  "sold, bought again, then hidden",
			asset: hidden(asset("a", "THB", 2, 20000)),
			rows: []InvestmentRow{
				lastOn(11, flow("a", transaction.AssetPurchase, "THB", 2, 70000)),
				sale("a", "THB", 2, 50000, 10000, true),
			},
			want: [8]string{"700.00", "200.00", "600.00", "0.00", "100.00", "0.00", "100.00", "14.29"},
		},
		{
			name:  "sold, then money moved in again",
			asset: hidden(asset("a", "THB", 2, 20000)),
			rows: []InvestmentRow{
				lastOn(9, flow("a", transaction.AssetPurchase, "THB", 2, 50000)),
				lastOn(11, moved("cash", "a", "THB", 20000, "THB", 20000)[1]),
				sale("a", "THB", 2, 50000, 0, true),
			},
			want: [8]string{"700.00", "200.00", "500.00", "0.00", "0.00", "0.00", "0.00", "0.00"},
		},
		{
			name:  "sold, with a last return after the sale",
			asset: hidden(asset("a", "THB", 2, 0)),
			rows: []InvestmentRow{
				lastOn(9, flow("a", transaction.AssetPurchase, "THB", 2, 50000)),
				lastOn(11, returned("a", "THB", "2026-11-11", 2, 1000)),
				sale("a", "THB", 2, 50000, 0, true),
			},
			sold: true,
			want: [8]string{"500.00", "0.00", "500.00", "10.00", "0.00", "0.00", "10.00", "2.00"},
		},
		{
			name:  "bought again at the time of the sale",
			asset: hidden(asset("a", "THB", 2, 20000)),
			rows: []InvestmentRow{
				func() InvestmentRow {
					r := flow("a", transaction.AssetPurchase, "THB", 2, 70000)
					r.Last = on(10, 101)
					return r
				}(),
				sale("a", "THB", 2, 50000, 0, true),
			},
			want: [8]string{"700.00", "200.00", "500.00", "0.00", "0.00", "0.00", "0.00", "0.00"},
		},
		{
			name:  "bought and then sold at the same time",
			asset: hidden(asset("a", "THB", 2, 1000)),
			rows: []InvestmentRow{
				lastOn(10, flow("a", transaction.AssetPurchase, "THB", 2, 50000)),
				sale("a", "THB", 2, 49000, 0, true),
			},
			sold: true,
			want: [8]string{"500.00", "0.00", "490.00", "0.00", "0.00", "-10.00", "-10.00", "-2.00"},
		},
		{
			name:  "sold, then what was left moved out and edited",
			asset: hidden(asset("a", "THB", 2, 1000)),
			rows: []InvestmentRow{
				lastOn(9, flow("a", transaction.AssetPurchase, "THB", 2, 50000)),
				lastOn(11, moved("a", "cash", "THB", 2000, "THB", 2000)[0]),
				lastOn(12, flow("a", transaction.BalanceAdjustment, "THB", 2, 1000)),
				sale("a", "THB", 2, 48000, 0, true),
			},
			sold: true,
			want: [8]string{"500.00", "0.00", "500.00", "0.00", "0.00", "0.00", "0.00", "0.00"},
		},
		{
			name:  "hidden without an entire sale is not sold",
			asset: hidden(asset("a", "THB", 2, 5000)),
			rows: []InvestmentRow{
				flow("a", transaction.AssetPurchase, "THB", 2, 10000),
				sale("a", "THB", 2, 5000, 0, false),
			},
			want: [8]string{"100.00", "50.00", "50.00", "0.00", "0.00", "0.00", "0.00", "0.00"},
		},
		{
			name:  "beginning balance below zero",
			asset: asset("a", "THB", 2, 100000),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "THB", 2, -50000),
				flow("a", transaction.BalanceAdjustment, "THB", 2, 150000),
			},
			want: [8]string{"-500.00", "1000.00", "0.00", "0.00", "0.00", "1500.00", "1500.00", "null"},
		},
		{
			name:  "nothing invested",
			asset: asset("a", "THB", 2, 70000),
			rows:  []InvestmentRow{flow("a", transaction.BalanceAdjustment, "THB", 2, 70000)},
			want:  [8]string{"0.00", "700.00", "0.00", "0.00", "0.00", "700.00", "700.00", "null"},
		},
		{
			name:  "no rows",
			asset: asset("a", "THB", 2, 0),
			want:  [8]string{"0.00", "0.00", "0.00", "0.00", "0.00", "0.00", "0.00", "null"},
		},
		{
			// The balance is stored with 2 decimals, KWD has 3 and one row 4.
			name:  "mixed scales",
			asset: asset("a", "KWD", 2, 250),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "KWD", 2, 100),
				flow("a", transaction.AssetPurchase, "KWD", 3, 1499),
				flow("a", transaction.BalanceAdjustment, "KWD", 4, 10),
			},
			want: [8]string{"2.4990", "2.5000", "0.0000", "0.0000", "0.0000", "0.0010", "0.0010", "0.04"},
		},
		{
			// 10 and 20 yen convert together: 30 * 2/9 = 6.666..., not 2.22 + 4.44.
			name:  "a zero-decimal income converted once per day",
			asset: asset("a", "THB", 2, 10000),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "THB", 2, 10000),
				returned("a", "JPY", day, 0, 10),
				returned("a", "JPY", day, 0, 20),
			},
			want: [8]string{"100.00", "100.00", "0.00", "6.67", "0.00", "0.00", "6.67", "6.67"},
		},
		{
			name:  "zero-decimal asset",
			asset: asset("a", "JPY", 0, 1100),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "JPY", 0, 1000),
				flow("a", transaction.BalanceAdjustment, "JPY", 0, 100),
				returned("a", "JPY", day, 0, 5),
			},
			want: [8]string{"1000", "1100", "0", "5", "0", "100", "105", "10.50"},
		},
		{
			name:  "missing income rate",
			asset: asset("a", "THB", 2, 10000),
			rows: []InvestmentRow{
				flow("a", transaction.BeginningBalance, "THB", 2, 10000),
				returned("a", "THB", day, 2, 100),
				returned("a", "USD", "2026-11-04", 2, 100),
			},
			want: [8]string{"100.00", "100.00", "0.00", "null", "0.00", "0.00", "null", "null"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BuildInvestmentSummary([]balance.Balance{tt.asset}, tt.rows, rates)
			if len(got.Assets) != 1 || len(got.Currencies) != 1 {
				t.Fatalf("got %+v", got)
			}
			a := got.Assets[0]
			if figures(a.InvestmentFigures) != tt.want {
				t.Errorf("figures\n got %v\nwant %v", figures(a.InvestmentFigures), tt.want)
			}
			if a.Sold != tt.sold {
				t.Errorf("sold = %v", a.Sold)
			}
			if (a.Error != nil) != (tt.want[3] == "null") {
				t.Errorf("error = %v", a.Error)
			}
			if total := got.Currencies[0]; total.Count != 1 || figures(total.InvestmentFigures) != tt.want {
				t.Errorf("totals of one asset: %v", figures(total.InvestmentFigures))
			}
			checkIdentity(t, got.Assets)
		})
	}
}

func TestInvestmentIncome(t *testing.T) {
	assets := []balance.Balance{asset("a", "THB", 2, 0), asset("b", "THB", 2, 0), asset("c", "USD", 2, 0)}
	rows := []InvestmentRow{
		returned("a", "USD", "2026-03-02", 2, 100),
		returned("a", "THB", "2026-03-02", 2, 5000),
		returned("b", "USD", "2026-03-01", 2, 200),
		returned("b", "USD", "2026-03-02", 2, 300),
		returned("c", "USD", "2026-03-01", 2, 400),
		returned("c", "JPY", "2026-03-05", 0, 500),
		returned("other", "EUR", "2026-03-05", 2, 500), // not one of the assets
	}
	want := map[string]map[string][]string{
		"THB": {"USD": {"2026-03-01", "2026-03-02"}},
		"USD": {"JPY": {"2026-03-05"}},
	}
	if got := InvestmentIncomeDays(assets, rows); !reflect.DeepEqual(got, want) {
		t.Errorf("days: %v", got)
	}

	got := BuildInvestmentSummary(assets, rows, nil)
	a := got.Assets[0]
	wantIncome := []InvestmentIncome{{"THB", "50.00", 1}, {"USD", "1.00", 1}}
	if !reflect.DeepEqual(a.IncomeByCurrency, wantIncome) {
		t.Errorf("income by currency: %+v", a.IncomeByCurrency)
	}
	if a.Error == nil || *a.Error != "no exchange rate from USD to THB on 2026-03-02" {
		t.Errorf("error: %v", a.Error)
	}
	if c := got.Assets[2]; c.Error == nil || *c.Error != "no exchange rate from JPY to USD on 2026-03-05" ||
		!reflect.DeepEqual(c.IncomeByCurrency, []InvestmentIncome{{"JPY", "500", 1}, {"USD", "4.00", 1}}) {
		t.Errorf("c: %+v", c)
	}
}

func TestCombineInvestments(t *testing.T) {
	rates := map[string]*big.Rat{"THB": big.NewRat(2, 67), "JPY": big.NewRat(1, 150)}

	t.Run("fund to fund in one currency", func(t *testing.T) {
		assets := []balance.Balance{asset("b fund", "THB", 2, 45000), asset("A fund", "THB", 2, 60000)}
		rows := append(moved("A fund", "b fund", "THB", 40000, "THB", 40000),
			flow("A fund", transaction.BeginningBalance, "THB", 2, 100000),
			flow("b fund", transaction.BalanceAdjustment, "THB", 2, 5000))
		s := BuildInvestmentSummary(assets, rows, nil)
		checkIdentity(t, s.Assets)
		if s.Assets[0].Balance.Name != "A fund" || s.Assets[1].Balance.Name != "b fund" {
			t.Fatalf("order: %+v", s.Assets)
		}
		if got, want := figures(s.Assets[0].InvestmentFigures), [8]string{"1000.00", "600.00", "400.00", "0.00", "0.00", "0.00", "0.00", "0.00"}; got != want {
			t.Errorf("A: %v", got)
		}
		if got, want := figures(s.Assets[1].InvestmentFigures), [8]string{"400.00", "450.00", "0.00", "0.00", "0.00", "50.00", "50.00", "12.50"}; got != want {
			t.Errorf("b: %v", got)
		}
		total := [8]string{"1000.00", "1050.00", "0.00", "0.00", "0.00", "50.00", "50.00", "5.00"}
		if got := figures(s.Currencies[0].InvestmentFigures); got != total || s.Currencies[0].Count != 2 {
			t.Errorf("totals: %v", got)
		}
		if err := CombineInvestments(&s, rows, "THB", nil); err != nil {
			t.Fatal(err)
		}
		if got := figures(s.Combined.InvestmentFigures); got != total {
			t.Errorf("combined: %v", got)
		}
		if got := figures(*s.Assets[0].Converted); got != figures(s.Assets[0].InvestmentFigures) {
			t.Errorf("converted keeps the transfers: %v", got)
		}
	})

	t.Run("fund to fund across currencies", func(t *testing.T) {
		assets := []balance.Balance{asset("thai", "THB", 2, 33000), asset("us", "USD", 2, 2000)}
		rows := append(moved("thai", "us", "THB", 67000, "USD", 2000),
			flow("thai", transaction.BeginningBalance, "THB", 2, 100000))
		s := BuildInvestmentSummary(assets, rows, nil)
		checkIdentity(t, s.Assets)
		if got, want := figures(s.Currencies[0].InvestmentFigures), [8]string{"1000.00", "330.00", "670.00", "0.00", "0.00", "0.00", "0.00", "0.00"}; got != want {
			t.Errorf("THB: %v", got)
		}
		if got, want := figures(s.Currencies[1].InvestmentFigures), [8]string{"20.00", "20.00", "0.00", "0.00", "0.00", "0.00", "0.00", "0.00"}; got != want {
			t.Errorf("USD: %v", got)
		}
		if err := CombineInvestments(&s, rows, "USD", rates); err != nil {
			t.Fatal(err)
		}
		// 1000 THB * 2/67 = 29.85; 330 THB = 9.85, plus 20 USD.
		want := [8]string{"29.85", "29.85", "0.00", "0.00", "0.00", "0.00", "0.00", "0.00"}
		if got := figures(s.Combined.InvestmentFigures); got != want || s.Combined.Currency != "USD" || s.Combined.Count != 2 {
			t.Errorf("combined: %v", got)
		}
		if got := s.Assets[0].Converted; got.Invested != "29.85" || got.TakenOut != "20.00" {
			t.Errorf("converted: %+v", got)
		}
	})

	t.Run("each figure rounded once, total from the parts", func(t *testing.T) {
		assets := []balance.Balance{asset("a", "THB", 2, 950000), asset("yen", "JPY", 0, 1500)}
		rows := []InvestmentRow{
			flow("a", transaction.AssetPurchase, "THB", 2, 1200000),
			returned("a", "THB", "2026-03-02", 2, 63500),
			sale("a", "THB", 2, 400000, 60000, false),
			flow("a", transaction.BalanceAdjustment, "THB", 2, 150000),
			flow("yen", transaction.BeginningBalance, "JPY", 0, 1500),
		}
		s := BuildInvestmentSummary(assets, rows, nil)
		checkIdentity(t, s.Assets)
		if err := CombineInvestments(&s, rows, "USD", map[string]*big.Rat{"THB": big.NewRat(10, 335), "JPY": big.NewRat(1, 150)}); err != nil {
			t.Fatal(err)
		}
		// 18.96 + 17.91 + 44.78 = 81.65 (2735 THB at once would be 81.64).
		want := [8]string{"358.21", "283.58", "137.31", "18.96", "17.91", "44.78", "81.65", "22.79"}
		if got := figures(*s.Assets[0].Converted); got != want {
			t.Errorf("converted: %v", got)
		}
		combined := [8]string{"368.21", "293.58", "137.31", "18.96", "17.91", "44.78", "81.65", "22.17"}
		if got := figures(s.Combined.InvestmentFigures); got != combined {
			t.Errorf("combined: %v", got)
		}
	})

	t.Run("missing income rate", func(t *testing.T) {
		assets := []balance.Balance{asset("a", "THB", 2, 10000), asset("b", "THB", 2, 10000)}
		rows := []InvestmentRow{
			flow("a", transaction.BeginningBalance, "THB", 2, 10000),
			flow("b", transaction.BeginningBalance, "THB", 2, 10000),
			returned("a", "USD", "2026-03-02", 2, 100),
		}
		s := BuildInvestmentSummary(assets, rows, nil)
		checkIdentity(t, s.Assets)
		want := [8]string{"200.00", "200.00", "0.00", "null", "0.00", "0.00", "null", "null"}
		if got := figures(s.Currencies[0].InvestmentFigures); got != want {
			t.Errorf("totals: %v", got)
		}
		if err := CombineInvestments(&s, rows, "USD", rates); err != nil {
			t.Fatal(err)
		}
		if s.Combined != nil || s.Assets[0].Converted != nil || s.Assets[1].Converted == nil {
			t.Errorf("combined %+v, converted %+v / %+v", s.Combined, s.Assets[0].Converted, s.Assets[1].Converted)
		}
	})

	t.Run("missing base rate", func(t *testing.T) {
		assets := []balance.Balance{asset("a", "USD", 2, 100), asset("b", "THB", 2, 100)}
		rows := []InvestmentRow{
			flow("a", transaction.BeginningBalance, "USD", 2, 100),
			flow("b", transaction.BeginningBalance, "THB", 2, 100),
		}
		s := BuildInvestmentSummary(assets, rows, nil)
		checkIdentity(t, s.Assets)
		if err := CombineInvestments(&s, rows, "USD", nil); err == nil {
			t.Fatal("no error")
		}
		if s.Combined != nil || s.Assets[0].Converted != nil || s.Assets[1].Converted != nil {
			t.Errorf("partly converted: %+v", s)
		}
	})

	t.Run("no assets", func(t *testing.T) {
		s := BuildInvestmentSummary(nil, nil, nil)
		if err := CombineInvestments(&s, nil, "USD", nil); err != nil {
			t.Fatal(err)
		}
		if s.Report != InvestmentSummaryID || s.Assets == nil || len(s.Assets) != 0 || s.Currencies == nil ||
			len(s.Currencies) != 0 || s.IncomeRates == nil || s.Combined != nil {
			t.Errorf("empty: %+v", s)
		}
		if days := InvestmentIncomeDays(nil, nil); days == nil || len(days) != 0 {
			t.Errorf("days: %#v", days)
		}
	})
}
