package transaction

import "testing"

func TestCanBePlanned(t *testing.T) {
	for typ, want := range map[Type]bool{
		Expense: true, Income: true, Transfer: true, AssetPurchase: true, ReturnOnInvestment: true, AssetSale: true, RepayDebt: true,
		BalanceAdjustment: false, BeginningBalance: false,
	} {
		t.Run(string(typ), func(t *testing.T) {
			if got := typ.CanBePlanned(); got != want {
				t.Errorf("CanBePlanned() = %v, want %v", got, want)
			}
		})
	}
}

func TestStatusValid(t *testing.T) {
	for _, c := range []struct {
		name   string
		status Status
		want   bool
	}{
		{"posted", Posted, true},
		{"planned", Planned, true},
		{"empty", "", false},
		{"unknown", "done", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.status.Valid(); got != c.want {
				t.Errorf("Status(%q).Valid() = %v, want %v", c.status, got, c.want)
			}
		})
	}
}
