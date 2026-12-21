package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// An internal error is logged with the ID the client got in X-Request-ID,
// and without the query string. Not parallel: it replaces the default logger.
func TestInternalErrorLogsRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	r := gin.New()
	r.Use(requestID)
	r.GET("/boom", func(c *gin.Context) { internalError(c, errors.New("db gone")) })
	req := httptest.NewRequest(http.MethodGet, "/boom?q=secret", nil)
	req.Header.Set(requestIDHeader, "from-client")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	id := rec.Header().Get(requestIDHeader)
	if rec.Code != http.StatusInternalServerError || id == "" || id == "from-client" {
		t.Fatalf("status %d, request ID %q", rec.Code, id)
	}
	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("log %q: %v", buf.String(), err)
	}
	for k, want := range map[string]string{
		"level": "ERROR", "msg": "internal error", "error": "db gone",
		"request_id": id, "method": "GET", "path": "/boom",
	} {
		if got[k] != want {
			t.Errorf("log %s = %v, want %q", k, got[k], want)
		}
	}
}
