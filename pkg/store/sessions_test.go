package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nutmos/expensetrackr/pkg/user"
)

func strp(s string) *string { return &s }

func TestRegisterAndSessions(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	if ok, _ := st.HasPasswordUser(ctx); ok {
		t.Fatal("fresh db has password user")
	}
	u := user.User{Username: strp("alice"), DisplayName: "Alice"}
	if err := st.RegisterUser(ctx, &u, "$2a$04$hash", true); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.HasPasswordUser(ctx); !ok {
		t.Fatal("no password user after register")
	}
	u2 := user.User{Username: strp("bob"), DisplayName: "Bob"}
	if err := st.RegisterUser(ctx, &u2, "$2a$04$hash", true); !errors.Is(err, ErrRegistrationClosed) {
		t.Fatalf("second first-run register: %v", err)
	}
	u3 := user.User{Username: strp("alice"), DisplayName: "A2"}
	if err := st.RegisterUser(ctx, &u3, "$2a$04$hash", false); !errors.Is(err, ErrDuplicateUsername) {
		t.Fatalf("duplicate: %v", err)
	}

	now := time.Now()
	mk := func(h string) {
		if err := st.CreateSession(ctx, &Session{TokenHash: h, UserUID: u.UID.String(), CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeenAt: now}, "$2a$04$hash"); err != nil {
			t.Fatal(err)
		}
	}
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	mk(a)
	mk(b)
	if se, err := st.GetSession(ctx, a); err != nil || se.UserUID != u.UID.String() {
		t.Fatalf("get session: %+v %v", se, err)
	}
	if err := st.ChangePassword(ctx, u.UID.String(), "$2a$04$hash", "$2a$04$new", a); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetSession(ctx, b); !errors.Is(err, ErrNotFound) {
		t.Error("other session survived password change")
	}
	if _, err := st.GetSession(ctx, a); err != nil {
		t.Error("current session removed by password change")
	}
	if err := st.DeleteExpiredSessions(ctx, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetSession(ctx, a); !errors.Is(err, ErrNotFound) {
		t.Error("expired session not pruned")
	}
}

// TestResetPassword: the offline reset replaces the hash and ends every
// session of that user (none is kept), but not other users' sessions.
func TestResetPassword(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	u := user.User{Username: strp("alice"), DisplayName: "Alice"}
	if err := st.RegisterUser(ctx, &u, "$2a$04$old", true); err != nil {
		t.Fatal(err)
	}
	other := user.User{Username: strp("bob"), DisplayName: "Bob"}
	if err := st.RegisterUser(ctx, &other, "$2a$04$bob", false); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	for h, owner := range map[string]user.User{a: u, b: u, c: other} {
		if err := st.CreateSession(ctx, &Session{TokenHash: h, UserUID: owner.UID.String(), CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeenAt: now}, *owner.PasswordHash); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.ResetPassword(ctx, u.UID.String(), "$2a$04$new"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{a, b} {
		if _, err := st.GetSession(ctx, h); !errors.Is(err, ErrNotFound) {
			t.Errorf("session %.1s… survived the reset: %v", h, err)
		}
	}
	if _, err := st.GetSession(ctx, c); err != nil {
		t.Errorf("other user's session removed: %v", err)
	}
	got, err := st.GetUserByUID(ctx, u.UID.String())
	if err != nil {
		t.Fatal(err)
	}
	if got.PasswordHash == nil || *got.PasswordHash != "$2a$04$new" || got.PasswordUpdated == nil {
		t.Errorf("hash not replaced: %+v", got)
	}
	if err := st.ResetPassword(ctx, "00000000-0000-4000-8000-000000000000", "$2a$04$x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown uid: %v", err)
	}
	if err := st.ResetPassword(ctx, u.UID.String(), ""); err == nil {
		t.Error("empty hash accepted")
	}
}

// TestStalePasswordHash: a password that was replaced after it was checked
// neither logs in nor changes the password (issue #353).
func TestStalePasswordHash(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	u := user.User{Username: strp("alice"), DisplayName: "Alice"}
	if err := st.RegisterUser(ctx, &u, "$2a$04$old", true); err != nil {
		t.Fatal(err)
	}
	uid := u.UID.String()
	if err := st.ResetPassword(ctx, uid, "$2a$04$new"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	se := Session{TokenHash: strings.Repeat("a", 64), UserUID: uid, CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeenAt: now}
	if err := st.CreateSession(ctx, &se, "$2a$04$old"); !errors.Is(err, ErrPasswordChanged) {
		t.Errorf("session with the old password: %v", err)
	}
	if _, err := st.GetSession(ctx, se.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Errorf("session stored: %v", err)
	}
	if err := st.ChangePassword(ctx, uid, "$2a$04$old", "$2a$04$evil", ""); !errors.Is(err, ErrPasswordChanged) {
		t.Errorf("change with the old password: %v", err)
	}
	if got, err := st.GetUserByUID(ctx, uid); err != nil || *got.PasswordHash != "$2a$04$new" {
		t.Errorf("hash replaced: %+v %v", got, err)
	}
	// A user without a password has no current one to match, not even "".
	profile := user.User{Username: strp("bob"), DisplayName: "Bob"}
	if err := st.CreateUser(ctx, &profile); err != nil {
		t.Fatal(err)
	}
	if err := st.ChangePassword(ctx, profile.UID.String(), "", "$2a$04$evil", ""); !errors.Is(err, ErrPasswordChanged) {
		t.Errorf("change without a password: %v", err)
	}
	if err := st.ChangePassword(ctx, "00000000-0000-4000-8000-000000000000", "$2a$04$x", "$2a$04$y", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown uid: %v", err)
	}
}

// TestLoginDuringPasswordChange: whichever comes first, no session made with
// the old password is left after the change.
func TestLoginDuringPasswordChange(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	u := user.User{Username: strp("alice"), DisplayName: "Alice"}
	hash := "$2a$04$0"
	if err := st.RegisterUser(ctx, &u, hash, true); err != nil {
		t.Fatal(err)
	}
	uid := u.UID.String()
	now := time.Now()
	for i := 1; i <= 40; i++ {
		next := fmt.Sprintf("$2a$04$%d", i)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for j := range 4 {
			se := Session{TokenHash: fmt.Sprintf("%064d", i*10+j), UserUID: uid, CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeenAt: now}
			wg.Go(func() {
				<-start
				if err := st.CreateSession(ctx, &se, hash); err != nil && !errors.Is(err, ErrPasswordChanged) {
					t.Errorf("create session: %v", err)
				}
			})
		}
		wg.Go(func() {
			<-start
			if err := st.ChangePassword(ctx, uid, hash, next, ""); err != nil {
				t.Errorf("change password: %v", err)
			}
		})
		close(start)
		wg.Wait()
		var left int
		if err := st.db.QueryRowContext(ctx, `SELECT count(*) FROM sessions`).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left != 0 {
			t.Fatalf("round %d: %d sessions with the old password survived the change", i, left)
		}
		hash = next
	}
}
