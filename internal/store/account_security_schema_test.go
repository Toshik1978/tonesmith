package store_test

import (
	"context"
	"fmt"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file pin the constraints and cascades of the tables of the authenticator, the recovery codes, the
// started sign-ins and the passkeys (00003_accounts.sql) with plain SQL, so they hold whatever the query layer
// does.

func authenticatorRow(userID uuid.UUID) row {
	return row{"user_id": userID, "created_at": schemaNow()}
}

func recoveryCodeRow(userID uuid.UUID, seed byte) row {
	return row{"user_id": userID, "code_hash": hashOf(seed, 32)}
}

func startedSignInRow(userID uuid.UUID, seed byte) row {
	return row{"id": uuid.NewV7(), "token_hash": hashOf(seed, 32), "user_id": userID, "expires_at": schemaNow()}
}

func passkeyRow(userID uuid.UUID, seed byte) row {
	return row{
		"id": uuid.NewV7(), "user_id": userID, "credential_id": hashOf(seed, 16), "credential": "{}",
		"name": "Laptop", "created_at": schemaNow(),
	}
}

// ceremonyRow is the ceremony of a sign-in, which has no session.
func ceremonyRow() row {
	return row{"id": uuid.NewV7(), "intent": "sign_in", "data": "{}", "expires_at": schemaNow()}
}

// Deleting a user deletes their authenticator, codes, started sign-ins and passkeys, and nothing of another user.
func TestDeletingAUserEmptiesTheAccountSecurity(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	gone, kept := newUser(t, pool), newUser(t, pool)

	for i, userID := range []uuid.UUID{gone, kept} {
		seed := byte(i*10 + 1)

		mustInsert(t, pool, "authenticators", authenticatorRow(userID))

		for j := range byte(2) {
			mustInsert(t, pool, "recovery_codes", recoveryCodeRow(userID, seed+j))
			mustInsert(t, pool, "passkeys", passkeyRow(userID, seed+j))
		}

		mustInsert(t, pool, "started_sign_ins", startedSignInRow(userID, seed))
	}

	_, err := pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, gone)
	requireNoError(t, "deleting the user", err)

	for table, want := range map[string]int{
		"authenticators": 1, "recovery_codes": 2, "started_sign_ins": 1, "passkeys": 2,
	} {
		query := fmt.Sprintf(`SELECT count(*) FROM %s WHERE user_id = $1`, table)

		requireEqual(t, table+" of the deleted user", count(t, pool, query, gone), 0)
		requireEqual(t, table+" of another user", count(t, pool, query, kept), want)
	}
}

// An authenticator waits for its first code, so it has no confirmation and no step; a user has at most one.
func TestAuthenticatorsAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	taken := newUser(t, pool)

	mustInsert(t, pool, "authenticators", authenticatorRow(taken))

	fresh := func() row { return authenticatorRow(newUser(t, pool)) }

	requireAccepted(t, pool, "authenticators", fresh, map[string]row{
		"one that waits":     {},
		"a confirmed one":    {"confirmed_at": schemaNow(), "last_step": int64(59000000)},
		"a step before zero": {"confirmed_at": schemaNow(), "last_step": int64(0)},
	})
	requireRefused(t, pool, "authenticators", fresh, map[string]violation{
		"a second one of a user": {row{"user_id": taken}, uniqueViolation, "authenticators_pkey"},
		"user that is not there": {row{"user_id": uuid.NewV7()}, foreignKeyError, "authenticators_user_id_fkey"},
	})
}

// A recovery code is kept as a hash of 32 bytes, and a user has each code once.
func TestRecoveryCodesAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	stored := recoveryCodeRow(userID, 1)

	mustInsert(t, pool, "recovery_codes", stored)

	seed := byte(1)
	fresh := func() row { seed++; return recoveryCodeRow(userID, seed) }

	requireAccepted(t, pool, "recovery_codes", fresh, map[string]row{
		"a code of 32 bytes":  {},
		"a code that is used": {"used_at": schemaNow()},
	})
	requireRefused(t, pool, "recovery_codes", fresh, map[string]violation{
		"a hash of 31 bytes": check("recovery_codes_code_hash_check", row{"code_hash": hashOf(9, 31)}),
		"a hash of 33 bytes": check("recovery_codes_code_hash_check", row{"code_hash": hashOf(9, 33)}),
		"a code of the user": {row{"code_hash": stored["code_hash"]}, uniqueViolation, "recovery_codes_pkey"},
		"user that is not there": {
			row{"user_id": uuid.NewV7()}, foreignKeyError, "recovery_codes_user_id_fkey",
		},
	})

	// The same code of another user is another code.
	mustInsert(t, pool, "recovery_codes", recoveryCodeRow(newUser(t, pool), 1))
}

