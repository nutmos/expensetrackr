// Package auth holds the building blocks of username/password sign-in:
// password hashing (bcrypt), password rules, session tokens and a small
// in-memory failed-login throttle. HTTP wiring lives in pkg/api.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	// MinPasswordLen is the minimum password length in bytes.
	MinPasswordLen = 8
	// MaxPasswordLen is bcrypt's input limit; longer passwords are rejected
	// rather than silently truncated.
	MaxPasswordLen = 72
	// SessionTTL is how long a session lives without being used (sliding).
	SessionTTL = 30 * 24 * time.Hour
	// TokenBytes is the size of the random session token.
	TokenBytes = 32
)

// BcryptCost is the bcrypt work factor. Tests may lower it.
var BcryptCost = 12

// CheckPasswordRules returns "" if pw is acceptable, else a message.
func CheckPasswordRules(pw string) string {
	if len(pw) < MinPasswordLen {
		return "must be at least 8 characters"
	}
	if len(pw) > MaxPasswordLen {
		return "must be at most 72 bytes"
	}
	return ""
}

// HashPassword returns a bcrypt hash ("$2a$12$...") of pw.
func HashPassword(pw string) (string, error) {
	if len(pw) > MaxPasswordLen {
		return "", errors.New("password too long")
	}
	b, err := bcrypt.GenerateFromPassword([]byte(pw), BcryptCost)
	return string(b), err
}

// dummyHash is compared against when the username does not exist, so a
// failed login takes about as long whether or not the user exists.
var (
	dummyOnce sync.Once
	dummyHash []byte
)

// CheckPassword reports whether pw matches hash. An empty hash (unknown user
// or a user without a password) still runs one bcrypt comparison and fails.
func CheckPassword(hash, pw string) bool {
	if hash == "" {
		dummyOnce.Do(func() { dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dummy-password"), BcryptCost) })
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(pw))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// NewToken returns a random URL-safe session token (32 bytes of entropy).
func NewToken() (string, error) {
	b := make([]byte, TokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HashToken is what the database stores for a token (SHA-256, hex). The raw
// token only ever lives in the client's cookie.
func HashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// maxThrottleEntries caps how many keys a Throttle remembers.
const maxThrottleEntries = 10000

// throttlePruneEvery is how often Reserve drops expired entries.
const throttlePruneEvery = time.Minute

// Throttle limits password guesses per key (username + client IP). After
// MaxFailures failures within Window the key is locked for Lockout.
//
// An attempt is counted by Reserve before the password is checked, not after
// it fails, so attempts running at the same time cannot exceed the limit.
// State is in memory only (reset on restart). Its size is bounded: keys are
// stored hashed, expired entries are pruned, and the number of entries is
// capped.
type Throttle struct {
	MaxFailures int
	Window      time.Duration
	Lockout     time.Duration
	Now         func() time.Time

	mu        sync.Mutex
	m         map[throttleKey]*throttleEntry
	lastPrune time.Time
}

// throttleKey is the SHA-256 of a key: callers' keys hold client input of any
// length, so the key itself is not kept.
type throttleKey [sha256.Size]byte

type throttleEntry struct {
	failures    int // attempts that failed or are still being checked
	first       time.Time
	lockedUntil time.Time // zero until failures reaches MaxFailures
}

// expired reports whether e no longer affects its key.
func (e *throttleEntry) expired(now time.Time, window time.Duration) bool {
	if !e.lockedUntil.IsZero() {
		return !now.Before(e.lockedUntil)
	}
	return now.Sub(e.first) > window
}

// NewThrottle returns the default throttle: 5 failures in 15 minutes lock
// the key for 5 minutes.
func NewThrottle() *Throttle {
	return &Throttle{MaxFailures: 5, Window: 15 * time.Minute, Lockout: 5 * time.Minute, Now: time.Now}
}

// Reserve counts an attempt for key as failed and returns 0, or returns how
// long key is still locked, in which case the attempt must be refused. Call
// it before checking the password, then Reset if the password was right, or
// Release if it was never checked. A wrong password needs no further call.
func (t *Throttle) Reserve(key string) time.Duration {
	k := throttleKey(sha256.Sum256([]byte(key)))
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.Now()
	if now.Sub(t.lastPrune) >= throttlePruneEvery {
		t.pruneLocked(now)
	}
	e := t.m[k]
	if e != nil && e.expired(now, t.Window) {
		delete(t.m, k)
		e = nil
	}
	if e == nil {
		if len(t.m) >= maxThrottleEntries {
			t.evictLocked()
		}
		if t.m == nil {
			t.m = map[throttleKey]*throttleEntry{}
		}
		e = &throttleEntry{first: now}
		t.m[k] = e
	}
	if !e.lockedUntil.IsZero() {
		return e.lockedUntil.Sub(now)
	}
	e.failures++
	if e.failures >= t.MaxFailures {
		e.lockedUntil = now.Add(t.Lockout)
	}
	return 0
}

// Release takes back one Reserve of key whose password was never checked
// (for example because the database failed).
func (t *Throttle) Release(key string) {
	k := throttleKey(sha256.Sum256([]byte(key)))
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.m[k]
	if e == nil {
		return
	}
	e.failures--
	e.lockedUntil = time.Time{}
	if e.failures <= 0 {
		delete(t.m, k)
	}
}

// Reset forgets key (after a correct password).
func (t *Throttle) Reset(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, throttleKey(sha256.Sum256([]byte(key))))
}

func (t *Throttle) pruneLocked(now time.Time) {
	t.lastPrune = now
	for k, e := range t.m {
		if e.expired(now, t.Window) {
			delete(t.m, k)
		}
	}
}

// evictLocked makes room for one entry. It drops the oldest entry that is
// not locked, and a locked one (the oldest) only when all of them are, so
// that filling the map does not readily lift a lock.
func (t *Throttle) evictLocked() {
	var victim throttleKey
	var oldest *throttleEntry
	for k, e := range t.m {
		if oldest != nil {
			locked, oldestLocked := !e.lockedUntil.IsZero(), !oldest.lockedUntil.IsZero()
			if locked != oldestLocked {
				if locked {
					continue
				}
			} else if !e.first.Before(oldest.first) {
				continue
			}
		}
		victim, oldest = k, e
	}
	delete(t.m, victim)
}

// Personal API tokens (docs/auth.md, "API tokens").
const (
	// APITokenPrefix starts every API token so it is recognizable in logs,
	// config files and secret scanners.
	APITokenPrefix = "ext_"
	// APITokenDisplayLen is how many leading characters of a token (prefix
	// included) are kept as a non-secret hint for lists.
	APITokenDisplayLen = len(APITokenPrefix) + 8
)

// NewAPIToken returns a new API token (APITokenPrefix + 32 random bytes,
// base64url) and its non-secret display prefix.
func NewAPIToken() (token, display string, err error) {
	raw, err := NewToken()
	if err != nil {
		return "", "", err
	}
	token = APITokenPrefix + raw
	return token, token[:APITokenDisplayLen], nil
}
