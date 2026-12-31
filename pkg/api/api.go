// Package api wires the HTTP routes (JSON API + web page) using Gin.
package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/apidoc"
	"github.com/nutmos/expensetrackr/pkg/auth"
	"github.com/nutmos/expensetrackr/pkg/clock"
	"github.com/nutmos/expensetrackr/pkg/fx"
	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/store"

	"github.com/gin-gonic/gin"
)

const maxBodyBytes = 64 << 10

// Server holds dependencies for the HTTP handlers.
type Server struct {
	Store *store.Store
	// Static is the web assets filesystem; it must contain index.html.
	Static fs.FS
	// indexHTML is index.html with versioned /static/ URLs, built once by
	// Router (versionedIndex); nil if index.html could not be read.
	indexHTML []byte
	// FX looks up exchange rates for cross-currency transfers and
	// GET /api/exchange-rates; nil means no rate service (503, use to_amount).
	FX *fx.Client
	// Throttle overrides the failed-login throttle (tests); nil = default.
	Throttle *auth.Throttle
	// Clock overrides the clock for session and token expiry and the age of the
	// readiness result (tests); nil = time.Now.
	Clock clock.Func
	// BulkFXTimeout overrides DefaultBulkFXTimeout (tests); 0 = default.
	BulkFXTimeout time.Duration
	// TrustedProxies are the reverse proxies (IPs/CIDR ranges) whose
	// X-Real-IP / X-Forwarded-For and X-Forwarded-Proto headers are believed
	// (ParseTrustedProxies). Empty: the client is the TCP peer and only a
	// direct TLS connection counts as HTTPS.
	TrustedProxies []netip.Prefix
	// Commit is the git commit this server was built from, reported by
	// GET /api/readyz; empty means "unknown".
	Commit string

	auth  authState
	ready readyState
}

// errorBody is the JSON shape of every error response.
type errorBody struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
	// Code is a stable machine-readable reason for some errors
	// (version_required, version_conflict, balance_in_use).
	Code string `json:"code,omitempty"`
	// Current is the record as it is now, sent with a 409 version conflict.
	Current any `json:"current,omitempty"`
}

// Router builds the Gin engine with all routes.
func (s *Server) Router() *gin.Engine {
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery(), requestID, s.securityHeaders)
	s.configureProxies(r)
	r.Use(csrfGuard)

	// Every /api route needs a session except the few in publicAPI.
	api := r.Group("/api", s.requireAuth)
	s.registerAuthRoutes(api)
	s.registerTransactionRoutes(api)
	s.registerBalanceRoutes(api)
	s.registerCategoryRoutes(api)
	s.registerReportRoutes(api)
	s.registerUserRoutes(api)
	s.registerTokenRoutes(api)
	api.GET("/exchange-rates", s.getExchangeRate)
	api.GET("/currencies", func(c *gin.Context) {
		cs := money.Currencies()
		c.JSON(http.StatusOK, gin.H{"currencies": cs, "count": len(cs)})
	})
	api.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	api.GET("/readyz", s.getReady)
	api.HEAD("/readyz", s.getReady) // some uptime services only ask for the status
	// API description (pkg/apidoc/openapi.yaml) and Swagger UI at /swagger/.
	api.GET("/openapi.yaml", apidoc.ServeYAML)
	api.GET("/openapi.json", apidoc.ServeJSON)
	apidoc.RegisterUI(r)

	if s.Static != nil {
		s.indexHTML, _ = versionedIndex(s.Static)
		s.registerPageRoutes(r)
		r.StaticFS("/static", http.FS(s.Static))
	}
	// Browsers ask for /favicon.ico on every page; answer 204 (no icon)
	// instead of a 404 JSON error so consoles stay clean.
	r.GET("/favicon.ico", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, errorBody{Error: "not found"})
	})
	return r
}

// index serves the single-page web app (index.html) for every page URL.
func (s *Server) index(c *gin.Context) {
	if s.indexHTML == nil {
		c.String(http.StatusInternalServerError, "index.html missing")
		return
	}
	// Always revalidate the page itself: it names the current asset versions.
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", s.indexHTML)
}

// decodeBody decodes a single JSON value from the request body into dst,
// writing a 400 response and returning false on failure.
func decodeBody(c *gin.Context, dst any, disallowUnknown bool) bool {
	return decodeBodyLimit(c, dst, disallowUnknown, maxBodyBytes)
}

// decodeOptionalBody is decodeBody, refusing unknown fields, for a body that
// may be left out: dst is then untouched.
func decodeOptionalBody(c *gin.Context, dst any) bool {
	body := bufio.NewReader(c.Request.Body)
	if _, err := body.Peek(1); errors.Is(err, io.EOF) {
		return true
	}
	c.Request.Body = io.NopCloser(body)
	return decodeBody(c, dst, true)
}

// decodeBodyLimit is decodeBody with a custom body size limit.
func decodeBodyLimit(c *gin.Context, dst any, disallowUnknown bool, limit int64) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	dec := json.NewDecoder(c.Request.Body)
	if disallowUnknown {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		c.JSON(http.StatusBadRequest, errorBody{Error: describeJSONError(err)})
		return false
	}
	if dec.More() {
		c.JSON(http.StatusBadRequest, errorBody{Error: "request body must contain a single JSON object"})
		return false
	}
	return true
}

func describeJSONError(err error) string {
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	var mbe *http.MaxBytesError
	if errors.Is(err, io.EOF) {
		return "request body is empty; expected a JSON object"
	}
	if errors.As(err, &syn) {
		return fmt.Sprintf("malformed JSON at byte %d", syn.Offset)
	}
	if errors.As(err, &typ) && typ.Field == "" {
		return "request body must be a JSON object"
	}
	if errors.As(err, &typ) {
		return fmt.Sprintf("field %q must be a %s", typ.Field, typ.Type)
	}
	if errors.As(err, &mbe) {
		return fmt.Sprintf("request body too large (max %d bytes)", mbe.Limit)
	}
	if strings.HasPrefix(err.Error(), "json: unknown field ") {
		return "unknown field " + strings.TrimPrefix(err.Error(), "json: unknown field ")
	}
	return "invalid JSON: " + err.Error()
}
