package money

import "testing"

func TestNormalizeCurrency(t *testing.T) {
	for in, want := range map[string]string{
		"":         "",
		" thb\t":   "THB",
		"Usd":      "USD",
		"  ":       "",
		"notacode": "NOTACODE",
	} {
		if got := NormalizeCurrency(in); got != want {
			t.Errorf("NormalizeCurrency(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseCurrency(t *testing.T) {
	for _, c := range []struct {
		in       string
		code     string
		exponent int
		msg      string
	}{
		{"usd", "USD", 2, ""},
		{" JPY ", "JPY", 0, ""},
		{"kwd", "KWD", 3, ""},
		{"", "", 0, "is required"},
		{" \t", "", 0, "is required"},
		{"xyz", "XYZ", 0, `"xyz" is not a supported ISO 4217 currency code (see /api/currencies)`},
		{" XAU", "XAU", 0, `" XAU" is not a supported ISO 4217 currency code (see /api/currencies)`},
	} {
		code, exp, msg := ParseCurrency(c.in)
		if code != c.code || exp != c.exponent || msg != c.msg {
			t.Errorf("ParseCurrency(%q) = %q, %d, %q; want %q, %d, %q", c.in, code, exp, msg, c.code, c.exponent, c.msg)
		}
	}
}
