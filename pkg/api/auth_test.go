package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // "pgx" driver for direct SQL

	"github.com/nutmos/expensetrackr/pkg/auth"
	"github.com/nutmos/expensetrackr/pkg/store"
	"github.com/nutmos/expensetrackr/pkg/store/storetest"

	"github.com/gin-gonic/gin"
)

// authClient talks to a fresh, unauthenticated server and keeps its cookie.
type authClient struct {
	t      *testing.T
	h      http.Handler
	cookie string
	ip     string
}

// lastAuthDB is the database URL of the last newAuthServer, for tests that
// change rows directly.
var lastAuthDB string

func newAuthServer(t *testing.T, srv *Server) (*Server, *store.Store) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	lastAuthDB = storetest.URL(t)
	st, err := store.Open(lastAuthDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv.Store = st
	return srv, st
}

// login logs c in and fails the test otherwise.
func (c *authClient) login(username, password string) {
	c.t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	if rec := c.req("POST", "/api/auth/login", body, nil); rec.Code != 200 {
		c.t.Fatalf("login %s: %d %s", username, rec.Code, rec.Body)
	}
}

func (c *authClient) req(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.ip != "" {
		r.RemoteAddr = c.ip + ":1234"
	}
	if c.cookie != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.cookie})
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, r)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == sessionCookie {
			c.cookie = ck.Value
			if ck.MaxAge < 0 {
				c.cookie = ""
			}
		}
	}
	return rec
}

func TestAuthFirstRunRegisterLoginLogout(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	h := srv.Router()
	c := &authClient{t: t, h: h}

	// Protected routes need a session; first run is signalled.
	rec := c.req("GET", "/api/transactions", "", nil)
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), "setup_required") {
		t.Fatalf("unauth list: %d %s", rec.Code, rec.Body)
	}
	if rec := c.req("GET", "/api/healthz", "", nil); rec.Code != 200 {
		t.Fatalf("healthz: %d", rec.Code)
	}
	if rec := c.req("GET", "/api/openapi.json", "", nil); rec.Code != 200 {
		t.Fatalf("spec: %d", rec.Code)
	}

	// Validation.
	if rec := c.req("POST", "/api/auth/register", `{"username":"A!","password":"short"}`, nil); rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), `"username"`) || !strings.Contains(rec.Body.String(), `"password"`) {
		t.Fatalf("register invalid: %d %s", rec.Code, rec.Body)
	}
	if rec := c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345","email":"x@y.z"}`, nil); rec.Code != 400 {
		t.Fatalf("register with email field: %d", rec.Code)
	}

	// First-run registration creates the account but does not log in (#165).
	rec = c.req("POST", "/api/auth/register", `{"username":"Nat","password":"pw-12345","display_name":"Nat E"}`, nil)
	if rec.Code != 201 || c.cookie != "" || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("register: %d cookie=%q %s", rec.Code, c.cookie, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "password_hash") || strings.Contains(rec.Body.String(), "$2a$") ||
		!strings.Contains(rec.Body.String(), `"username":"nat"`) || !strings.Contains(rec.Body.String(), `"has_password":true`) ||
		!strings.Contains(rec.Body.String(), `"last_login_at":null`) {
		t.Fatalf("register body: %s", rec.Body)
	}
	if rec := c.req("GET", "/api/auth/me", "", nil); rec.Code != 401 {
		t.Fatalf("me right after register: %d %s", rec.Code, rec.Body)
	}
	// Registration is now closed to anonymous callers; the user logs in.
	if rec := c.req("POST", "/api/auth/register", `{"username":"eve","password":"eve-pass1"}`, nil); rec.Code != 403 {
		t.Fatalf("register after first run: %d", rec.Code)
	}
	rec = c.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil)
	if rec.Code != 200 || c.cookie == "" {
		t.Fatalf("login after register: %d %s", rec.Code, rec.Body)
	}
	setCookie := rec.Header().Get("Set-Cookie")
	for _, want := range []string{"HttpOnly", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(setCookie, want) {
			t.Errorf("cookie %q lacks %s", setCookie, want)
		}
	}
	if strings.Contains(setCookie, "Secure") {
		t.Error("Secure cookie on plain HTTP")
	}
	if rec := c.req("GET", "/api/auth/me", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"display_name":"Nat E"`) {
		t.Fatalf("me: %d %s", rec.Code, rec.Body)
	}
	if rec := c.req("GET", "/api/transactions", "", nil); rec.Code != 200 {
		t.Fatalf("list logged in: %d", rec.Code)
	}

	// Logged in: may register another user without switching sessions.
	me := c.cookie
	if rec := c.req("POST", "/api/auth/register", `{"username":"guest","password":"guest-pass"}`, nil); rec.Code != 201 || c.cookie != me {
		t.Fatalf("register 2nd while logged in: %d %s", rec.Code, rec.Body)
	}
	if rec := c.req("POST", "/api/auth/register", `{"username":"GUEST","password":"guest-pass"}`, nil); rec.Code != 409 {
		t.Fatalf("duplicate username: %d", rec.Code)
	}

	// Logout.
	if rec := c.req("POST", "/api/auth/logout", "", nil); rec.Code != 204 || c.cookie != "" {
		t.Fatalf("logout: %d cookie=%q", rec.Code, c.cookie)
	}
	old := &authClient{t: t, h: h, cookie: me}
	if rec := old.req("GET", "/api/auth/me", "", nil); rec.Code != 401 || !strings.Contains(rec.Body.String(), "unauthenticated") {
		t.Fatalf("old session after logout: %d %s", rec.Code, rec.Body)
	}

	// Registration is closed when logged out.
	if rec := c.req("POST", "/api/auth/register", `{"username":"eve","password":"eve-pass1"}`, nil); rec.Code != 403 {
		t.Fatalf("register after setup: %d", rec.Code)
	}

	// Login: wrong password, unknown user (same message), then success.
	for _, body := range []string{`{"username":"nat","password":"wrong-pass"}`, `{"username":"nobody","password":"pw-12345"}`} {
		rec := c.req("POST", "/api/auth/login", body, nil)
		if rec.Code != 401 || !strings.Contains(rec.Body.String(), "invalid username or password") || c.cookie != "" {
			t.Fatalf("bad login %s: %d %s", body, rec.Code, rec.Body)
		}
	}
	rec = c.req("POST", "/api/auth/login", `{"username":"NAT","password":"pw-12345"}`, nil)
	if rec.Code != 200 || c.cookie == "" || !strings.Contains(rec.Body.String(), `"last_login_at":"`) {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
}

