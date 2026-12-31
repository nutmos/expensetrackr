package api

// GET /api/readyz: can the server use its database, and which commit is it?
// A deploy and an uptime check ask it through the public address.
// GET /api/healthz stays the plain "the process is up" answer that the
// container's health check uses.

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// readyTimeout bounds one database check, waiting for a free connection
	// included.
	readyTimeout = 2 * time.Second
	// readyTTL is how long a result is reused. The route is public, so however
	// often it is asked it runs one check at a time, about one per readyTTL.
	readyTTL = time.Second
	// unknownCommit is reported by a build that doesn't say its commit.
	unknownCommit = "unknown"
)

// readyState is the last database check; mu is held while one runs, so that
// requests arriving meanwhile wait for its result instead of starting their own.
type readyState struct {
	mu   sync.Mutex
	at   time.Time // when the last check ended
	isUp bool
}

// readiness is the body of GET /api/readyz. It never carries the database's
// error, which can name hosts and users; that goes to the log.
type readiness struct {
	Status string `json:"status"` // "ok" or "unavailable"
	Commit string `json:"commit"`
	Error  string `json:"error,omitempty"`
}

func (s *Server) getReady(c *gin.Context) {
	// A cached answer would hide an outage, or show the previous commit.
	c.Header("Cache-Control", "no-store")
	commit := s.Commit
	if commit == "" {
		commit = unknownCommit
	}
	if !s.databaseUp(c) {
		c.JSON(http.StatusServiceUnavailable, readiness{Status: "unavailable", Commit: commit, Error: "database unavailable"})
		return
	}
	c.JSON(http.StatusOK, readiness{Status: "ok", Commit: commit})
}

// databaseUp returns the last check's result if it is younger than readyTTL,
// and otherwise checks again.
func (s *Server) databaseUp(c *gin.Context) bool {
	r := &s.ready
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.at.IsZero() && s.Clock.Now().Sub(r.at) < readyTTL {
		return r.isUp
	}
	// The result is shared, so a caller that hangs up must not fail the check.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), readyTimeout)
	defer cancel()
	err := s.Store.Ping(ctx)
	if err != nil {
		requestLogger(c).Error("readiness check failed", slog.Any("error", err))
	}
	r.at, r.isUp = s.Clock.Now(), err == nil
	return r.isUp
}
