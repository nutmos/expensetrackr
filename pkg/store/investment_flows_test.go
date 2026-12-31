package store

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/report"
	"github.com/nutmos/expensetrackr/pkg/transaction"
	"github.com/nutmos/expensetrackr/pkg/user"
)

// cross is a transfer of amount (in currency) that to receives as toAmount of
// toCurrency (two or three decimals, as the currency has).
func (f *fixture) cross(amount, currency string, from, to balance.Balance, toAmount, toCurrency string) transaction.Transaction {
	f.t.Helper()
	e := f.tx("transfer", amount, currency, from, &to)
	scale, _ := money.MinorUnits(toCurrency)
	minor, err := money.ParseAmount(toAmount, scale)
	if err != nil {
		f.t.Fatal(err)
	}
	s, rate, src := money.FormatAmount(minor, scale), "1", "manual"
	e.ToAmount, e.ToAmountMinor, e.ToScale, e.ToCurrency, e.ExchangeRate, e.RateSource = &s, &minor, scale, &toCurrency, &rate, &src
	return e
}

// investmentRows runs SumInvestmentFlows for userUID and renders each row as
// "asset type[ out][ other=name] currency[ day] scale sum[ gain=g][ entire] xN",
// sorted, with the fixture's balances by name.
func (f *fixture) investmentRows(userUID string, names map[common_type.UID]string, assets ...balance.Balance) []string {
	f.t.Helper()
	uids := make([]common_type.UID, len(assets))
	for i, a := range assets {
		uids[i] = a.UID
	}
	rows, err := f.st.SumInvestmentFlows(context.Background(), userUID, uids)
	if err != nil {
		f.t.Fatal(err)
	}
	again, err := f.st.SumInvestmentFlows(context.Background(), userUID, uids)
	if err != nil {
		f.t.Fatal(err)
	}
	if a, b := renderInvestmentRows(rows, names), renderInvestmentRows(again, names); !slices.Equal(a, b) {
		f.t.Errorf("order is not stable: %q then %q", a, b)
	}
	out := renderInvestmentRows(rows, names)
	slices.Sort(out)
	return out
}

func renderInvestmentRows(rows []report.InvestmentRow, names map[common_type.UID]string) []string {
	out := []string{}
	for _, r := range rows {
		s := names[r.AssetUID] + " " + string(r.Type)
		if r.Out {
			s += " out"
		}
		if r.OtherUID != "" {
			s += " other=" + names[r.OtherUID]
		}
		s += " " + r.Currency
		if r.Day != "" {
			s += " " + r.Day
		}
		s += fmt.Sprintf(" %d %s", r.Scale, r.SumMinor)
		if r.GainMinor != nil {
			s += " gain=" + r.GainMinor.String()
		}
		if r.EntireSale != (report.LedgerPos{}) {
			s += " entire"
		}
		out = append(out, s+fmt.Sprintf(" x%d", r.Count))
	}
	return out
}

func wantInvestmentRows(t *testing.T, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n got %q\nwant %q", got, want)
	}
}

// investmentFixture adds a second THB asset (fund), a USD asset (stock) and a
// USD account to the fixture, and names every balance.
func investmentFixture(t *testing.T) (f *fixture, fund, stock, usd balance.Balance, names map[common_type.UID]string) {
	t.Helper()
	f = newFixture(t)
	fund = f.balance(balance.Input{Name: "fund", Type: "other_asset", Currency: "THB", Balance: dec("0")})
	stock = f.balance(balance.Input{Name: "stock", Type: "other_asset", Currency: "USD", Balance: dec("100")})
	usd = f.balance(balance.Input{Name: "usd", Type: "payment_account", Currency: "USD", Balance: dec("1000")})
	names = map[common_type.UID]string{}
	for _, b := range []balance.Balance{f.pay, f.card, f.gold, f.loan, fund, stock, usd} {
		names[b.UID] = b.Name
	}
	return f, fund, stock, usd, names
}

