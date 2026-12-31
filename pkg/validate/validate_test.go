package validate

import (
	"errors"
	"fmt"
	"testing"
)

func TestValidationErrorSortsFields(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields map[string]string
		want   string
	}{
		{"empty", nil, "validation failed: "},
		{"one", map[string]string{"amount": "is required"}, "validation failed: amount is required"},
		{
			"sorted by field name",
			map[string]string{"type": "is unknown", "amount": "is required", "currency": "is invalid"},
			"validation failed: amount is required; currency is invalid; type is unknown",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &ValidationError{Fields: tc.fields}
			// Map iteration order is random; repeat so an unsorted
			// implementation is very likely to be caught.
			for i := 0; i < 20; i++ {
				if got := e.Error(); got != tc.want {
					t.Fatalf("Error() = %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestRequestError(t *testing.T) {
	var err error = &RequestError{Msg: "unknown field foo"}
	if got := err.Error(); got != "unknown field foo" {
		t.Errorf("Error() = %q", got)
	}
}

func TestNewFieldError(t *testing.T) {
	err := NewFieldError("amount", "is required")
	ve, ok := err.(*ValidationError)
	if !ok || len(ve.Fields) != 1 || ve.Fields["amount"] != "is required" {
		t.Fatalf("NewFieldError = %#v", err)
	}
}

func TestFields(t *testing.T) {
	f := Fields{}
	if err := f.Err(); err != nil {
		t.Fatalf("empty Err() = %v, want nil", err)
	}
	f.Add("name", "")
	if f.Has("name") || len(f) != 0 {
		t.Fatalf("Add with empty msg recorded a field: %v", f)
	}
	f.Add("name", "is required")
	if !f.Has("name") || f.Has("type") {
		t.Fatalf("Has: %v", f)
	}
	var ve *ValidationError
	if !errors.As(f.Err(), &ve) || ve.Fields["name"] != "is required" {
		t.Fatalf("Err() = %v", f.Err())
	}
}

func TestFieldsAddErr(t *testing.T) {
	f := Fields{}
	f.AddErr("email", nil)
	if len(f) != 0 {
		t.Fatalf("AddErr(nil) recorded a field: %v", f)
	}
	f.AddErr("email", errors.New("must be a valid email address"))
	if f["email"] != "must be a valid email address" {
		t.Fatalf("AddErr: %v", f)
	}
}

func TestFieldsMerge(t *testing.T) {
	f := Fields{"name": "is required"}
	if err := f.Merge("preferences", nil); err != nil || len(f) != 1 {
		t.Fatalf("Merge(nil) = %v, fields %v", err, f)
	}
	nested := &ValidationError{Fields: map[string]string{"base_currency": "is unknown", "preferences": "must be a JSON object"}}
	if err := f.Merge("preferences", nested); err != nil {
		t.Fatalf("Merge = %v", err)
	}
	want := map[string]string{
		"name":                      "is required",
		"preferences.base_currency": "is unknown",
		"preferences":               "must be a JSON object",
	}
	if len(f) != len(want) {
		t.Fatalf("fields = %v, want %v", f, want)
	}
	for k, v := range want {
		if f[k] != v {
			t.Errorf("fields[%q] = %q, want %q", k, f[k], v)
		}
	}

	g := Fields{}
	if err := g.Merge("", fmt.Errorf("wrapped: %w", nested)); err != nil || g["base_currency"] != "is unknown" {
		t.Fatalf("Merge(\"\", wrapped) = %v, fields %v", err, g)
	}

	other := errors.New("database down")
	if err := g.Merge("x", other); err != other {
		t.Fatalf("Merge(other) = %v, want it returned unchanged", err)
	}
}

func TestText(t *testing.T) {
	for _, tc := range []struct {
		in       string
		required bool
		max      int
		want     string
		msg      string
	}{
		{"  Groceries ", true, 100, "Groceries", ""},
		{"   ", true, 100, "", "is required"},
		{"", false, 100, "", ""},
		{"abcd", false, 3, "abcd", "must be at most 3 characters"},
		{"abc", true, 3, "abc", ""},
		// Characters, not bytes: 3 Thai runes are 9 bytes.
		{"กขค", true, 3, "กขค", ""},
		{"กขคง", true, 3, "กขคง", "must be at most 3 characters"},
	} {
		got, msg := Text(tc.in, tc.required, tc.max)
		if got != tc.want || msg != tc.msg {
			t.Errorf("Text(%q, %v, %d) = %q, %q; want %q, %q", tc.in, tc.required, tc.max, got, msg, tc.want, tc.msg)
		}
	}
}

func TestBadText(t *testing.T) {
	for _, s := range []string{"", "coffee", "a\nb\tc", "\u0e01\u0e32\u0e41\u0e1f \U0001F600", "\uFFFD"} {
		if msg := BadText(s); msg != "" {
			t.Errorf("BadText(%q) = %q, want \"\"", s, msg)
		}
	}
	for _, s := range []string{"\x00", "a\x00b", "\xff", "a\xc3", "\xed\xa0\x80"} {
		if msg := BadText(s); msg != ErrBadText {
			t.Errorf("BadText(%q) = %q, want ErrBadText", s, msg)
		}
		if msg := TooLong(s, 100); msg != ErrBadText {
			t.Errorf("TooLong(%q) = %q, want ErrBadText", s, msg)
		}
		if _, msg := Text(s, true, 100); msg != ErrBadText {
			t.Errorf("Text(%q) = %q, want ErrBadText", s, msg)
		}
	}
}
