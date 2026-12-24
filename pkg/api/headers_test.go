package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nutmos/expensetrackr/pkg/apidoc"

	"github.com/gin-gonic/gin"
)

// Every response carries the hardening headers (issue #82); Swagger UI gets
// its own, relaxed CSP. Only public routes and error responses are used, so
// no database is needed (Store is nil).
func TestSecurityHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	static := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>Expense Log</title>")},
		"router.js":  {Data: []byte("// js")},
	}
	h := (&Server{Static: static}).Router()
	for _, tc := range []struct {
		method, path string
		code         int
		csp          string
	}{
		{"GET", "/", http.StatusOK, ContentSecurityPolicy},
		{"GET", "/transactions/new", http.StatusOK, ContentSecurityPolicy},
		{"GET", "/static/router.js", http.StatusOK, ContentSecurityPolicy},
		{"GET", "/api/healthz", http.StatusOK, ContentSecurityPolicy},
		{"GET", "/api/transactions", http.StatusUnauthorized, ContentSecurityPolicy},
		{"GET", "/api/openapi.json", http.StatusOK, ContentSecurityPolicy},
		{"GET", "/no-such-page", http.StatusNotFound, ContentSecurityPolicy},
		{"POST", "/api/transactions", http.StatusForbidden, ContentSecurityPolicy}, // cross-site, rejected by csrfGuard
		{"GET", "/swagger/", http.StatusOK, apidoc.UIContentSecurityPolicy},
		{"GET", "/swagger/swagger-ui.css", http.StatusOK, apidoc.UIContentSecurityPolicy},
		{"GET", "/swagger/missing.js", http.StatusNotFound, apidoc.UIContentSecurityPolicy},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.method == "POST" {
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Errorf("%s %s: status %d, want %d", tc.method, tc.path, rec.Code, tc.code)
		}
		for k, want := range map[string]string{
			"X-Content-Type-Options":  "nosniff",
			"X-Frame-Options":         "DENY",
			"Referrer-Policy":         "same-origin",
			"Content-Security-Policy": tc.csp,
		} {
			if got := rec.Header().Values(k); len(got) != 1 || got[0] != want {
				t.Errorf("%s %s: %s = %q, want %q", tc.method, tc.path, k, got, want)
			}
		}
	}
}

// Strict-Transport-Security is sent only when the browser came over HTTPS,
// and X-Forwarded-Proto counts only from a trusted proxy.
func TestStrictTransportSecurity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	trusted, err := ParseTrustedProxies("172.18.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	h := (&Server{TrustedProxies: trusted}).Router()
	for _, tc := range []struct {
		name, remote, proto string
		tls                 bool
		want                string
	}{
		{"plain http", "192.0.2.9:4000", "", false, ""},
		{"direct TLS", "192.0.2.9:4000", "", true, strictTransportSecurity},
		{"trusted proxy, https", "172.18.0.3:4000", "https", false, strictTransportSecurity},
		{"trusted proxy, http", "172.18.0.3:4000", "http", false, ""},
		{"untrusted client claims https", "192.0.2.9:4000", "https", false, ""},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
		req.RemoteAddr = tc.remote
		if tc.proto != "" {
			req.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		if tc.tls {
			req.TLS = &tls.ConnectionState{}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("Strict-Transport-Security"); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The session cookie is Secure whenever the browser came over HTTPS, also
// through a TLS-terminating proxy (issues #78 and #153), both when it is set
// and when it is cleared.
func TestSecureCookie(t *testing.T) {
	trusted, err := ParseTrustedProxies("172.18.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	srv, _ := newAuthServer(t, &Server{TrustedProxies: trusted})
	h := srv.Router()
	c := &authClient{t: t, h: h}
	if rec := c.req("POST", "/api/auth/register", `{"username":"nat","password":"pw-12345"}`, nil); rec.Code != 201 {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	for _, tc := range []struct {
		name, remote, proto string
		tls, want           bool
	}{
		{"plain http", "192.0.2.9:4000", "", false, false},
		{"direct TLS", "192.0.2.9:4000", "", true, true},
		{"trusted proxy, https", "172.18.0.3:4000", "https", false, true},
		{"trusted proxy, http", "172.18.0.3:4000", "http", false, false},
		{"untrusted client claims https", "192.0.2.9:4000", "https", false, false},
	} {
		for path, body := range map[string]string{"/api/auth/login": `{"username":"nat","password":"pw-12345"}`, "/api/auth/logout": ""} {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.RemoteAddr = tc.remote
			if body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.proto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			cookies := rec.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Name != sessionCookie {
				t.Errorf("%s: %s: %d, cookies %v", tc.name, path, rec.Code, cookies)
				continue
			}
			if cookies[0].Secure != tc.want {
				t.Errorf("%s: %s: Secure = %v, want %v", tc.name, path, cookies[0].Secure, tc.want)
			}
		}
	}
}