func TestAuthDisabledUserCannotLogin(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	c := &authClient{t: t, h: srv.Router()}
	c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	c.login("nat", "pw-12345")
	c.req("POST", "/api/auth/logout", "", nil)
	db, err := sql.Open("pgx", lastAuthDB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE users SET status = 'disabled'`); err != nil {
		t.Fatal(err)
	}
	if rec := c.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil); rec.Code != 401 {
		t.Fatalf("disabled login: %d", rec.Code)
	}
}

func TestLoginThrottle(t *testing.T) {
	now := time.Now()
	th := auth.NewThrottle()
	th.Now = func() time.Time { return now }
	srv, _ := newAuthServer(t, &Server{Throttle: th})
	h := srv.Router()
	c := &authClient{t: t, h: h, ip: "10.0.0.1"}
	c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	c.login("nat", "pw-12345")
	c.req("POST", "/api/auth/logout", "", nil)
	for i := 0; i < 5; i++ {
		if rec := c.req("POST", "/api/auth/login", `{"username":"nat","password":"nope-nope"}`, nil); rec.Code != 401 {
			t.Fatalf("failure %d: %d", i, rec.Code)
		}
	}
	rec := c.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("locked login: %d %v", rec.Code, rec.Header())
	}
	other := &authClient{t: t, h: h, ip: "10.0.0.2"}
	if rec := other.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil); rec.Code != 200 {
		t.Fatalf("other IP: %d", rec.Code)
	}
	now = now.Add(6 * time.Minute)
	if rec := c.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil); rec.Code != 200 {
		t.Fatalf("after lockout: %d", rec.Code)
	}
}

// Attempts sent at the same time are held to the same limit as attempts sent
// one after another.
func TestPasswordAttemptsInParallel(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	h := srv.Router()
	c := &authClient{t: t, h: h, ip: "10.0.0.1"}
	c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	c.login("nat", "pw-12345")
	for _, tc := range []struct {
		method, path, body string
		wrong              int
	}{
		{"POST", "/api/auth/login", `{"username":"nat","password":"nope-nope"}`, 401},
		{"PUT", "/api/auth/password", `{"current_password":"nope-nope","new_password":"new-pass-1"}`, 403},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var checked, refused atomic.Int32
			var wg sync.WaitGroup
			for range 30 {
				cl := *c
				wg.Go(func() {
					switch rec := cl.req(tc.method, tc.path, tc.body, nil); rec.Code {
					case tc.wrong:
						checked.Add(1)
					case 429:
						refused.Add(1)
					default:
						t.Errorf("status %d %s", rec.Code, rec.Body)
					}
				})
			}
			wg.Wait()
			if checked.Load() != 5 || refused.Load() != 25 {
				t.Errorf("%d passwords checked, %d refused; want 5 and 25", checked.Load(), refused.Load())
			}
		})
	}
}

func TestSessionExpiry(t *testing.T) {
	now := time.Now()
	srv, _ := newAuthServer(t, &Server{Clock: func() time.Time { return now }})
	c := &authClient{t: t, h: srv.Router()}
	c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	c.login("nat", "pw-12345")
	// Sliding: use after 29 days keeps it alive another 30.
	now = now.Add(29 * 24 * time.Hour)
	if rec := c.req("GET", "/api/auth/me", "", nil); rec.Code != 200 {
		t.Fatalf("day 29: %d", rec.Code)
	}
	now = now.Add(29 * 24 * time.Hour)
	if rec := c.req("GET", "/api/auth/me", "", nil); rec.Code != 200 {
		t.Fatalf("day 58 after use: %d", rec.Code)
	}
	now = now.Add(31 * 24 * time.Hour)
	if rec := c.req("GET", "/api/auth/me", "", nil); rec.Code != 401 {
		t.Fatalf("idle 31 days: %d", rec.Code)
	}
}

func TestPasswordChangeInvalidatesOtherSessions(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	h := srv.Router()
	a := &authClient{t: t, h: h}
	a.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	a.login("nat", "pw-12345")
	b := &authClient{t: t, h: h}
	if rec := b.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if rec := a.req("PUT", "/api/auth/password", `{"current_password":"bad-bad-bad","new_password":"new-pass-1"}`, nil); rec.Code != 403 {
		t.Fatalf("wrong current: %d", rec.Code)
	}
	if rec := a.req("PUT", "/api/auth/password", `{"current_password":"pw-12345","new_password":"short"}`, nil); rec.Code != 422 {
		t.Fatalf("short new: %d", rec.Code)
	}
	if rec := a.req("PUT", "/api/auth/password", `{"current_password":"pw-12345","new_password":"new-pass-1"}`, nil); rec.Code != 204 {
		t.Fatalf("change: %d %s", rec.Code, rec.Body)
	}
	if rec := a.req("GET", "/api/auth/me", "", nil); rec.Code != 200 {
		t.Fatalf("own session after change: %d", rec.Code)
	}
	if rec := b.req("GET", "/api/auth/me", "", nil); rec.Code != 401 {
		t.Fatalf("other session after change: %d", rec.Code)
	}
	c := &authClient{t: t, h: h}
	if rec := c.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil); rec.Code != 401 {
		t.Fatalf("old password: %d", rec.Code)
	}
	if rec := c.req("POST", "/api/auth/login", `{"username":"nat","password":"new-pass-1"}`, nil); rec.Code != 200 {
		t.Fatalf("new password: %d", rec.Code)
	}
}

// Of several changes made at once with the same current password, only one
// succeeds (issue #353).
func TestPasswordChangesInParallel(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	h := srv.Router()
	first := &authClient{t: t, h: h}
	first.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	clients := make([]*authClient, 4) // under the throttle's 5 attempts
	for i := range clients {
		clients[i] = &authClient{t: t, h: h}
		clients[i].login("nat", "pw-12345")
	}
	var changed atomic.Int32
	var winner atomic.Value
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, c := range clients {
		wg.Go(func() {
			<-start
			body := fmt.Sprintf(`{"current_password":"pw-12345","new_password":"new-pass-%d"}`, i)
			switch rec := c.req("PUT", "/api/auth/password", body, nil); rec.Code {
			case 204:
				changed.Add(1)
				winner.Store(fmt.Sprintf("new-pass-%d", i))
			case 401, 403: // logged out by, or too late for, the one that won
			default:
				t.Errorf("status %d %s", rec.Code, rec.Body)
			}
		})
	}
	close(start)
	wg.Wait()
	if n := changed.Load(); n != 1 {
		t.Fatalf("%d changes succeeded, want 1", n)
	}
	(&authClient{t: t, h: h}).login("nat", winner.Load().(string))
}

// A login whose password is replaced after it was checked fails like any
// wrong password: 401, the browser's session is kept, and the attempt counts
// towards the throttle (issue #353).
func TestLoginOvertakenByPasswordChange(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	h := srv.Router()
	c := &authClient{t: t, h: h, ip: "10.0.0.1"}
	c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	c.login("nat", "pw-12345")
	before := c.cookie

	db, err := sql.Open("pgx", lastAuthDB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	newHash, err := auth.HashPassword("new-pass-1")
	if err != nil {
		t.Fatal(err)
	}
	// The change is made but not committed: the login still reads the old
	// hash, then waits for the row.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE users SET password_hash = $1 WHERE username = 'nat'`, newHash); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	other := *c
	go func() { done <- other.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var waiting bool
		if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted AND pid IN
			(SELECT pid FROM pg_stat_activity WHERE datname = current_database() AND query LIKE 'INSERT INTO sessions%'))`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the login did not wait for the password change")
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if rec := <-done; rec.Code != 401 || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("overtaken login: %d %s, cookie %q", rec.Code, rec.Body, rec.Header().Get("Set-Cookie"))
	}
	c.cookie = before
	if rec := c.req("GET", "/api/auth/me", "", nil); rec.Code != 200 {
		t.Errorf("the browser's session after the failed login: %d", rec.Code)
	}
	for i := range 5 {
		want := 401
		if i == 4 { // the overtaken login was the first of the five
			want = 429
		}
		if rec := c.req("POST", "/api/auth/login", `{"username":"nat","password":"nope-nope"}`, nil); rec.Code != want {
			t.Errorf("wrong password %d: %d, want %d", i+1, rec.Code, want)
		}
	}
}

func TestProtectedRoutes401(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	h := srv.Router()
	c := &authClient{t: t, h: h}
	c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	c.login("nat", "pw-12345")
	anon := &authClient{t: t, h: h, cookie: "not-a-real-token"}
	for _, rt := range h.Routes() {
		if !strings.HasPrefix(rt.Path, "/api/") || publicAPI[rt.Method+" "+rt.Path] {
			continue
		}
		path := strings.ReplaceAll(rt.Path, ":uid", "1a8af4f6-006a-4712-baba-eb8f433bccb1")
		body := ""
		if rt.Method != "GET" && rt.Method != "DELETE" {
			body = "{}"
		}
		rec := anon.req(rt.Method, path, body, nil)
		if rec.Code != 401 || !strings.Contains(rec.Body.String(), `"error"`) {
			t.Errorf("%s %s without session: %d %s", rt.Method, path, rec.Code, rec.Body)
		}
	}
}

func TestCSRFGuard(t *testing.T) {
	srv, _ := newAuthServer(t, &Server{})
	h := srv.Router()
	c := &authClient{t: t, h: h}
	c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	c.login("nat", "pw-12345")
	cat := `{"name":"Food","type":"expense"}`
	cases := []struct {
		hdr  map[string]string
		want int
	}{
		{map[string]string{"Origin": "https://evil.example"}, 403},
		{map[string]string{"Origin": "null"}, 403},
		{map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{map[string]string{"Sec-Fetch-Site": "same-site"}, 403},
		{map[string]string{"Content-Type": "text/plain"}, 415},
		{map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, 415},
		{map[string]string{"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin"}, 201},
	}
	for _, tc := range cases {
		if rec := c.req("POST", "/api/categories", cat, tc.hdr); rec.Code != tc.want {
			t.Errorf("%v: %d want %d (%s)", tc.hdr, rec.Code, tc.want, rec.Body)
		}
	}
	// Login is guarded too (login CSRF).
	if rec := c.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, map[string]string{"Origin": "https://evil.example"}); rec.Code != 403 {
		t.Errorf("cross-origin login: %d", rec.Code)
	}
	// Reads are not affected.
	if rec := c.req("GET", "/api/categories", "", map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != 200 {
		t.Errorf("cross-site GET: %d", rec.Code)
	}
}

func TestPasswordChangeThrottle(t *testing.T) {
	now := time.Now()
	th := auth.NewThrottle()
	th.Now = func() time.Time { return now }
	srv, _ := newAuthServer(t, &Server{Throttle: th})
	h := srv.Router()
	a := &authClient{t: t, h: h, ip: "10.0.0.1"}
	a.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil)
	a.login("nat", "pw-12345")
	for i := 0; i < 5; i++ {
		if rec := a.req("PUT", "/api/auth/password", `{"current_password":"guess-guess","new_password":"new-pass-1"}`, nil); rec.Code != 403 {
			t.Fatalf("failure %d: %d", i, rec.Code)
		}
	}
	// Locked even with the right password, and from another IP/session.
	rec := a.req("PUT", "/api/auth/password", `{"current_password":"pw-12345","new_password":"new-pass-1"}`, nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("locked change: %d %v", rec.Code, rec.Header())
	}
	b := &authClient{t: t, h: h, ip: "10.0.0.2"}
	if rec := b.req("POST", "/api/auth/login", `{"username":"nat","password":"pw-12345"}`, nil); rec.Code != 200 {
		t.Fatalf("login: %d", rec.Code)
	}
	if rec := b.req("PUT", "/api/auth/password", `{"current_password":"pw-12345","new_password":"new-pass-1"}`, nil); rec.Code != 429 {
		t.Fatalf("locked change, other session: %d", rec.Code)
	}
	now = now.Add(6 * time.Minute)
	if rec := a.req("PUT", "/api/auth/password", `{"current_password":"pw-12345","new_password":"new-pass-1"}`, nil); rec.Code != 204 {
		t.Fatalf("after lockout: %d %s", rec.Code, rec.Body)
	}
}
