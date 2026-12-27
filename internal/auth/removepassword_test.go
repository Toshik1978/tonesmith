package auth_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func (f *authenticatorFixture) removePassword() error {
	return f.authenticators.RemovePassword( //nolint:wrapcheck // compared with the sentinels
		context.Background(), f.ada, f.session.ID, authenticatorClient(),
	)
}

// eventKinds returns the kinds of the security events, oldest first.
func (f *authenticatorFixture) eventKinds(t *testing.T) []string {
	t.Helper()

	events := f.events(t)

	kinds := make([]string, len(events))
	for i, event := range events {
		kinds[i] = event.Kind
	}

	return kinds
}

func TestRemovingThePasswordRemovesWhatProtectsItAndEndsTheOtherSessions(t *testing.T) {
	t.Parallel()

	otherWays := map[string]func(t *testing.T, f *authenticatorFixture){
		"a passkey remains": func(t *testing.T, f *authenticatorFixture) {
			t.Helper()
			f.withPasskey(t, f.ada)
		},
		"an identity remains": func(t *testing.T, f *authenticatorFixture) {
			t.Helper()
			f.withIdentity(t, f.ada, true)
		},
	}

	for name, give := range otherWays {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAuthenticatorFixture(t)
			give(t, f)
			bob := f.createUser(t, bobEmail, adaPassword, f.hasher)
			bobs := f.signedIn(t, bob, otherIP)
			key := f.setUp(t)
			other := f.signedIn(t, f.ada, otherIP) // after setUp, which ends the other sessions itself
			token := f.startSignIn(t)

			if err := f.removePassword(); err != nil {
				t.Fatalf("RemovePassword: %v", err)
			}

			f.requireNoPassword(t, f.ada)
			f.requirePassword(t, bob, adaPassword)

			if n, left := f.stored(t), f.left(t); n != [2]int{} || left != 0 {
				t.Errorf("authenticators and keys = %v, recovery codes left = %d; want none", n, left)
			}

			if ids := f.sessionIDs(t, f.ada); !ids[f.session.ID] || ids[other.ID] || len(ids) != 1 {
				t.Errorf("ada's sessions = %v, want only the current one", ids)
			}

			if !f.sessionIDs(t, bob)[bobs.ID] {
				t.Error("another user's session was ended")
			}

			f.requireRefused(t, token, f.code(t, key, 0), auth.ErrSignInExpired)

			want := []string{"authenticator_added", "password_removed", "authenticator_removed"}
			if got := f.eventKinds(t); !slices.Equal(got, want) {
				t.Errorf("events = %v, want %v", got, want)
			}
		})
	}
}

// A setup that waits for its code would otherwise be confirmed later, for an account without a password.
func TestRemovingThePasswordRemovesASetupThatWaits(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.withPasskey(t, f.ada)
	code := f.code(t, f.start(t), 0)

	if err := f.removePassword(); err != nil {
		t.Fatalf("RemovePassword: %v", err)
	}

	if n := f.stored(t); n != [2]int{} {
		t.Errorf("authenticators and keys = %v, want none", n)
	}

	if err := f.confirm(code); !errors.Is(err, auth.ErrNoAuthenticatorSetup) {
		t.Errorf("Confirm after the removal = %v, want auth.ErrNoAuthenticatorSetup", err)
	}

	if got := f.eventKinds(t); !slices.Equal(got, []string{"password_removed"}) {
		t.Errorf("events = %v, want only password_removed", got)
	}
}

func TestThePasswordThatIsTheLastWayToSignInStays(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.withIdentity(t, f.ada, false) // its provider is disabled
	f.withPasskey(t, f.createUser(t, bobEmail, adaPassword, f.hasher))
	f.setUp(t)
	other := f.signedIn(t, f.ada, otherIP)

	if err := f.removePassword(); !errors.Is(err, auth.ErrLastSignInMethod) {
		t.Fatalf("RemovePassword without another way = %v, want auth.ErrLastSignInMethod", err)
	}

	f.requirePassword(t, f.ada, adaPassword)

	if ids := f.sessionIDs(t, f.ada); !ids[other.ID] || f.stored(t) != [2]int{1, 1} || f.left(t) != 10 {
		t.Errorf("a refusal ended sessions (%v) or removed the authenticator", ids)
	}

	if got := f.eventKinds(t); !slices.Equal(got, []string{"authenticator_added"}) {
		t.Errorf("events = %v, want none from the refusal", got)
	}
}

