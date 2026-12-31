package clock

import (
	"testing"
	"time"
)

func TestFuncNow(t *testing.T) {
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if got := Func(func() time.Time { return fixed }).Now(); !got.Equal(fixed) {
		t.Fatalf("Now() = %v, want %v", got, fixed)
	}
	var zero Func
	before := time.Now()
	if got := zero.Now(); got.Before(before) || time.Since(got) > time.Minute {
		t.Fatalf("nil Func: Now() = %v, want about %v", got, before)
	}
}
