package common_type

import (
	"strconv"
	"strings"
)

// Records with optimistic locking (balances, transactions) carry their
// version as an HTTP entity tag: version 3 is the ETag "3" (with the quotes).
// The API server writes and reads it with these, and the API client (pkg/mcp)
// sends it back in If-Match, so both sides share one format.

// FormatETag returns the entity tag for a record version: "3" for 3.
func FormatETag(version int64) string {
	return strconv.Quote(strconv.FormatInt(version, 10))
}

// ParseETag accepts a single entity tag holding a positive version number,
// strong ("3") or weak (W/"3"), with surrounding spaces ignored. ok is false
// for anything else, including lists and "*".
func ParseETag(s string) (version int64, ok bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "W/")
	if len(s) < 3 || s[0] != '"' || s[len(s)-1] != '"' {
		return 0, false
	}
	v, err := strconv.ParseInt(s[1:len(s)-1], 10, 64)
	if err != nil || v < 1 {
		return 0, false
	}
	return v, true
}
