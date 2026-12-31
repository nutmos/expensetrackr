// Package transaction holds the domain model and input validation.
//
// types.go has the stored record and the client's input, type_rules.go what
// each transaction type allows, and validate.go the order in which an input is
// checked. Every other file is one topic: its types, rules and checks.
package transaction

import (
	"errors"
	"strings"
	"time"

	"github.com/nutmos/expensetrackr/pkg/money"
)

// ParseTimestamp parses a strict RFC 3339 / ISO 8601 date-time that carries an
// explicit UTC offset ("Z" or "+08:00"). Values without an offset are rejected.
func ParseTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("is required")
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, errors.New("must be an RFC 3339 / ISO 8601 date-time with a timezone offset, e.g. 2026-10-06T21:06:00+08:00")
	}
	return t, nil
}

// SetCurrency sets e.Currency to raw, trimmed and upper-cased, when it is a
// known ISO 4217 code. Otherwise it returns the currency field's problem and
// leaves e unchanged.
func (e *Transaction) SetCurrency(raw string) error {
	cur, _, msg := money.ParseCurrency(raw)
	if msg != "" {
		return errors.New(msg)
	}

	e.Currency = cur
	return nil
}

// SetType sets e.Type from the request's type string. When fixedType is
// non-empty (an endpoint that only creates one kind of transaction), it is
// used as is and inType is ignored. Otherwise inType is parsed; the
// system-only balance_adjustment and beginning_balance types and unknown
// types are rejected. The bool reports whether the type was accepted, and is
// false whenever the returned error is non-nil.
func (e *Transaction) SetType(inType string, fixedType Type) (bool, error) {
	tt, okType := ParseType(inType)
	if fixedType != "" {
		e.Type = fixedType
		return true, nil
	}
	e.Type = tt
	switch normalizeType(inType) {
	case BalanceAdjustment:
		return false, errors.New(ErrAdjustmentType)
	case BeginningBalance:
		return false, errors.New(ErrBeginningBalanceType)
	}
	if !okType {
		return false, errors.New("must be one of: expense, income, transfer, asset_purchase, return_on_investment, asset_sale, repay_debt")
	}
	return true, nil
}
