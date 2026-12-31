package api

import (
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// requestIDHeader carries the request's ID in every response, so that a
// failed request can be found in the server's log.
const requestIDHeader = "X-Request-ID"

const requestIDKey = "request_id"

// requestID gives every request a new random ID. An ID sent by the client is
// ignored: it could be misleading or repeated.
func requestID(c *gin.Context) {
	id := uuid.NewString()
	c.Set(requestIDKey, id)
	c.Header(requestIDHeader, id)
	c.Next()
}

// requestLogger returns the default logger with the request's attributes.
// The query string is left out: it can hold search words.
func requestLogger(c *gin.Context) *slog.Logger {
	return slog.With(
		slog.String("request_id", c.GetString(requestIDKey)),
		slog.String("method", c.Request.Method),
		slog.String("path", c.Request.URL.Path),
	)
}
