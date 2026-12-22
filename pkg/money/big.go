package money

import (
	"fmt"
	"math/big"
	"strings"
)

// FormatBigAmount is FormatAmount for an arbitrary-precision amount: minor
// units with exponent decimal places, e.g. 12345 at 2 -> "123.45". Sums of
// many int64 amounts (totals, reports) use it so they never overflow.
func FormatBigAmount(minor *big.Int, exponent int) string {
	if minor.IsInt64() {
		return FormatAmount(minor.Int64(), exponent)
	}
	digits := new(big.Int).Abs(minor).String()
	if exponent > 0 {
		if len(digits) <= exponent {
			digits = strings.Repeat("0", exponent-len(digits)+1) + digits
		}
		digits = digits[:len(digits)-exponent] + "." + digits[len(digits)-exponent:]
	}
	if minor.Sign() < 0 {
		digits = "-" + digits
	}
	return digits
}

// RescaleMinor converts minor units stored with exponent from to exponent to
// (e.g. 1200 at 2 -> 12000 at 3). Going to fewer digits truncates toward
// zero; stored amounts only ever gain digits when a currency table changes.
func RescaleMinor(v *big.Int, from, to int) *big.Int {
	out := new(big.Int).Set(v)
	if to > from {
		out.Mul(out, Pow10(to-from))
	} else if to < from {
		out.Quo(out, Pow10(from-to))
	}
	return out
}

// RescaleExact is RescaleMinor for one stored amount: v converted from
// exponent from to exponent to, and whether that is possible without losing
// digits or leaving the int64 range.
func RescaleExact(v int64, from, to int) (int64, bool) {
	if from == to {
		return v, true
	}
	in := big.NewInt(v)
	out := RescaleMinor(in, from, to)
	if !out.IsInt64() || RescaleMinor(out, to, from).Cmp(in) != 0 {
		return 0, false
	}
	return out.Int64(), true
}

// pow10Cached holds 10^0 .. 10^(len-1): currency exponents and rate digits
// stay well inside it.
var pow10Cached = func() [40]*big.Int {
	var t [40]*big.Int
	t[0] = big.NewInt(1)
	for i := 1; i < len(t); i++ {
		t[i] = new(big.Int).Mul(t[i-1], big.NewInt(10))
	}
	return t
}()

// Pow10 returns a new big.Int set to 10^n, for scaling minor units and
// decimals. The caller owns the result and may modify it. It panics if n is
// negative.
func Pow10(n int) *big.Int {
	if n < 0 {
		panic(fmt.Sprintf("money.Pow10: negative exponent %d", n))
	}
	if n < len(pow10Cached) {
		return new(big.Int).Set(pow10Cached[n])
	}
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
}
