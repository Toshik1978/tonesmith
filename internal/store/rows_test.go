package store_test

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
)

// row is the columns of one row to insert.
type row map[string]any

// with returns a copy of r in which the columns of over are set.
func (r row) with(over row) row {
	out := make(row, len(r)+len(over))

	maps.Copy(out, r)
	maps.Copy(out, over)

	return out
}

// insertRow inserts r into table. The columns of a row are written in sorted order so the statement is stable.
func insertRow(pool *pgxpool.Pool, table string, r row) error {
	columns := make([]string, 0, len(r))

	for column := range r {
		columns = append(columns, column)
	}

	slices.Sort(columns)

	args := make([]any, len(columns))
	placeholders := make([]string, len(columns))

	for i, column := range columns {
		args[i] = r[column]
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}

	_, err := pool.Exec(context.Background(), fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, table,
		strings.Join(columns, ", "), strings.Join(placeholders, ", ")), args...)

	return err //nolint:wrapcheck // compared by constraint
}

// mustInsert inserts r into table and fails the test when that is refused.
func mustInsert(t *testing.T, pool *pgxpool.Pool, table string, r row) {
	t.Helper()

	if err := insertRow(pool, table, r); err != nil {
		t.Fatalf("inserting into %s: %v", table, err)
	}
}

// hashOf is a hash of n bytes made of one byte.
func hashOf(seed byte, n int) []byte { return bytes.Repeat([]byte{seed}, n) }

// violation is a row that a table must refuse, and the constraint that refuses it.
type violation struct {
	set        row
	code       string
	constraint string
}

func check(constraint string, set row) violation { return violation{set, checkViolation, constraint} }

// requireRefused inserts into table, for each case, the row that base makes with the columns of the case. The rows are
// made before the subtests start: base may count positions or make users, and the subtests run in parallel.
func requireRefused(t *testing.T, pool *pgxpool.Pool, table string, base func() row, cases map[string]violation) {
	t.Helper()

	for name, tc := range cases {
		candidate := base().with(tc.set)

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			requireViolation(t, insertRow(pool, table, candidate), tc.code, tc.constraint)
		})
	}
}

// requireAccepted inserts into table, for each case, the row that base makes with the columns of the case.
func requireAccepted(t *testing.T, pool *pgxpool.Pool, table string, base func() row, cases map[string]row) {
	t.Helper()

	for name, set := range cases {
		if err := insertRow(pool, table, base().with(set)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// insertUser stores an active user with the address and returns its id.
func insertUser(t *testing.T, pool *pgxpool.Pool, email string, createdAt time.Time) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	mustInsert(t, pool, "users", row{
		"id": id, "email": email, "display_name": "Test User", "status": "active", "created_at": createdAt,
	})

	return id
}

func requireNoError(t *testing.T, what string, err error) {
	t.Helper()

	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func requireEqual[T comparable](t *testing.T, field string, got, want T) {
	t.Helper()

	if got != want {
		t.Errorf("%s = %v, want %v", field, got, want)
	}
}

// sessionRow is a live session of the user, whose token hash is made of the seed.
func sessionRow(userID uuid.UUID, seed byte) row {
	return row{
		"id": uuid.NewV7(), "token_hash": hashOf(seed, 32), "user_id": userID, "created_at": schemaNow(),
		"authenticated_at": schemaNow(), "last_used_at": schemaNow(),
		"idle_expires_at": schemaNow().Add(time.Hour), "absolute_expires_at": schemaNow().Add(24 * time.Hour),
	}
}

// storedSession stores a session of the user and returns its id.
func storedSession(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, seed byte) uuid.UUID {
	t.Helper()

	session := sessionRow(userID, seed)
	mustInsert(t, pool, "sessions", session)

	id, ok := session["id"].(uuid.UUID)
	requireEqual(t, "the session row has an id", ok, true)

	return id
}

// newUser stores a user with an address of its own.
func newUser(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()

	return insertUser(t, pool, uuid.NewV7().String()+"@example.com", schemaNow())
}
