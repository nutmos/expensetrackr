package auth

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func init() { BcryptCost = 4 }

func TestHashAndCheck(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$2a$") || strings.Contains(h, "correct horse") {
		t.Fatalf("unexpected hash %q", h)
	}
	if !CheckPassword(h, "correct horse") {
		t.Error("right password rejected")
	}
	if CheckPassword(h, "wrong horse") || CheckPassword("", "correct horse") {
		t.Error("wrong password accepted")
	}
	h2, _ := HashPassword("correct horse")
	if h == h2 {
		t.Error("hashes are not salted")
	}
	if _, err := HashPassword(strings.Repeat("a", 73)); err == nil {
		t.Error("73-byte password hashed")
	}
}

func TestPasswordRules(t *testing.T) {
	for pw, ok := range map[string]bool{"": false, "1234567": false, "12345678": true, strings.Repeat("x", 72): true, strings.Repeat("x", 73): false} {
		if got := CheckPasswordRules(pw) == ""; got != ok {
			t.Errorf("%d bytes: ok=%v want %v", len(pw), got, ok)
		}
	}
}

func TestToken(t *testing.T) {
	a, _ := NewToken()
	b, _ := NewToken()
	if a == b || len(a) != 43 {
		t.Fatalf("tokens %q %q", a, b)
	}
	h1, h2 := HashToken(a), HashToken(a)
	if h1 == a || len(h1) != 64 || h1 != h2 {
		t.Error("bad token hash")
	}
}

func newTestThrottle() (*Throttle, *time.Time) {
	now := time.Unix(1000, 0)
	th := NewThrottle()
	th.Now = func() time.Time { return now }
	return th, &now
}

func TestThrottle(t *testing.T) {
	th, now := newTestThrottle()
	for i := range 5 {
		if d := th.Reserve("k"); d != 0 {
			t.Fatalf("attempt %d refused for %v", i+1, d)
		}
	}
	if d := th.Reserve("k"); d != 5*time.Minute {
		t.Fatalf("6th attempt: locked for %v, want 5m", d)
	}
	if th.Reserve("other") != 0 {
		t.Fatal("another key is locked")
	}
	*now = now.Add(5 * time.Minute)
	for i := range 5 {
		if d := th.Reserve("k"); d != 0 {
			t.Fatalf("attempt %d after lockout refused for %v", i+1, d)
		}
	}
	th.Reset("k")
	if d := th.Reserve("k"); d != 0 {
		t.Fatalf("locked for %v after reset", d)
	}
}

func TestThrottleWindow(t *testing.T) {
	th, now := newTestThrottle()
	for range 4 {
		th.Reserve("k")
	}
	*now = now.Add(15*time.Minute + time.Second)
	for i := range 5 {
		if d := th.Reserve("k"); d != 0 {
			t.Fatalf("attempt %d in a new window refused for %v", i+1, d)
		}
	}
}

func TestThrottleRelease(t *testing.T) {
	th, _ := newTestThrottle()
	for range 5 {
		th.Reserve("k")
	}
	th.Release("k") // the one that locked it
	if d := th.Reserve("k"); d != 0 {
		t.Fatalf("locked for %v after release", d)
	}
	if th.Reserve("k") == 0 {
		t.Fatal("release gave back more than one attempt")
	}
	th.Release("unknown")
	th.Reserve("j")
	th.Release("j")
	if len(th.m) != 1 {
		t.Errorf("%d entries, want only k", len(th.m))
	}
}

func TestThrottleParallel(t *testing.T) {
	th, _ := newTestThrottle()
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if th.Reserve("k") == 0 {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if n := allowed.Load(); n != 5 {
		t.Fatalf("%d parallel attempts allowed, want 5", n)
	}
}

func TestThrottlePrunesExpired(t *testing.T) {
	th, now := newTestThrottle()
	for i := range 100 {
		th.Reserve(strconv.Itoa(i))
	}
	*now = now.Add(15*time.Minute + time.Second)
	th.Reserve("k")
	if len(th.m) != 1 {
		t.Fatalf("%d entries after the window, want 1", len(th.m))
	}
}

func TestThrottleCap(t *testing.T) {
	th, now := newTestThrottle()
	for range 5 {
		th.Reserve("locked") // the oldest entry
	}
	for i := range maxThrottleEntries + 50 {
		*now = now.Add(time.Millisecond)
		th.Reserve(strconv.Itoa(i))
	}
	if len(th.m) != maxThrottleEntries {
		t.Fatalf("%d entries, want %d", len(th.m), maxThrottleEntries)
	}
	if th.Reserve("locked") == 0 {
		t.Error("filling the map lifted a lock")
	}
}
