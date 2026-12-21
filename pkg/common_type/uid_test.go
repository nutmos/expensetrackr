package common_type

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestNormalizeUID(t *testing.T) {
	if got := NormalizeUID("  A1B2C3D4-E5F6-4789-A012-3456789ABCDE "); got != "a1b2c3d4-e5f6-4789-a012-3456789abcde" {
		t.Errorf("NormalizeUID = %q", got)
	}
}

func TestUIDValid(t *testing.T) {
	for _, s := range []UID{"a1b2c3d4-e5f6-4789-a012-3456789abcde", "A1B2C3D4-E5F6-4789-A012-3456789ABCDE"} {
		if !s.Valid() {
			t.Errorf("%q: want valid", s)
		}
	}
	for _, s := range []UID{"", "not-a-uuid", "a1b2c3d4e5f64789a0123456789abcde", "a1b2c3d4-e5f6-4789-a012-3456789abcdg", "a1b2c3d4-e5f6-4789-a012_3456789abcde"} {
		if s.Valid() {
			t.Errorf("%q: want invalid", s)
		}
	}
	// Non-canonical forms that uuid.Validate accepts must still be rejected.
	for _, s := range []UID{
		"urn:uuid:a1b2c3d4-e5f6-4789-a012-3456789abcde",
		"{a1b2c3d4-e5f6-4789-a012-3456789abcde}",
		"a1b2c3d4e5f64789a0123456789abcde",
		" a1b2c3d4-e5f6-4789-a012-3456789abcde",
	} {
		if s.Valid() {
			t.Errorf("%q: non-canonical form, want invalid", s)
		}
	}
}

func TestUIDString(t *testing.T) {
	const s = "a1b2c3d4-e5f6-4789-a012-3456789abcde"
	if got := UID(s).String(); got != s {
		t.Errorf("String() = %q", got)
	}
}

func TestUIDMatches(t *testing.T) {
	if !UID("a1b2c3d4-e5f6-4789-a012-3456789abcde").Matches("A1B2C3D4-E5F6-4789-A012-3456789ABCDE") {
		t.Error("Matches should ignore case")
	}
	if UID("a").Matches("b") {
		t.Error("Matches(a, b)")
	}
}

func TestNewUID(t *testing.T) {
	a, err := NewUID()
	if err != nil || !a.Valid() || a != NormalizeUID(string(a)) {
		t.Fatalf("NewUID = %q, %v", a, err)
	}
	if id := uuid.MustParse(string(a)); id.Version() != 7 || id.Variant() != uuid.RFC4122 {
		t.Errorf("NewUID = %q: version %d, variant %v; want an RFC 9562 v7", a, id.Version(), id.Variant())
	}
	b, _ := NewUID()
	if a == b {
		t.Error("NewUID returned the same uid twice")
	}
	// v7 uids are time-ordered: one made later sorts after (google/uuid keeps
	// them monotonic within a millisecond too).
	if b <= a {
		t.Errorf("NewUID not increasing: %q then %q", a, b)
	}
}

func TestParseUID(t *testing.T) {
	const canon = "a1b2c3d4-e5f6-4789-a012-3456789abcde"
	for _, in := range []string{canon, "  A1B2C3D4-E5F6-4789-A012-3456789ABCDE "} {
		if u, err := ParseUID(in); err != nil || u != canon {
			t.Errorf("ParseUID(%q) = %q, %v; want %q, nil", in, u, err, canon)
		}
	}
	for _, in := range []string{"", "  ", "abc", "a1b2c3d4e5f64789a0123456789abcde", "{" + canon + "}", "urn:uuid:" + canon} {
		if u, err := ParseUID(in); !errors.Is(err, ErrInvalidUID) || u != "" {
			t.Errorf("ParseUID(%q) = %q, %v; want ErrInvalidUID", in, u, err)
		}
	}
}
