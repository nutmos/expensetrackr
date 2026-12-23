package money

import (
	"math"
	"math/big"
	"testing"
)

func TestFormatBigAmount(t *testing.T) {
	huge, _ := new(big.Int).SetString("-18446744073709551614", 10)
	for _, c := range []struct {
		v    *big.Int
		exp  int
		want string
	}{
		{big.NewInt(12345), 2, "123.45"},
		{big.NewInt(-5), 2, "-0.05"},
		{big.NewInt(1500), 0, "1500"},
		{huge, 2, "-184467440737095516.14"},
		{huge, 0, "-18446744073709551614"},
		{new(big.Int).Neg(huge), 25, "0.0000018446744073709551614"},
	} {
		if got := FormatBigAmount(c.v, c.exp); got != c.want {
			t.Errorf("FormatBigAmount(%s, %d) = %s, want %s", c.v, c.exp, got, c.want)
		}
	}
}

func TestRescaleMinor(t *testing.T) {
	if got := RescaleMinor(big.NewInt(150), 2, 3); got.Int64() != 1500 {
		t.Errorf("up: %s", got)
	}
	if got := RescaleMinor(big.NewInt(1509), 3, 2); got.Int64() != 150 {
		t.Errorf("down: %s", got)
	}
	v := big.NewInt(7)
	if got := RescaleMinor(v, 2, 2); got.Int64() != 7 || got == v {
		t.Errorf("same scale must copy: %s", got)
	}
}

func TestPow10(t *testing.T) {
	for _, n := range []int{0, 1, 2, 18, 39, 40, 45} {
		want := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
		if got := Pow10(n); got.Cmp(want) != 0 {
			t.Errorf("Pow10(%d) = %s, want %s", n, got, want)
		}
	}
	// The result is the caller's: changing it must not change later results.
	Pow10(3).SetInt64(7)
	if got := Pow10(3); got.Int64() != 1000 {
		t.Fatalf("Pow10(3) after mutating an earlier result = %s, want 1000", got)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("Pow10(-1) did not panic")
		}
	}()
	Pow10(-1)
}

func TestRescaleExact(t *testing.T) {
	for _, tc := range []struct {
		v        int64
		from, to int
		want     int64
		ok       bool
	}{
		{150, 2, 2, 150, true},
		{-150, 2, 3, -1500, true},
		{1500, 3, 2, 150, true},
		{1505, 3, 2, 0, false},
		{math.MaxInt64, 2, 3, 0, false},
		{math.MinInt64, 2, 3, 0, false},
		{math.MinInt64, 2, 2, math.MinInt64, true},
		{0, 4, 0, 0, true},
	} {
		if got, ok := RescaleExact(tc.v, tc.from, tc.to); got != tc.want || ok != tc.ok {
			t.Errorf("RescaleExact(%d, %d, %d) = %d, %v; want %d, %v", tc.v, tc.from, tc.to, got, ok, tc.want, tc.ok)
		}
	}
}
