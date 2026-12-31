package user

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/validate"
)

// Input is the payload for POST /api/users and PUT /api/users/:uid (and the
// merge target for PATCH). Read-only fields (uid, status, timestamps,
// has_password, email_verified_at) are accepted so a GET response can be sent
// back, but they are ignored. password/password_hash are not accepted at all.
type Input struct {
	Username    *string         `json:"username"`
	Email       *string         `json:"email"`
	DisplayName string          `json:"display_name"`
	Preferences json.RawMessage `json:"preferences"`

	IgnoredUID             string  `json:"uid,omitempty"`
	IgnoredStatus          string  `json:"status,omitempty"`
	IgnoredHasPassword     *bool   `json:"has_password,omitempty"`
	IgnoredEmailVerifiedAt *string `json:"email_verified_at,omitempty"`
	IgnoredPasswordUpdated *string `json:"password_updated_at,omitempty"`
	IgnoredLastLoginAt     *string `json:"last_login_at,omitempty"`
	IgnoredCreatedAt       *string `json:"created_at,omitempty"`
	IgnoredUpdatedAt       *string `json:"updated_at,omitempty"`
}

// Validate checks the input and returns a normalized User (no IDs/times;
// Status active). Username/email "" or null are stored as NULL.
func (in Input) Validate() (User, error) {
	fieldsErr := validate.Fields{}
	var u User

	fieldsErr.AddErr(FieldDisplayName, u.SetDisplayName(in.DisplayName))
	fieldsErr.AddErr(FieldUsername, u.SetUsername(in.Username))
	fieldsErr.AddErr(FieldEmail, u.SetEmail(in.Email))

	// Preference problems are reported as "preferences.<name>" (or
	// "preferences" for the shape of the value).
	if err := fieldsErr.Merge(FieldPreferences, u.SetPreferences(in.Preferences)); err != nil {
		return User{}, err
	}

	u.SetStatus(StatusActive)

	if err := fieldsErr.Err(); err != nil {
		return User{}, err
	}
	return u, nil
}

// Input returns the editable fields of a stored user, for PATCH merging.
func (u User) Input() Input {
	return Input{Username: u.Username, Email: u.Email, DisplayName: u.DisplayName, Preferences: json.RawMessage(u.Preferences.StoredJSON())}
}

var patchFields = map[string]bool{FieldUsername: true, FieldEmail: true, FieldDisplayName: true, FieldPreferences: true}

// readOnly fields may appear in a PATCH (round-tripping a GET response) and
// are ignored.
var readOnly = []string{"uid", "status", "has_password", "email_verified_at", "password_updated_at", "last_login_at", "created_at", "updated_at"}

// ApplyPatch overlays the fields present in patch onto in:
//   - "username"/"email": a string sets it, null or "" removes it
//   - "display_name": string; null is a validation error
//   - "preferences": REPLACES the whole object (no deep merge); null resets to {}
//
// Unknown fields (including password / password_hash) are a request error.
func (in *Input) ApplyPatch(patch map[string]json.RawMessage) error {
	for _, k := range readOnly {
		delete(patch, k)
	}
	if err := checkPatchKeys(patch); err != nil {
		return err
	}
	if err := in.patchDisplayName(patch); err != nil {
		return err
	}
	if err := patchOptionalString(patch, FieldUsername, &in.Username); err != nil {
		return err
	}
	if err := patchOptionalString(patch, FieldEmail, &in.Email); err != nil {
		return err
	}
	if raw, ok := patch[FieldPreferences]; ok {
		in.Preferences = raw
	}
	return nil
}

// checkPatchKeys checks that patch has at least one field and only fields
// that can be edited.
func checkPatchKeys(patch map[string]json.RawMessage) error {
	if len(patch) == 0 {
		return &validate.RequestError{Msg: "patch must contain at least one of: display_name, username, email, preferences"}
	}
	var unknown []string
	for k := range patch {
		if !patchFields[k] {
			unknown = append(unknown, fmt.Sprintf("%q", k))
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return &validate.RequestError{Msg: "unknown field " + strings.Join(unknown, ", ")}
	}
	return nil
}

// patchDisplayName sets in.DisplayName from patch, if present.
func (in *Input) patchDisplayName(patch map[string]json.RawMessage) error {
	raw, ok := patch[FieldDisplayName]
	if !ok {
		return nil
	}
	if isNull(raw) {
		return validate.NewFieldError(FieldDisplayName, "cannot be null")
	}
	if err := json.Unmarshal(raw, &in.DisplayName); err != nil {
		return &validate.RequestError{Msg: fmt.Sprintf("field %q must be a string", FieldDisplayName)}
	}
	return nil
}

// patchOptionalString sets *dst from the named field of patch, if present;
// null clears it.
func patchOptionalString(patch map[string]json.RawMessage, name string, dst **string) error {
	raw, ok := patch[name]
	if !ok {
		return nil
	}
	if isNull(raw) {
		*dst = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return &validate.RequestError{Msg: fmt.Sprintf("field %q must be a string or null", name)}
	}
	*dst = &s
	return nil
}

// isNull reports whether raw is JSON null.
func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
