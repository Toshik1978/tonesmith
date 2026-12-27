package store_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file pin the constraints of the settings table (00003_accounts.sql) with plain SQL, so they
// hold whatever the query layer does.

const (
	settingsScopeCheck   = "settings_scope_check"
	settingsOwnerCheck   = "settings_owner_check"
	settingsPayloadCheck = "settings_payload_check"
	settingsKeyIDCheck   = "settings_key_id_check"
	settingsIdentityKey  = "settings_identity_key"
	settingsUserFKey     = "settings_user_id_fkey"
	settingsUpdatedByKey = "settings_updated_by_fkey"
)

// insertSetting inserts one settings row; nil arguments are NULL.
func insertSetting(pool *pgxpool.Pool, scope string, userID *uuid.UUID, key string, value, ciphertext []byte,
	keyID *string,
) error {
	var jsonValue *string

	if value != nil {
		v := string(value)
		jsonValue = &v
	}

	_, err := pool.Exec(context.Background(), `
		INSERT INTO settings (scope, user_id, key, value, ciphertext, key_id, updated_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7)`,
		scope, userID, key, jsonValue, ciphertext, keyID, schemaNow())

	return err //nolint:wrapcheck // compared by constraint
}

func TestSettingsAcceptValidRows(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := insertUser(t, pool, "ada@example.com", schemaNow())
	keyID := "k1"

	for name, insert := range map[string]func() error{
		"instance plain": func() error { return insertSetting(pool, "instance", nil, "site.name", []byte(`"x"`), nil, nil) },
		"instance secret": func() error {
			return insertSetting(pool, "instance", nil, "site.token", nil, []byte("sealed"), &keyID)
		},
		"user plain": func() error { return insertSetting(pool, "user", &userID, "site.name", []byte(`7`), nil, nil) },
		"user secret": func() error {
			return insertSetting(pool, "user", &userID, "site.token", nil, []byte("sealed"), &keyID)
		},
		"json null is a plain value": func() error { return insertSetting(pool, "user", &userID, "site.nothing", []byte(`null`), nil, nil) },
	} {
		if err := insert(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSettingsRejectInvalidRows(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := insertUser(t, pool, "ada@example.com", schemaNow())
	keyID, emptyKeyID := "k1", ""

	tests := map[string]struct {
		insert     func() error
		code       string
		constraint string
	}{
		"unknown scope": {
			func() error { return insertSetting(pool, "team", nil, "a", []byte(`1`), nil, nil) },
			checkViolation, settingsScopeCheck,
		},
		"instance scope with an owner": {
			func() error { return insertSetting(pool, "instance", &userID, "a", []byte(`1`), nil, nil) },
			checkViolation, settingsOwnerCheck,
		},
		"user scope without an owner": {
			func() error { return insertSetting(pool, "user", nil, "a", []byte(`1`), nil, nil) },
			checkViolation, settingsOwnerCheck,
		},
		"owner that does not exist": {
			func() error {
				missing := uuid.NewV7()

				return insertSetting(pool, "user", &missing, "a", []byte(`1`), nil, nil)
			},
			foreignKeyError, settingsUserFKey,
		},
		"neither value nor ciphertext": {
			func() error { return insertSetting(pool, "instance", nil, "a", nil, nil, nil) },
			checkViolation, settingsPayloadCheck,
		},
		"both value and ciphertext": {
			func() error { return insertSetting(pool, "instance", nil, "a", []byte(`1`), []byte("sealed"), &keyID) },
			checkViolation, settingsPayloadCheck,
		},
		"ciphertext without a key ID": {
			func() error { return insertSetting(pool, "instance", nil, "a", nil, []byte("sealed"), nil) },
			checkViolation, settingsKeyIDCheck,
		},
		"key ID on a plain value": {
			func() error { return insertSetting(pool, "instance", nil, "a", []byte(`1`), nil, &keyID) },
			checkViolation, settingsKeyIDCheck,
		},
		"empty key ID": {
			func() error { return insertSetting(pool, "instance", nil, "a", nil, []byte("sealed"), &emptyKeyID) },
			checkViolation, settingsKeyIDCheck,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			requireViolation(t, tc.insert(), tc.code, tc.constraint)
		})
	}
}

func TestSettingsAreUniquePerScopeOwnerAndKey(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ada := insertUser(t, pool, "ada@example.com", schemaNow())
	grace := insertUser(t, pool, "grace@example.com", schemaNow())

	insert := func(scope string, owner *uuid.UUID, key string) error {
		return insertSetting(pool, scope, owner, key, []byte(`1`), nil, nil)
	}

	for _, err := range []error{
		insert("instance", nil, "a"),
		insert("user", &ada, "a"),
		insert("user", &grace, "a"),
		insert("instance", nil, "b"),
	} {
		if err != nil {
			t.Fatalf("a distinct setting was rejected: %v", err)
		}
	}

	// NULL owners must still collide: instance settings have no user_id, and a plain unique constraint would let
	// the same instance key in twice.
	requireViolation(t, insert("instance", nil, "a"), uniqueViolation, settingsIdentityKey)
	requireViolation(t, insert("user", &ada, "a"), uniqueViolation, settingsIdentityKey)
}

func TestSettingsGoWithTheirOwnerAndKeepTheEditor(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	ctx := context.Background()
	owner := insertUser(t, pool, "ada@example.com", schemaNow())
	admin := insertUser(t, pool, "admin@example.com", schemaNow())

	if err := insertSetting(pool, "user", &owner, "a", []byte(`1`), nil, nil); err != nil {
		t.Fatal(err)
	}

	_, err := pool.Exec(ctx, `
		INSERT INTO settings (scope, key, value, updated_at, updated_by) VALUES ('instance', 'a', '1', $1, $2)`,
		schemaNow(), admin)
	if err != nil {
		t.Fatalf("inserting an instance setting with an editor: %v", err)
	}

	missing := uuid.NewV7()
	_, err = pool.Exec(ctx, `
		INSERT INTO settings (scope, key, value, updated_at, updated_by) VALUES ('instance', 'b', '1', $1, $2)`,
		schemaNow(), missing)
	requireViolation(t, err, foreignKeyError, settingsUpdatedByKey)

	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, admin); err != nil {
		t.Fatalf("deleting the editor: %v", err)
	}

	if n := count(t, pool, `SELECT count(*) FROM settings WHERE scope = 'instance' AND updated_by IS NULL`); n != 1 {
		t.Errorf("instance settings with the editor cleared = %d, want 1: the setting stays when its editor goes", n)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, owner); err != nil {
		t.Fatalf("deleting the owner: %v", err)
	}

	if n := count(t, pool, `SELECT count(*) FROM settings WHERE scope = 'user'`); n != 0 {
		t.Errorf("user settings left after their owner was deleted = %d, want 0", n)
	}

	if n := count(t, pool, `SELECT count(*) FROM settings WHERE scope = 'instance'`); n != 1 {
		t.Errorf("instance settings after deleting a user = %d, want 1", n)
	}
}
