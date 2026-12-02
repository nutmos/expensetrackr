package validate

import "testing"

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
