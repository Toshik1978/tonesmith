package testutil

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// SetPasswordSignIn stores on as the instance setting auth.password_sign_in in pool. It goes around the settings
// service: no guard judges the change, so no identity provider is needed, and no security event records it.
func SetPasswordSignIn(tb testing.TB, pool *pgxpool.Pool, on bool) {
	tb.Helper()

	_, err := pool.Exec(context.Background(), `
		INSERT INTO settings (scope, key, value, updated_at)
		VALUES ('instance', 'auth.password_sign_in', to_jsonb($1::boolean), now())
		ON CONFLICT (scope, coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid), key)
		DO UPDATE SET value = excluded.value`, on)
	if err != nil {
		tb.Fatalf("setting password sign-in to %t: %v", on, err)
	}
}

// TurnPasswordSignInOffUnder runs action while password sign-in is being turned off: a transaction of its own locks
// every user, as the change of the setting does, and stores the setting off, and commits once action waits for it.
// action has so read password sign-in as on before, and must read it again under its lock. It returns action's error.
func TurnPasswordSignInOffUnder(tb testing.TB, pool *pgxpool.Pool, action func() error) error {
	tb.Helper()

	ctx := context.Background()

	holder, err := pool.Begin(ctx)
	if err != nil {
		tb.Fatalf("Begin: %v", err)
	}

	tb.Cleanup(func() { _ = holder.Rollback(ctx) })

	for _, statement := range []string{
		"SELECT id FROM users ORDER BY id FOR NO KEY UPDATE",
		`INSERT INTO settings (scope, key, value, updated_at)
		VALUES ('instance', 'auth.password_sign_in', 'false', now())
		ON CONFLICT (scope, coalesce(user_id, '00000000-0000-0000-0000-000000000000'::uuid), key)
		DO UPDATE SET value = excluded.value`,
	} {
		if _, err = holder.Exec(ctx, statement); err != nil {
			tb.Fatalf("turning password sign-in off: %v", err)
		}
	}

	done := make(chan error, 1)

	go func() { done <- action() }()

	AwaitLockWaiters(tb, pool, 1)

	if err = holder.Commit(ctx); err != nil {
		tb.Fatalf("committing: %v", err)
	}

	return <-done
}
