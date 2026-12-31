// Package validate holds the error types shared by the domain packages and
// mapped to HTTP status codes by the API layer.
package validate

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// ValidationError maps field names to human-readable problems (HTTP 422).
type ValidationError struct {
	Fields map[string]string `json:"fields"`
}

func (e *ValidationError) Error() string {
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+" "+e.Fields[k])
	}
	return "validation failed: " + strings.Join(parts, "; ")
}

// RequestError is a client error in the shape of the request itself (unknown
// field, wrong JSON type, empty patch). It maps to HTTP 400.
type RequestError struct{ Msg string }

func (e *RequestError) Error() string { return e.Msg }

// NewFieldError returns a *ValidationError with one problem, msg, for field.
// To report several problems at once, collect them in Fields instead.
func NewFieldError(field, msg string) error {
	return &ValidationError{Fields: map[string]string{field: msg}}
}

// Fields collects field messages while input is checked, so every problem
// is reported at once. Use Err to finish.
type Fields map[string]string

// Add records msg for field. An empty msg means the field is valid and is
// ignored, so a check that returns "" on success can be passed directly.
func (f Fields) Add(field, msg string) {
	if msg != "" {
		f[field] = msg
	}
}

// AddErr records err's message for field. A nil err means the field is
// valid and is ignored, so a setter's result can be passed directly.
func (f Fields) AddErr(field string, err error) {
	if err != nil {
		f[field] = err.Error()
	}
}

// Has reports whether field already has a problem.
func (f Fields) Has(field string) bool {
	_, ok := f[field]
	return ok
}

// Merge copies the fields of a *ValidationError err into f, each under
// prefix + "." + its name (a field named prefix itself, or every field when
// prefix is "", keeps its name). It returns nil when err is nil or merged,
// and err unchanged when it is another kind of error.
func (f Fields) Merge(prefix string, err error) error {
	if err == nil {
		return nil
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		return err
	}
	for k, v := range ve.Fields {
		if prefix != "" && k != prefix {
			k = prefix + "." + k
		}
		f[k] = v
	}
	return nil
}

// Err is a *ValidationError with the collected fields, or nil if there are
// none.
func (f Fields) Err() error {
	if len(f) == 0 {
		return nil
	}
	return &ValidationError{Fields: f}
}

// Shared limits on free-text fields, in characters (runes).
const (
	MaxNameLen        = 100
	MaxDescriptionLen = 1000
)

// ErrBadText is the field message for text the database cannot store.
const ErrBadText = "must be valid UTF-8 without NUL characters"

// BadText is ErrBadText when s is not valid UTF-8 or has a NUL character,
// else "". Postgres refuses both, so free text must be checked before it is
// stored or searched for.
func BadText(s string) string {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return ErrBadText
	}
	return ""
}

// Text trims s and checks it: when required it may not be empty, and it must
// pass TooLong. It returns the trimmed value and a field message, "" when
// valid.
func Text(s string, required bool, max int) (string, string) {
	s = strings.TrimSpace(s)
	if required && s == "" {
		return s, "is required"
	}
	return s, TooLong(s, max)
}

// TooLong is the field message for s when it has more than max characters
// (runes, not bytes) or is not storable text (BadText), else "".
func TooLong(s string, max int) string {
	if msg := BadText(s); msg != "" {
		return msg
	}
	if utf8.RuneCountInString(s) > max {
		return fmt.Sprintf("must be at most %d characters", max)
	}
	return ""
}
