package transaction

import "testing"

func TestCanBePlanned(t *testing.T) {
	for _, typ := range []Type{Expense, Income, Transfer, AssetPurchase, ReturnOnInvestment, AssetSale, RepayDebt} {
		if !typ.CanBePlanned() {
			t.Errorf("%s cannot be planned", typ)
		}
	}
	for _, typ := range []Type{BalanceAdjustment, BeginningBalance} {
		if typ.CanBePlanned() {
			t.Errorf("%s can be planned", typ)
		}
	}
}

func TestStatusValid(t *testing.T) {
	for s, want := range map[Status]bool{Posted: true, Planned: true, "": false, "done": false} {
		if s.Valid() != want {
			t.Errorf("Status(%q).Valid() = %v", s, !want)
		}
	}
}
