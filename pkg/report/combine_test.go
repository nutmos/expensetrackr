package report

import (
	"math/big"
	"testing"

	"github.com/nutmos/expensetrackr/pkg/balance"
	"github.com/nutmos/expensetrackr/pkg/common_type"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/transaction"
)

func TestConvertMinor(t *testing.T) {
	r := func(s string) *big.Rat { v, _ := new(big.Rat).SetString(s); return v }
	for _, c := range []struct {
		v        int64
		from, to int
		rate     string
		want     string
	}{
		{1000, 2, 2, "33.615", "33615"}, // 10.00 USD -> 336.15 THB
		{1, 2, 2, "0.5", "1"},           // 0.005 rounds half up
		{-1, 2, 2, "0.5", "-1"},         // and half away from zero
		{1, 2, 2, "0.49", "0"},          // 0.0049
		{12345, 2, 0, "1", "123"},       // 123.45 -> JPY (0 digits)
		{150, 0, 3, "0.0023", "345"},    // 150 JPY -> KWD
		{1, 2, 2, "1000000000000", "1000000000000"},
	} {
		if got := convertMinor(big.NewInt(c.v), c.from, r(c.rate), c.to).String(); got != c.want {
			t.Errorf("convertMinor(%d, %d, %s, %d) = %s, want %s", c.v, c.from, c.rate, c.to, got, c.want)
		}
	}
}

func TestCombineIncomeExpense(t *testing.T) {
	rows := []FlowRow{
		{Type: transaction.Expense, Currency: "THB", CategoryUID: uid("food"), Scale: 2, SumMinor: big.NewInt(10000), Count: 2, TxCount: 2, Day: "2026-03-02"},
		{Type: transaction.Expense, Currency: "USD", CategoryUID: uid("food"), Scale: 2, SumMinor: big.NewInt(1000), Count: 1, TxCount: 1, Day: "2026-03-02"},
		{Type: transaction.Expense, Currency: "USD", CategoryUID: uid("travel"), Scale: 2, SumMinor: big.NewInt(5000), Count: 1, TxCount: 1, Day: "2026-03-02"},
		// The same category on another day, at that day's rate.
		{Type: transaction.Expense, Currency: "USD", CategoryUID: uid("travel"), Scale: 2, SumMinor: big.NewInt(1000), Count: 1, TxCount: 1, Day: "2026-03-07"},
		{Type: transaction.Income, Currency: "JPY", CategoryUID: uid("salary"), Scale: 0, SumMinor: big.NewInt(1000), Count: 1, TxCount: 1, Day: "2026-03-07"},
	}
	need := FlowDays(rows, "THB")
	if len(need) != 2 || len(need["USD"]) != 2 || need["USD"][0] != "2026-03-02" || need["USD"][1] != "2026-03-07" ||
		len(need["JPY"]) != 1 || need["THB"] != nil {
		t.Fatalf("FlowDays: %v", need)
	}
	usd2 := fx.Quote{From: "USD", To: "THB", Rate: "33.615", Date: "2026-03-02", Source: fx.Source}
	usd6 := fx.Quote{From: "USD", To: "THB", Rate: "34", Date: "2026-03-06", Source: fx.Source} // Friday's rate for Saturday
	jpy6 := fx.Quote{From: "JPY", To: "THB", Rate: "0.2245", Date: "2026-03-06", Source: fx.Source}
	rates, used, err := ParseDayRates(map[string]map[string]fx.Quote{
		"USD": {"2026-03-02": usd2, "2026-03-07": usd6},
		"JPY": {"2026-03-07": jpy6},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(used) != 3 || used[0] != jpy6 || used[1] != usd2 || used[2] != usd6 {
		t.Errorf("used quotes: %+v", used)
	}
	names := map[common_type.UID]string{"food": "Food", "travel": "Travel", "salary": "Salary"}
	got, err := CombineIncomeExpense(rows, names, "THB", rates)
	if err != nil {
		t.Fatal(err)
	}
	// Food: 100.00 + 336.15; Travel: 1680.75 + 340.00; Salary: 224.50.
	if got.Currency != "THB" || got.Expense != "2456.90" || got.Income != "224.50" || got.Net != "-2232.40" ||
		got.ExpenseCount != 5 || got.IncomeCount != 1 {
		t.Errorf("combined: %+v", got)
	}
	if len(got.ExpenseByCategory) != 2 || got.ExpenseByCategory[0].Amount != "2020.75" || got.ExpenseByCategory[0].Count != 2 ||
		got.ExpenseByCategory[1].Amount != "436.15" || got.ExpenseByCategory[1].Count != 3 {
		t.Errorf("by category: %+v", got.ExpenseByCategory)
	}
	// The per-currency report still sums every day.
	if per := BuildIncomeExpense(rows, names); len(per) != 3 || per[2].Currency != "USD" || per[2].Expense != "70.00" || per[2].ExpenseCount != 3 {
		t.Errorf("per currency: %+v", per)
	}
	if _, err := CombineIncomeExpense(rows, names, "SGD", rates); err == nil {
		t.Error("missing rates: no error")
	}
	delete(rates["USD"], "2026-03-07")
	if _, err := CombineIncomeExpense(rows, names, "THB", rates); err == nil {
		t.Error("missing day: no error")
	}
	if got, err := CombineIncomeExpense(nil, names, "THB", nil); got != nil || err != nil {
		t.Errorf("empty: %v %v", got, err)
	}
	if _, _, err := ParseDayRates(map[string]map[string]fx.Quote{"USD": {"2026-03-02": {Rate: "0"}}}); err == nil {
		t.Error("zero rate accepted")
	}
}

func TestCombineAssetsLiabilities(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }
	items := []balance.Balance{
		{UID: "a", Name: "Cash", Type: balance.TypePaymentAccount, Currency: "THB", Scale: 2, BalanceMinor: i64(500000)},
		{UID: "b", Name: "US bank", Type: balance.TypePaymentAccount, Currency: "USD", Scale: 2, BalanceMinor: i64(10000)},
		{UID: "c", Name: "US card", Type: balance.TypeCreditCard, Currency: "USD", Scale: 2, DebtMinor: i64(-1000)}, // in credit
	}
	if got := BalanceCurrencies(items); len(got) != 2 {
		t.Fatalf("BalanceCurrencies: %v", got)
	}
	rates, _ := ParseRates([]fx.Quote{{From: "USD", To: "THB", Rate: "33.615"}})
	got, err := CombineAssetsLiabilities(items, "THB", rates)
	if err != nil {
		t.Fatal(err)
	}
	if got.Currency != "THB" || got.Assets != "8361.50" || got.Liabilities != "-336.15" || got.Net != "8697.65" {
		t.Errorf("combined: %+v", got)
	}
	if len(got.Accounts) != 3 || got.Accounts[1].Name != "US bank" || got.Accounts[1].Amount != "3361.50" ||
		got.Accounts[1].OriginalCurrency == nil || *got.Accounts[1].OriginalCurrency != "USD" || *got.Accounts[1].OriginalAmount != "100.00" {
		t.Errorf("accounts: %+v", got.Accounts)
	}
	if cash := got.Accounts[0]; cash.Name != "Cash" || cash.OriginalCurrency != nil || cash.OriginalAmount != nil {
		t.Errorf("same-currency account: %+v", cash)
	}
	if _, err := CombineAssetsLiabilities(items, "EUR", rates); err == nil {
		t.Error("missing rates: no error")
	}
}
