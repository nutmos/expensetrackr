package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// Postgres error codes (SQLSTATE) the store reacts to.
const (
	pgUniqueViolation     = "23505"
	pgForeignKeyViolation = "23503"
	pgInvalidText         = "22P02" // e.g. a malformed uuid
	pgDeadlockDetected    = "40P01" // Postgres aborted this transaction to break a deadlock
)

// pgError returns the Postgres error inside err, if any.
func pgError(err error) (*pgconn.PgError, bool) {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe, true
	}
	return nil, false
}

// isUniqueViolation reports whether err violates the unique constraint or
// index named constraint (any unique one if constraint is "").
func isUniqueViolation(err error, constraint string) bool {
	pe, ok := pgError(err)
	return ok && pe.Code == pgUniqueViolation && (constraint == "" || pe.ConstraintName == constraint)
}

// isForeignKeyViolation reports whether err violates a foreign key.
func isForeignKeyViolation(err error) bool {
	pe, ok := pgError(err)
	return ok && pe.Code == pgForeignKeyViolation
}

// isDeadlock reports whether Postgres aborted the transaction to break a
// deadlock. Nothing was written, so it can run again.
func isDeadlock(err error) bool {
	pe, ok := pgError(err)
	return ok && pe.Code == pgDeadlockDetected
}

// isInvalidText reports a value Postgres could not parse for its column
// type, such as a uid that is not a UUID.
func isInvalidText(err error) bool {
	pe, ok := pgError(err)
	return ok && pe.Code == pgInvalidText
}
