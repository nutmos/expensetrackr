package user

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/validate"
)

// SSO identities, for future Sign in with Apple / Google.

// Provider is an SSO identity provider.
type Provider string

const (
	ProviderApple  Provider = "apple"
	ProviderGoogle Provider = "google"
)

// Providers are the accepted providers. The database only checks the format
// (lowercase, non-empty) so adding one later needs no migration.
var Providers = []Provider{ProviderApple, ProviderGoogle}

// Valid reports whether p is an accepted provider.
func (p Provider) Valid() bool {
	return slices.Contains(Providers, p)
}

// Identity links a user to an external account: (provider, subject) is the
// provider's stable user id (the OIDC "sub" claim), unique per provider.
type Identity struct {
	ID              int64    `json:"-"`
	UID             string   `json:"uid"`
	UserUID         string   `json:"user_uid"`
	Provider        Provider `json:"provider"`
	ProviderSubject string   `json:"provider_subject"`
	Email           *string  `json:"email"` // as reported by the provider (may be a relay address)
	CreatedAt       string   `json:"created_at"`
	LastUsedAt      *string  `json:"last_used_at"`
}

// MaxSubjectLen bounds provider_subject (Apple/Google subjects are well under).
const MaxSubjectLen = 255

// Validate checks an identity before it is stored (used by the store and,
// later, by the SSO callback).
func (id Identity) Validate() error {
	fieldsErr := validate.Fields{}
	if !id.Provider.Valid() {
		fieldsErr.Add(FieldProvider, "must be one of: apple, google")
	}
	sub := strings.TrimSpace(id.ProviderSubject)
	if sub == "" {
		fieldsErr.Add(FieldProviderSubject, "is required")
	} else if len(sub) > MaxSubjectLen {
		fieldsErr.Add(FieldProviderSubject, fmt.Sprintf("must be at most %d characters", MaxSubjectLen))
	}
	return fieldsErr.Err()
}
