package testutil

import (
	"context"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5"
)

// RestrictedRole creates a role that may only read and write the data of the database of databaseURL: SELECT, INSERT,
// UPDATE and DELETE on the tables that exist and USAGE on the sequences. It owns nothing and may not change the schema.
// It returns the URL of the database for that role, and drops the role when the test ends. databaseURL must be that
// of a role that may create roles.
func RestrictedRole(tb testing.TB, databaseURL string) string {
	tb.Helper()

	name := "ts_role_" + randomSuffix(tb)
	password := randomSuffix(tb) + randomSuffix(tb)
	role := pgx.Identifier{name}.Sanitize()

	execOn(tb, databaseURL,
		"CREATE ROLE "+role+" LOGIN PASSWORD '"+password+"'",
		"GRANT USAGE ON SCHEMA public TO "+role,
		"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO "+role,
		"GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO "+role,
	)
	// Registered after the database of the test, so it runs before that is dropped.
	tb.Cleanup(func() { execOn(tb, databaseURL, "DROP OWNED BY "+role, "DROP ROLE "+role) })

	restricted, err := url.Parse(databaseURL)
	if err != nil {
		tb.Fatal("parsing the database URL")
	}

	restricted.User = url.UserPassword(name, password)
	RegisterSecret(tb, password, restricted.String())

	return restricted.String()
}

// execOn runs the statements on a connection of its own to databaseURL.
func execOn(tb testing.TB, databaseURL string, statements ...string) {
	tb.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
	defer cancel()

	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		tb.Fatalf("connecting to the test database: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	for _, statement := range statements {
		if _, err = conn.Exec(ctx, statement); err != nil {
			tb.Fatalf("setting up a restricted role: %v", err)
		}
	}
}
