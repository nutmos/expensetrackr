// Package common_type holds small value types shared by the domain packages.
package common_type

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const uidLen = 36 // canonical UUID form

// UID is the public identifier of a record: a UUID in canonical lowercase
// form, e.g. "a1b2c3d4-e5f6-4789-a012-3456789abcde". The zero value means
// "none".
type UID string

// NewUID returns a new UUID v7 in canonical lowercase form. A v7 UUID starts
// with a millisecond Unix timestamp, so uids sort roughly by creation time
// and new rows land near each other in the uid indexes (v4 scattered them).
func NewUID() (UID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate uid: %w", err)
	}
	return UID(id.String()), nil
}

// NormalizeUID trims and lower-cases a uid as sent by a client. It does not
// check the shape; see Valid.
func NormalizeUID(s string) UID { return UID(strings.ToLower(strings.TrimSpace(s))) }

// ErrInvalidUID is ParseUID's error. Its text is a field message: prefix it
// with the field name ("uid must be a UUID ...").
var ErrInvalidUID = errors.New("must be a UUID (xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx)")

// ParseUID normalizes s (NormalizeUID) and checks it is a canonical UUID
// (Valid). It returns ErrInvalidUID if not, including for "".
func ParseUID(s string) (UID, error) {
	u := NormalizeUID(s)
	if !u.Valid() {
		return "", ErrInvalidUID
	}
	return u, nil
}

// Valid reports whether u has the canonical UUID shape (version digit not
// checked here; the store is the source of truth). The length check limits it
// to the canonical form: uuid.Validate alone also accepts the urn:uuid:,
// braced and dash-less forms.
func (u UID) Valid() bool {
	return len(u) == uidLen && uuid.Validate(string(u)) == nil
}

// Matches reports whether u and s name the same record (case-insensitive).
func (u UID) Matches(s string) bool { return strings.EqualFold(string(u), s) }

func (u UID) String() string { return string(u) }
