package auth_test

// The tests in this file prove that while password sign-in is off no password is checked, hashed or set, and that the
// stored ones work again once it is on (001/FR-034, 001/FR-052).

import (
	"context"
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestSignInWhilePasswordSignInIsOffChecksAndCountsNothing(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	testutil.SetPasswordSignIn(t, f.pool, false)

	// No password can be hashed now: an attempt that wanted to would get no turn.
	release := auth.TakeEveryPlace(f.hasher)

	for _, attempt := range []struct{ email, password string }{
		{adaEmail, adaPassword},
		{adaEmail, wrongPassword},
		{"nobody@example.com", adaPassword},
	} {
		// The very same value for a known and an unknown address.
		_, err := f.attempt(attempt.email, attempt.password, "192.0.2.7")
		if err != auth.ErrPasswordSignInOff { //nolint:errorlint // exact
			t.Errorf("SignIn(%s) while off = %v, want exactly auth.ErrPasswordSignInOff", attempt.email, err)
		}
	}

	// Input that no account can have is answered alike, and like all of it while off.
	for _, attempt := range []struct{ email, password string }{
		{"a\x00@example.com", adaPassword},
		{strings.Repeat("a", 250) + "@example.com", adaPassword},
		{adaEmail, strings.Repeat("p", 257)},
	} {
		_, err := f.attempt(attempt.email, attempt.password, "192.0.2.7")
		if err != auth.ErrPasswordSignInOff { //nolint:errorlint // exact
			t.Errorf("SignIn with unacceptable input while off = %v, want exactly auth.ErrPasswordSignInOff", err)
		}
	}

	release()

	if n := f.failures(t, auth.AccountBucket(adaEmail)) + f.failures(t, "ip:192.0.2.7"); n != 0 {
		t.Errorf("%d failures counted, want none", n)
	}

	// Once per source and quarter of an hour, however often it is tried.
	if n := f.failedEvents(t, "password_sign_in_off"); n != 1 {
		t.Errorf("%d refusals recorded, want one", n)
	}

	if ids := len(f.eventsOf(t, "sign_in_succeeded")); ids != 0 {
		t.Errorf("%d sign-ins", ids)
	}

	testutil.SetPasswordSignIn(t, f.pool, true)

	if result := f.requireSignedIn(t, adaEmail, adaPassword, "192.0.2.7"); result.UserID != ada {
		t.Errorf("signed in %v, want ada", result.UserID)
	}
}

func TestASignInUnderWayWhenPasswordSignInIsTurnedOffIsRefused(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	err := testutil.TurnPasswordSignInOffUnder(t, f.pool, func() error {
		_, err := f.attempt(adaEmail, adaPassword, "192.0.2.7")

		return err
	})
	if !errors.Is(err, auth.ErrPasswordSignInOff) {
		t.Errorf("SignIn = %v, want auth.ErrPasswordSignInOff", err)
	}

	if n := len(f.sessionsOf(t, ada)); n != 0 {
		t.Errorf("%d sessions, want none", n)
	}

	if n := f.failures(t, auth.AccountBucket(adaEmail)) + f.failures(t, "ip:192.0.2.7"); n != 0 {
		t.Errorf("%d failures counted, want the attempt taken back", n)
	}
}

func TestTheCodeStepOfASignInStartedBeforeIsRefusedWhilePasswordSignInIsOff(t *testing.T) {
	t.Parallel()

	for name, underWay := range map[string]bool{"turned off before": false, "turned off under way": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAuthenticatorFixture(t)
			key := f.setUp(t)
			token := f.startSignIn(t)
			code := f.code(t, key, 0)

			finish := func() error {
				_, err := f.finish(token, code)

				return err
			}

			var err error
			if underWay {
				err = testutil.TurnPasswordSignInOffUnder(t, f.pool, finish)
			} else {
				testutil.SetPasswordSignIn(t, f.pool, false)
				err = finish()
			}

			if !errors.Is(err, auth.ErrPasswordSignInOff) {
				t.Errorf("FinishWithCode = %v, want auth.ErrPasswordSignInOff", err)
			}

			f.requireFailures(t, 0, 0)

			if events := f.eventsOf(t, "sign_in_succeeded"); len(events) != 0 {
				t.Errorf("recorded %+v", events)
			}

			// The code was not used up: with password sign-in on again it finishes the sign-in.
			testutil.SetPasswordSignIn(t, f.pool, true)

			if err = finish(); err != nil {
				t.Errorf("FinishWithCode once it is on again = %v", err)
			}
		})
	}
}

