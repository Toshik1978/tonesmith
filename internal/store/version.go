package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/pressly/goose/v3"
)

// minServerMajor is the oldest major version of PostgreSQL that the service supports. The tests run on the version of
// compose.dev.yaml.
const minServerMajor = 17

// versionsPerMajor is how server_version_num counts: 170004 is version 17.4.
const versionsPerMajor = 10000

// ErrServerTooOld says that the PostgreSQL server is older than the service needs.
var ErrServerTooOld = errors.New("the PostgreSQL server is too old")

// ErrSchemaTooNew says that a newer version of the service has migrated the database.
var ErrSchemaTooNew = errors.New("a newer version of ToneSmith has migrated the database")

// checkServerVersion returns ErrServerTooOld when version, the server_version_num of a server, is older than the
// service needs.
func checkServerVersion(version string) error {
	number, err := strconv.Atoi(version)
	if err != nil {
		return fmt.Errorf("reading the version of the database server: %w", err)
	}

	if major := number / versionsPerMajor; major < minServerMajor {
		return fmt.Errorf("%w: it is PostgreSQL %d.%d, and ToneSmith needs PostgreSQL %d or newer",
			ErrServerTooOld, major, number%versionsPerMajor, minServerMajor)
	}

	return nil
}

func requireServerVersion(ctx context.Context, db *sql.DB) error {
	var version string
	if err := db.QueryRowContext(ctx, "SHOW server_version_num").Scan(&version); err != nil {
		return fmt.Errorf("asking for the version of the database server: %w", err)
	}

	return checkServerVersion(version)
}

// requireKnownSchema returns ErrSchemaTooNew when the database has a migration that is newer than all of provider.
func requireKnownSchema(ctx context.Context, provider *goose.Provider) error {
	current, known, err := provider.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("reading the version of the schema: %w", err)
	}

	if current > known {
		return fmt.Errorf("%w: its schema is at migration %d, and this version knows none after migration %d; "+
			"run the newer version, or restore the backup taken before the upgrade", ErrSchemaTooNew, current, known)
	}

	return nil
}
