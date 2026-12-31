package user

// Field names of Input, UserPreferences and Identity as clients send them,
// used as the keys of validation errors and of a PATCH body. Keep them equal
// to the structs' json tags, which cannot refer to constants.
const (
	// Input.
	FieldDisplayName = "display_name"
	FieldUsername    = "username"
	FieldEmail       = "email"
	FieldPreferences = "preferences"

	// UserPreferences.
	FieldBaseCurrency = "base_currency"
	FieldCurrencies   = "currencies"

	// Identity.
	FieldProvider        = "provider"
	FieldProviderSubject = "provider_subject"
)