func TestRemovingThePasswordNeedsARecentSignInWithASessionOfTheUser(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.withPasskey(t, f.ada)
	bobs := f.signedIn(t, f.createUser(t, bobEmail, adaPassword, f.hasher), otherIP)

	err := f.authenticators.RemovePassword(context.Background(), f.ada, bobs.ID, authenticatorClient())
	if !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("RemovePassword with another user's session = %v, want auth.ErrNoSession", err)
	}

	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	if err = f.removePassword(); !errors.Is(err, auth.ErrReconfirmationRequired) {
		t.Errorf("RemovePassword without a recent sign-in = %v, want auth.ErrReconfirmationRequired", err)
	}

	f.requirePassword(t, f.ada, adaPassword)

	if got := f.eventKinds(t); len(got) != 0 {
		t.Errorf("a refusal recorded %v", got)
	}
}

func TestRemovingNoPasswordChangesNothing(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	other := f.signedIn(t, f.ada, otherIP)
	f.exec(t, "DELETE FROM password_credentials")

	// Without another way either: there is no password whose removal could be refused.
	if err := f.removePassword(); err != nil {
		t.Fatalf("RemovePassword without a password: %v", err)
	}

	if ids, got := f.sessionIDs(t, f.ada), f.eventKinds(t); !ids[other.ID] || len(got) != 0 {
		t.Errorf("sessions = %v, events = %v; want nothing changed", ids, got)
	}
}

// The other way to sign in may be on its way out while the password is removed. Whoever takes it away locks the user
// first, so the removal waits and then sees that the password is the last way.
func TestRemovingThePasswordWaitsForARemovalOfTheOtherWayToSignIn(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	passkey := f.withPasskey(t, f.ada)
	ctx := context.Background()

	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = tx.Rollback(ctx) })

	if _, err = dbq.New(tx).LockUser(ctx, f.ada); err != nil {
		t.Fatalf("LockUser: %v", err)
	}

	if _, err = tx.Exec(ctx, "DELETE FROM passkeys WHERE id = $1", passkey); err != nil {
		t.Fatalf("deleting the passkey: %v", err)
	}

	removed := make(chan error, 1)

	go func() { removed <- f.removePassword() }()

	testutil.WaitForLockWait(t, f.pool)

	if err = tx.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	if err = <-removed; !errors.Is(err, auth.ErrLastSignInMethod) {
		t.Errorf("RemovePassword = %v, want auth.ErrLastSignInMethod", err)
	}

	f.requirePassword(t, f.ada, adaPassword)
}

// Whoever had the account may have kept its open reset link, or links they issued from it: neither outlives what the
// user does against them. Signing out leaves the reset link, which an administrator may have issued to help.
func TestLinksEndWithThePasswordAndTheSessions(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		act  func(f *authenticatorFixture) error
		left []string
	}{
		"changing the password": {
			act: func(f *authenticatorFixture) error {
				return f.changePassword(f.ada, f.session, adaPassword, "a new long password of ada")
			},
			left: []string{"for bob"},
		},
		"removing the password": {
			act:  func(f *authenticatorFixture) error { return f.removePassword() },
			left: []string{"for bob"},
		},
		"signing out everywhere": {
			act: func(f *authenticatorFixture) error {
				return f.account.EndAllSessions(context.Background(), f.ada, clientAt(accountIP))
			},
			left: []string{"for ada", "for bob"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAuthenticatorFixture(t)
			f.withPasskey(t, f.ada)
			bob := f.createUser(t, bobEmail, adaPassword, f.hasher)

			_, err := f.pool.Exec(t.Context(), `
				INSERT INTO one_time_links (id, purpose, token_hash, email, user_id, issued_by, created_at, expires_at)
				VALUES
					(gen_random_uuid(), 'reset', sha256('for ada'), NULL, $1, NULL, $3, $4),
					(gen_random_uuid(), 'reset', sha256('for bob'), NULL, $2, NULL, $3, $4),
					(gen_random_uuid(), 'invite', sha256('by ada'), 'new@example.com', NULL, $1, $3, $4)`,
				f.ada, bob, attemptedAt(), attemptedAt().Add(time.Hour))
			if err != nil {
				t.Fatalf("storing the links: %v", err)
			}

			if err = test.act(f); err != nil {
				t.Fatalf("%s: %v", name, err)
			}

			var left []string

			err = f.pool.QueryRow(t.Context(), `
				SELECT array_agg(name ORDER BY name) FROM unnest(ARRAY['by ada', 'for ada', 'for bob']) AS name
				JOIN one_time_links ON token_hash = sha256(convert_to(name, 'UTF8')) AND revoked_at IS NULL`).Scan(&left)
			if err != nil || !slices.Equal(left, test.left) {
				t.Errorf("open links = %v, %v; want %v", left, err, test.left)
			}
		})
	}
}
