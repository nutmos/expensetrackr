package common_type

import "testing"

func TestFormatETag(t *testing.T) {
	if got := FormatETag(3); got != `"3"` {
		t.Fatalf("FormatETag(3) = %s, want \"3\"", got)
	}
}

func TestParseETag(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{`"3"`, 3, true},
		{` W/"12" `, 12, true},
		{FormatETag(42), 42, true},
		{`3`, 0, false},
		{`""`, 0, false},
		{`"0"`, 0, false},
		{`"-1"`, 0, false},
		{`"x"`, 0, false},
		{`"1", "2"`, 0, false},
		{`*`, 0, false},
	}
	for _, c := range cases {
		got, ok := ParseETag(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseETag(%q) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