// A started sign-in is found by the hash of its token, 32 bytes, and no two are alike.
func TestStartedSignInsAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	stored := startedSignInRow(userID, 1)

	mustInsert(t, pool, "started_sign_ins", stored)

	seed := byte(1)
	fresh := func() row { seed++; return startedSignInRow(userID, seed) }

	requireAccepted(t, pool, "started_sign_ins", fresh, map[string]row{"a token of 32 bytes": {}})
	requireRefused(t, pool, "started_sign_ins", fresh, map[string]violation{
		"a hash of 31 bytes": check("started_sign_ins_token_hash_check", row{"token_hash": hashOf(9, 31)}),
		"a hash of 33 bytes": check("started_sign_ins_token_hash_check", row{"token_hash": hashOf(9, 33)}),
		"a token that is issued": {
			row{"token_hash": stored["token_hash"]}, uniqueViolation, "started_sign_ins_token_hash_key",
		},
		"user that is not there": {
			row{"user_id": uuid.NewV7()}, foreignKeyError, "started_sign_ins_user_id_fkey",
		},
	})
}

// A passkey belongs to one account: its credential is stored once, and a user may have several passkeys.
func TestPasskeysAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	stored := passkeyRow(userID, 1)

	mustInsert(t, pool, "passkeys", stored)

	seed := byte(1)
	fresh := func() row { seed++; return passkeyRow(userID, seed) }

	requireAccepted(t, pool, "passkeys", fresh, map[string]row{
		"another passkey of the user": {},
		"a passkey that was used":     {"last_used_at": schemaNow()},
	})
	requireRefused(t, pool, "passkeys", fresh, map[string]violation{
		"a credential of this account": {
			row{"credential_id": stored["credential_id"]}, uniqueViolation, "passkeys_credential_id_key",
		},
		"a credential of another account": {
			row{"user_id": newUser(t, pool), "credential_id": stored["credential_id"]},
			uniqueViolation, "passkeys_credential_id_key",
		},
		"user that is not there": {row{"user_id": uuid.NewV7()}, foreignKeyError, "passkeys_user_id_fkey"},
	})
}

// A ceremony to add a passkey belongs to the session that started it, and one to sign in belongs to none; it goes with
// its session.
func TestPasskeyCeremoniesAcceptAndRefuse(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	userID := newUser(t, pool)
	sessionID := storedSession(t, pool, userID, 1)

	requireAccepted(t, pool, "passkey_ceremonies", ceremonyRow, map[string]row{
		"a sign-in with no session":  {},
		"a sign-in from a source":    {"source": "203.0.113.7"},
		"an addition with a session": {"intent": "add", "session_id": sessionID},
	})
	requireRefused(t, pool, "passkey_ceremonies", ceremonyRow, map[string]violation{
		"an unknown intent":           check("passkey_ceremonies_intent_check", row{"intent": "remove"}),
		"an addition with no session": check("passkey_ceremonies_session_id_check", row{"intent": "add"}),
		"a sign-in with a session":    check("passkey_ceremonies_session_id_check", row{"session_id": sessionID}),
		"a session that is not there": {
			row{"intent": "add", "session_id": uuid.NewV7()}, foreignKeyError, "passkey_ceremonies_session_id_fkey",
		},
	})
}

// A ceremony of an addition goes with its session, and one of a sign-in stays.
func TestAPasskeyCeremonyGoesWithItsSession(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	sessionID := storedSession(t, pool, newUser(t, pool), 1)

	mustInsert(t, pool, "passkey_ceremonies", ceremonyRow().with(row{"intent": "add", "session_id": sessionID}))
	mustInsert(t, pool, "passkey_ceremonies", ceremonyRow())

	_, err := pool.Exec(context.Background(), `DELETE FROM sessions WHERE id = $1`, sessionID)
	requireNoError(t, "deleting the session", err)

	requireEqual(t, "ceremonies left", count(t, pool, `SELECT count(*) FROM passkey_ceremonies`), 1)
}