// TestSumInvestmentFlows covers every type, both sides of a transaction,
// transfers (between two assets and across currencies), what is left out and
// whose rows are returned.
func TestSumInvestmentFlows(t *testing.T) {
	ctx := context.Background()
	f, fund, stock, usd, names := investmentFixture(t)

	// Purchases and returns, with a return in another currency and on two days.
	f.create(f.tx("asset_purchase", "100", "THB", f.pay, &f.gold))
	f.create(f.tx("asset_purchase", "20", "THB", f.card, &f.gold))
	f.create(f.tx("return_on_investment", "3", "THB", f.pay, &f.gold))
	f.create(f.tx("return_on_investment", "4", "THB", f.pay, &f.gold))
	// 23:30 -05:00 is the next day in UTC: the day is the one entered.
	f.create(at(t, f.tx("return_on_investment", "1", "USD", usd, &f.gold), "2026-10-09T23:30:00-05:00"))

	// Sales: two of gold (a gain and a loss), one of fund without either,
	// and the whole of stock.
	f.create(withSale(f.tx("asset_sale", "50", "THB", f.pay, &f.gold), 700, false, false))
	f.create(withSale(f.tx("asset_sale", "10", "THB", f.pay, &f.gold), -200, false, false))

	// Transfers: from an account, between two assets, out to an account and
	// across currencies both ways.
	f.create(f.tx("transfer", "200", "THB", f.pay, &fund))
	f.create(f.tx("transfer", "30", "THB", f.gold, &fund))
	f.create(f.tx("transfer", "5", "THB", fund, &f.pay))
	f.create(withSale(f.tx("asset_sale", "8", "THB", f.pay, &fund), 0, false, false))
	f.create(f.cross("350", "THB", f.pay, stock, "10", "USD"))
	f.create(f.cross("2", "USD", stock, fund, "70", "THB"))
	f.create(withSale(f.tx("asset_sale", "108", "USD", usd, &stock), 0, true, false))

	// Manual edits: gold up and then down.
	for _, v := range []string{"600", "550"} {
		gold, err := f.st.GetBalanceByUID(ctx, f.userUID, f.gold.UID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.edit(gold, WriteOptions{}, func(in *balance.Input) { in.Balance = dec(v) }); err != nil {
			t.Fatal(err)
		}
	}
	adjUp, adjDown := int64(0), int64(0)
	for _, a := range f.adjustments() {
		if *a.AdjustmentDirection == transaction.Decrease {
			adjDown += a.AmountMinor
		} else {
			adjUp += a.AmountMinor
		}
	}
	if adjUp == 0 || adjDown == 0 {
		t.Fatalf("adjustments: up %d down %d, want both", adjUp, adjDown)
	}

	// Planned transactions count nowhere.
	f.create(planned(f.tx("asset_purchase", "999", "THB", f.pay, &f.gold)))
	f.create(planned(f.tx("transfer", "999", "THB", f.gold, &fund)))
	f.create(planned(f.tx("return_on_investment", "999", "THB", f.pay, &f.gold)))

	gold := []string{
		"gold beginning_balance THB 2 50000 x1",
		fmt.Sprintf("gold balance_adjustment THB 2 %d x2", adjUp-adjDown),
		"gold asset_purchase THB 2 12000 x2",
		"gold return_on_investment THB 2026-10-08 2 700 x2",
		"gold return_on_investment USD 2026-10-09 2 100 x1",
		"gold asset_sale THB 2 6000 gain=500 x2",
		"gold transfer out other=fund THB 2 3000 x1",
	}
	fundRows := []string{
		"fund beginning_balance THB 2 0 x1",
		"fund transfer other=pay THB 2 20000 x1",
		"fund transfer other=gold THB 2 3000 x1",
		"fund transfer other=stock THB 2 7000 x1",
		"fund transfer out other=pay THB 2 500 x1",
		"fund asset_sale THB 2 800 gain=0 x1",
	}
	stockRows := []string{
		"stock beginning_balance USD 2 10000 x1",
		"stock transfer other=pay USD 2 1000 x1",
		"stock transfer out other=fund USD 2 200 x1",
		"stock asset_sale USD 2 10800 gain=0 entire x1",
	}
	wantInvestmentRows(t, f.investmentRows(f.userUID, names, f.gold, fund, stock),
		slices.Concat(gold, fundRows, stockRows)...)
	// Only what was asked for; a transfer with an unrequested asset is still there.
	wantInvestmentRows(t, f.investmentRows(f.userUID, names, fund), fundRows...)
	// A balance that is not an other_asset gives no rows.
	wantInvestmentRows(t, f.investmentRows(f.userUID, names, f.pay, f.card, f.loan, usd))

	// Another user gets nothing for these assets, and their own transactions
	// do not reach this user's figures, even ones naming these balances.
	name := "other"
	u := user.User{Username: &name, DisplayName: "Other"}
	if err := f.st.RegisterUser(ctx, &u, "$2a$04$unused", false); err != nil {
		t.Fatal(err)
	}
	other := u.UID.String()
	wantInvestmentRows(t, f.investmentRows(other, names, f.gold, fund, stock))
	if _, err := f.st.db.Exec(`INSERT INTO transactions (uid, user_uid, type, amount_minor, amount_scale, currency, balance_uid, account, to_balance_uid, to_account, spent_at, spent_at_utc, created_at, balance_applied)
		VALUES (gen_random_uuid(), $1, 'transfer', 1, 2, 'THB', $2, 'x', $3, 'y', '2026-10-08T12:00:00Z', now(), now(), true)`,
		other, f.gold.UID, fund.UID); err != nil {
		t.Fatal(err)
	}
	wantInvestmentRows(t, f.investmentRows(f.userUID, names, fund), fundRows...)
	wantInvestmentRows(t, f.investmentRows(other, names, f.gold, fund))
}

// TestSumInvestmentFlowsScales: amounts stored at different scales of one
// currency stay in separate rows, and a sum can exceed int64.
func TestSumInvestmentFlowsScales(t *testing.T) {
	f, _, _, _, names := investmentFixture(t)
	bond := f.balance(balance.Input{Name: "bond", Type: "other_asset", Currency: "KWD", Balance: dec("1")})
	cash := f.balance(balance.Input{Name: "cash", Type: "payment_account", Currency: "KWD", Balance: dec("100")})
	names[bond.UID], names[cash.UID] = "bond", "cash"
	f.create(withSale(f.tx("asset_purchase", "2", "KWD", cash, &bond), 0, false, false))
	f.create(f.cross("35", "THB", f.pay, bond, "0.5", "KWD"))
	f.rescaleRows() // as written by a build that gave KWD 2 decimals
	f.create(f.tx("asset_purchase", "3", "KWD", cash, &bond))

	wantInvestmentRows(t, f.investmentRows(f.userUID, names, bond),
		"bond beginning_balance KWD 2 100 x1",
		"bond asset_purchase KWD 2 200 x1",
		"bond asset_purchase KWD 3 3000 x1",
		"bond transfer other=pay KWD 2 50 x1",
	)

	if _, err := f.st.db.Exec(`UPDATE transactions SET amount_minor = $1 WHERE type = 'asset_purchase'`, int64(math.MaxInt64)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.db.Exec(`UPDATE transactions SET amount_scale = 2 WHERE type = 'asset_purchase'`); err != nil {
		t.Fatal(err)
	}
	wantInvestmentRows(t, f.investmentRows(f.userUID, names, bond),
		"bond beginning_balance KWD 2 100 x1",
		"bond asset_purchase KWD 2 18446744073709551614 x2",
		"bond transfer other=pay KWD 2 50 x1",
	)
}

func TestSumInvestmentFlowsNoAssets(t *testing.T) {
	st := openTestStore(t)
	st.Close() // a query would fail
	for _, assets := range [][]common_type.UID{nil, {}} {
		rows, err := st.SumInvestmentFlows(context.Background(), "", assets)
		if err != nil || rows == nil || len(rows) != 0 {
			t.Errorf("SumInvestmentFlows(%v) = %v, %v; want an empty slice", assets, rows, err)
		}
	}
}

// TestSumInvestmentFlowsOldIncome: income could be paid into an other_asset
// until issue #120; such a row still counts.
func TestSumInvestmentFlowsOldIncome(t *testing.T) {
	f, _, _, _, names := investmentFixture(t)
	e := f.tx("income", "25", "THB", f.pay, nil)
	f.create(e)
	if _, err := f.st.db.Exec(`UPDATE transactions SET balance_uid = $1 WHERE type = 'income'`, f.gold.UID); err != nil {
		t.Fatal(err)
	}
	wantInvestmentRows(t, f.investmentRows(f.userUID, names, f.gold),
		"gold beginning_balance THB 2 50000 x1",
		"gold income THB 2 2500 x1")
}

// TestSumInvestmentFlowsLast: the last sale of the whole asset is told apart
// from later partial ones, and equal times are ordered as recorded, so that
// the report knows what was bought after it.
func TestSumInvestmentFlowsLast(t *testing.T) {
	f, _, _, _, _ := investmentFixture(t)
	const day10, day12 = "2026-10-10T09:00:00+07:00", "2026-10-12T09:00:00+07:00"
	rows := func() (sale, bought report.InvestmentRow) {
		t.Helper()
		all, err := f.st.SumInvestmentFlows(context.Background(), f.userUID, []common_type.UID{f.gold.UID})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range all {
			switch r.Type {
			case transaction.AssetSale:
				sale = r
			case transaction.AssetPurchase:
				bought = r
			}
			if r.Type != transaction.AssetSale && r.EntireSale != (report.LedgerPos{}) {
				t.Errorf("%s has an entire sale: %+v", r.Type, r)
			}
		}
		return sale, bought
	}
	f.create(at(t, f.tx("asset_purchase", "20", "THB", f.pay, &f.gold), day10))
	f.create(at(t, withSale(f.tx("asset_sale", "520", "THB", f.pay, &f.gold), 0, true, false), day10))
	if sale, bought := rows(); !sale.EntireSale.After(bought.Last) || sale.Last != sale.EntireSale {
		t.Errorf("sold after buying: sale %+v, purchase %+v", sale, bought)
	}
	f.create(at(t, f.tx("asset_purchase", "30", "THB", f.pay, &f.gold), day10))
	f.create(at(t, withSale(f.tx("asset_sale", "5", "THB", f.pay, &f.gold), 0, false, false), day12))
	sale, bought := rows()
	if !bought.Last.After(sale.EntireSale) || bought.Last.SpentAtUnix != sale.EntireSale.SpentAtUnix {
		t.Errorf("bought again at the same time: sale %+v, purchase %+v", sale, bought)
	}
	if !sale.Last.After(bought.Last) {
		t.Errorf("a partial sale later: sale %+v, purchase %+v", sale, bought)
	}
}