func TestChangingAPasswordIsRefusedUncheckedWhilePasswordSignInIsOff(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	bob := f.createUser(t, bobEmail, "", f.hasher)
	testutil.SetPasswordSignIn(t, f.pool, false)

	release := auth.TakeEveryPlace(f.hasher)

	for name, change := range map[string]struct {
		session auth.Session
		current string
		next    string
	}{
		"the right password": {f.signedIn(t, ada, accountIP), adaPassword, newPassword},
		"a wrong password":   {f.signedIn(t, ada, accountIP), wrongPassword, newPassword},
		"a weak new one":     {f.signedIn(t, ada, accountIP), adaPassword, "short"},
		"a first password":   {f.signedIn(t, bob, accountIP), "", newPassword},
	} {
		err := f.changePassword(change.session.UserID, change.session, change.current, change.next)
		if !errors.Is(err, auth.ErrPasswordSignInOff) {
			t.Errorf("ChangePassword with %s while off = %v, want auth.ErrPasswordSignInOff", name, err)
		}
	}

	release()
	f.requirePassword(t, ada, adaPassword)

	if n := f.failures(t, auth.AccountBucket(adaEmail)); n != 0 {
		t.Errorf("%d failures counted, want none", n)
	}
}

func TestAPasswordChangeUnderWayWhenPasswordSignInIsTurnedOffStoresNothing(t *testing.T) {
	t.Parallel()

	for name, current := range map[string]string{"a change": adaPassword, "a first password": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAccountFixture(t)
			ada := f.createUser(t, adaEmail, current, f.hasher)
			session := f.signedIn(t, ada, accountIP)

			err := testutil.TurnPasswordSignInOffUnder(t, f.pool, func() error {
				return f.changePassword(ada, session, current, newPassword)
			})
			if !errors.Is(err, auth.ErrPasswordSignInOff) {
				t.Errorf("ChangePassword = %v, want auth.ErrPasswordSignInOff", err)
			}

			if n := len(f.eventsOf(t, "password_changed")); n != 0 {
				t.Errorf("%d password_changed events", n)
			}
		})
	}
}

func TestReconfirmingWhilePasswordSignInIsOffNeedsARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	session := f.signedIn(t, ada, accountIP)
	testutil.SetPasswordSignIn(t, f.pool, false)

	release := auth.TakeEveryPlace(f.hasher)
	defer release()

	// Whatever is given as the password is neither checked nor missed.
	for _, password := range []string{"", wrongPassword} {
		reconfirmation, err := f.reconfirm(ada, session, password)
		if err != nil {
			t.Fatalf("Reconfirm(%q) = %v", password, err)
		}

		if err = f.complete(t, reconfirmation); err != nil {
			t.Errorf("CompleteIn right after signing in = %v", err)
		}
	}

	f.clock.Advance(auth.ReconfirmationWindow + 1)

	reconfirmation, err := f.reconfirm(ada, session, adaPassword)
	if err != nil {
		t.Fatalf("Reconfirm = %v", err)
	}

	if err = f.complete(t, reconfirmation); !errors.Is(err, auth.ErrReconfirmationRequired) {
		t.Errorf("CompleteIn later = %v, want auth.ErrReconfirmationRequired", err)
	}
}

// The password was checked while it was on, and the action is stored after it was turned off.
func TestAPasswordConfirmationDoesNotOutliveTheSwitch(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	session := f.signedIn(t, ada, accountIP)
	f.clock.Advance(auth.ReconfirmationWindow + 1)

	reconfirmation, err := f.reconfirm(ada, session, adaPassword)
	if err != nil {
		t.Fatalf("Reconfirm = %v", err)
	}

	err = testutil.TurnPasswordSignInOffUnder(t, f.pool, func() error {
		return f.lockedComplete(t, ada, reconfirmation)
	})
	if !errors.Is(err, auth.ErrReconfirmationRequired) {
		t.Errorf("CompleteIn = %v, want auth.ErrReconfirmationRequired", err)
	}
}

// lockedComplete completes reconfirmation as an action does: under the lock of the user's row.
func (f *accountFixture) lockedComplete(
	t *testing.T,
	userID uuid.UUID,
	reconfirmation auth.Reconfirmation,
) error {
	t.Helper()

	ctx := context.Background()

	return store.NewDB(f.pool).InTx(ctx, func(tx store.Tx) error { //nolint:wrapcheck // matched by the test
		if _, err := dbq.New(tx).LockUser(ctx, userID); err != nil {
			return err //nolint:wrapcheck // as above
		}

		return reconfirmation.CompleteIn(ctx, tx)
	})
}

// sessionsOf returns the IDs of the stored sessions of userID.
func (f *signInFixture) sessionsOf(t *testing.T, userID uuid.UUID) []uuid.UUID {
	t.Helper()

	rows, err := f.pool.Query(context.Background(), "SELECT id FROM sessions WHERE user_id = $1", userID)
	if err != nil {
		t.Fatalf("listing the sessions: %v", err)
	}

	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatalf("listing the sessions: %v", err)
	}

	return ids
}

// A kept password can be removed while password sign-in is off, and only beside another way to sign in: the password
// itself is none then.
func TestRemovingAKeptPasswordWhilePasswordSignInIsOffStillNeedsAnotherWay(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	testutil.SetPasswordSignIn(t, f.pool, false)

	if err := f.removePassword(); !errors.Is(err, auth.ErrLastSignInMethod) {
		t.Errorf("RemovePassword without another way = %v, want auth.ErrLastSignInMethod", err)
	}

	f.withPasskey(t, f.ada)

	if err := f.removePassword(); err != nil {
		t.Errorf("RemovePassword beside a passkey = %v", err)
	}
}
