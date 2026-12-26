package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// The PostgreSQL error codes the application reacts to.
const (
	// uniqueViolationCode is the code of a violation of a unique constraint or index.
	uniqueViolationCode = "23505"
	// foreignKeyViolationCode is the code of a reference to a row that does not exist.
	foreignKeyViolationCode = "23503"
	// serializationFailureCode is the code of a transaction that could not go on from the snapshot it reads, because
	// another one changed what it wanted to lock or write.
	serializationFailureCode = "40001"
	// deadlockDetectedCode is the code of a transaction that was ended because it and another waited for each other.
	deadlockDetectedCode = "40P01"
)

// IsUniqueViolation reports whether err, or an error it wraps, is a violation of the named unique constraint or
// unique index.
func IsUniqueViolation(err error, constraint string) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)

	return ok && pgErr.Code == uniqueViolationCode && pgErr.ConstraintName == constraint
}

// IsForeignKeyViolation reports whether err, or an error it wraps, is a reference by the named foreign key constraint
// to a row that does not exist.
func IsForeignKeyViolation(err error, constraint string) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)

	return ok && pgErr.Code == foreignKeyViolationCode && pgErr.ConstraintName == constraint
}

// SQLState returns the code with which PostgreSQL names the kind of err, or of an error it wraps, or an empty string
// when err is not of PostgreSQL. Unlike the text of the error it never holds a value of a row, so it may always be
// logged.
func SQLState(err error) string {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code
	}

	return ""
}

// isConflict reports whether err, or an error it wraps, says that PostgreSQL ended a transaction because of another
// one that ran at the same time. The transaction changed nothing, and may well succeed when it is run again.
func isConflict(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)

	return ok && (pgErr.Code == deadlockDetectedCode || pgErr.Code == serializationFailureCode)
}
