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

func TestResolveStatus(t *testing.T) {
	yes, no := true, false
	posted := &Transaction{Status: Posted}
	manual := &Transaction{Status: Planned}
	auto := &Transaction{Status: Planned, AutoPost: true}
	for _, c := range []struct {
		name       string
		sent       Status
		autoPost   *bool
		prev       *Transaction
		want       Status
		wantAutoIs bool
	}{
		{"create", "", nil, nil, Posted, false},
		{"create posted ignores auto_post", Posted, &yes, nil, Posted, false},
		{"create planned", Planned, nil, nil, Planned, true},
		{"create planned by hand", Planned, &no, nil, Planned, false},
		{"keep posted", "", &yes, posted, Posted, false},
		{"keep planned by hand", "", nil, manual, Planned, false},
		{"keep planned automatic", "", nil, auto, Planned, true},
		{"change auto_post only", "", &yes, manual, Planned, true},
		{"planned again by hand", Planned, nil, manual, Planned, false},
		{"posted becomes planned", Planned, nil, posted, Planned, true},
		{"planned becomes posted", Posted, &yes, auto, Posted, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := Transaction{Status: c.sent}
			e.ResolveStatus(CreateInput{AutoPost: c.autoPost}, c.prev)
			if e.Status != c.want || e.AutoPost != c.wantAutoIs {
				t.Errorf("got %s, %v; want %s, %v", e.Status, e.AutoPost, c.want, c.wantAutoIs)
			}
		})
	}
}
