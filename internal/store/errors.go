package store

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// The PostgreSQL error codes the application reacts to.
const (
	// uniqueViolationCode is the code of a violation of a unique constraint or index.
	uniqueViolationCode = "23505"
	// foreignKeyViolationCode is the code of a reference to a row that does not exist.
	foreignKeyViolationCode = "23503"
	// checkViolationCode is the code of a row that a check constraint refuses.
	checkViolationCode = "23514"
	// serializationFailureCode is the code of a transaction that could not go on from the snapshot it reads, because
	// another one changed what it wanted to lock or write.
	serializationFailureCode = "40001"
	// deadlockDetectedCode is the code of a transaction that was ended because it and another waited for each other.
	deadlockDetectedCode = "40P01"
	// undefinedTableCode is the code of a query on a table that does not exist.
	undefinedTableCode = "42P01"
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

// IsCheckViolation reports whether err, or an error it wraps, is a row that the named check constraint refuses.
func IsCheckViolation(err error, constraint string) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)

	return ok && pgErr.Code == checkViolationCode && pgErr.ConstraintName == constraint
}

// IsSchemaMissing reports whether err, or an error it wraps, is a query on a table that does not exist: the
// migrations have not been applied to the database.
func IsSchemaMissing(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)

	return ok && pgErr.Code == undefinedTableCode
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

// ErrUserGone is returned by a transaction that stores something of, or by, a user who no longer exists: the account
// was deleted after the request was let in. Nothing is stored then.
var ErrUserGone = errors.New("store: the user no longer exists")

// referencesUser reports whether the foreign key constraint is one that refers to a user. A test compares the names
// with the schema.
func referencesUser(constraint string) bool {
	switch constraint {
	case "password_credentials_user_id_fkey",
		"one_time_links_user_id_fkey",
		"one_time_links_issued_by_fkey",
		"sessions_user_id_fkey",
		"settings_user_id_fkey",
		"settings_updated_by_fkey",
		"external_identities_user_id_fkey",
		"authenticators_user_id_fkey",
		"recovery_codes_user_id_fkey",
		"started_sign_ins_user_id_fkey",
		"passkeys_user_id_fkey",
		"libraries_owner_id_fkey",
		"libraries_shared_by_fkey",
		"entries_owner_id_fkey",
		"songs_user_id_fkey",
		"search_site_lists_user_id_fkey":
		return true
	default:
		return false
	}
}

// isConflict reports whether err, or an error it wraps, says that PostgreSQL ended a transaction because of another
// one that ran at the same time. The transaction changed nothing, and may well succeed when it is run again.
func isConflict(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)

	return ok && (pgErr.Code == deadlockDetectedCode || pgErr.Code == serializationFailureCode)
}

// withUserGone returns err, as an [ErrUserGone] too when it is a reference to a user who does not exist.
func withUserGone(err error) error {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if ok && pgErr.Code == foreignKeyViolationCode && referencesUser(pgErr.ConstraintName) {
		return fmt.Errorf("%w: %w", ErrUserGone, err)
	}

	return err
}
