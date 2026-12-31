package user

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nutmos/expensetrackr/pkg/money"
	"github.com/nutmos/expensetrackr/pkg/validate"
)

// DefaultBaseCurrency is the base currency of a user who has not chosen one
// and has no balance yet. The first balance a user adds sets their base
// currency to its own (store.CreateBalance, issue #277), so this applies
// only until then.
const DefaultBaseCurrency = "USD"

// UserPreferences are a user's settings, stored as one JSON object in
// users.preferences. Add new keys as fields with a json tag (and, if they
// need one, a default in WithDefaults); old rows simply lack the key.
//
// Reading from the database is tolerant: unknown keys (e.g. written by a
// newer or older version) are ignored and missing keys get their defaults.
// API input is strict: unknown keys are rejected so typos surface.
type UserPreferences struct {
	// BaseCurrency is an ISO 4217 code from money.Currencies (the list served
	// by /api/currencies). Empty means "not set" (DefaultBaseCurrency).
	BaseCurrency string `json:"base_currency,omitempty"`
	// Currencies are the currencies the user works with (ISO 4217 codes,
	// alphabetical, no duplicates). The web page offers only these and the
	// base currency in its currency pickers; empty means every currency.
	// The API itself still accepts any supported currency.
	Currencies []string `json:"currencies,omitempty"`
}

// MaxCurrencies is the most codes the currencies preference may hold.
const MaxCurrencies = 50

// WithDefaults returns p with unset keys filled in. API responses use it so
// clients always see the effective value.
func (p UserPreferences) WithDefaults() UserPreferences {
	if p.BaseCurrency == "" {
		p.BaseCurrency = DefaultBaseCurrency
	}
	return p
}

// Normalize upper-cases and trims codes, sorts and de-duplicates the
// currencies list, and checks every key. Field errors are keyed by
// preference name (e.g. "base_currency").
func (p UserPreferences) Normalize() (UserPreferences, error) {
	fieldsErr := validate.Fields{}
	fieldsErr.AddErr(FieldBaseCurrency, p.normalizeBaseCurrency())
	fieldsErr.AddErr(FieldCurrencies, p.normalizeCurrencies())
	if err := fieldsErr.Err(); err != nil {
		return UserPreferences{}, err
	}
	return p, nil
}

// normalizeBaseCurrency normalizes and checks p.BaseCurrency. Blank is
// valid: it means "not set".
func (p *UserPreferences) normalizeBaseCurrency() error {
	base, _, msg := money.ParseCurrency(p.BaseCurrency)
	p.BaseCurrency = base
	if base != "" && msg != "" {
		return errors.New(msg)
	}
	return nil
}

// normalizeCurrencies normalizes, sorts and de-duplicates p.Currencies and
// checks every code. An empty list becomes nil.
func (p *UserPreferences) normalizeCurrencies() error {
	if len(p.Currencies) == 0 {
		p.Currencies = nil
		return nil
	}
	var invalid error
	codes := make([]string, 0, len(p.Currencies))
	for _, c := range p.Currencies {
		code, _, msg := money.ParseCurrency(c)
		if msg != "" {
			invalid = errors.New(msg)
			break
		}
		codes = append(codes, code)
	}
	slices.Sort(codes)
	codes = slices.Compact(codes)
	if len(codes) > MaxCurrencies {
		return fmt.Errorf("must list at most %d currencies", MaxCurrencies)
	}
	p.Currencies = codes
	return invalid
}

// ParseStoredPreferences decodes the stored column. Unknown keys are
// ignored; an empty value is treated as {}.
func ParseStoredPreferences(raw []byte) (UserPreferences, error) {
	var p UserPreferences
	if len(bytes.TrimSpace(raw)) == 0 {
		return p, nil
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return UserPreferences{}, fmt.Errorf("decode preferences: %w", err)
	}
	return p, nil
}

// DecodePreferences parses API input strictly: absent or null means {} (all
// defaults), anything else must be a JSON object with only known keys.
// Returns a ValidationError (keyed "preferences" for shape problems, or by
// preference name) on bad input.
func DecodePreferences(raw json.RawMessage) (UserPreferences, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return UserPreferences{}, nil
	}
	if len(trimmed) > MaxPreferencesSize {
		return UserPreferences{}, shapeErr(fmt.Sprintf("must be at most %d bytes", MaxPreferencesSize))
	}
	if trimmed[0] != '{' {
		return UserPreferences{}, shapeErr("must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var p UserPreferences
	if err := dec.Decode(&p); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) && te.Field != "" {
			return UserPreferences{}, validate.NewFieldError(te.Field, "has the wrong type")
		}
		return UserPreferences{}, shapeErr("must be a JSON object with only known keys (" + strings.TrimPrefix(err.Error(), "json: ") + ")")
	}
	return p.Normalize()
}

func shapeErr(msg string) error {
	return validate.NewFieldError(FieldPreferences, msg)
}

// storedPreferences has Preferences' fields without its MarshalJSON, so the
// column keeps only what the user set (defaults can change later).
type storedPreferences UserPreferences

// MarshalJSON writes the effective preferences (defaults filled in), which is
// what API clients see: every key, currencies as [] when none are chosen.
func (p UserPreferences) MarshalJSON() ([]byte, error) {
	p = p.WithDefaults()
	curs := p.Currencies
	if curs == nil {
		curs = []string{}
	}
	return json.Marshal(struct {
		BaseCurrency string   `json:"base_currency"`
		Currencies   []string `json:"currencies"`
	}{p.BaseCurrency, curs})
}

// StoredJSON is the value written to users.preferences: a JSON object with
// only the keys the user set ("{}" if none).
func (p UserPreferences) StoredJSON() string {
	b, _ := json.Marshal(storedPreferences(p)) // strings only: cannot fail
	return string(b)
}
