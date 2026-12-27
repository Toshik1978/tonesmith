package accounts_test

// The tests in this file prove that while password sign-in is off no link sets a password but the setup link, none is
// issued for a reset, and the deletion of one's own account asks for a recent sign-in (001/FR-034, 001/FR-052).

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// off turns password sign-in off before the action, or while it is under way, and returns its error.
func (f *fixture) off(t *testing.T, underWay bool, action func() error) error {
	t.Helper()

	if underWay {
		return testutil.TurnPasswordSignInOffUnder(t, f.pool, action) //nolint:wrapcheck // compared by the tests
	}

	testutil.SetPasswordSignIn(t, f.pool, false)

	return action()
}

func moments() map[string]bool {
	return map[string]bool{"turned off before": false, "turned off under way": true}
}

func TestNoResetLinkIsIssuedWhilePasswordSignInIsOff(t *testing.T) {
	t.Parallel()

	for name, underWay := range moments() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			user := f.member(t, userEmail)

			err := f.off(t, underWay, func() error {
				_, _, err := f.links.IssueResetLink(context.Background(), accounts.Issuer{}, user, auth.ClientInfo{})

				return err //nolint:wrapcheck // compared by the test
			})
			if !errors.Is(err, auth.ErrPasswordSignInOff) {
				t.Errorf("IssueResetLink = %v, want auth.ErrPasswordSignInOff", err)
			}

			if n := f.openResetLinks(t, user); n != 0 {
				t.Errorf("%d reset links, want none", n)
			}

			if events := f.eventsOfKind(t, "reset_link_issued"); len(events) != 0 {
				t.Errorf("recorded %+v", events)
			}
		})
	}
}

func TestAResetLinkSetsNoPasswordWhilePasswordSignInIsOffAndStaysOpen(t *testing.T) {
	t.Parallel()

	for name, underWay := range moments() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			testutil.RegisterSecret(t, newPassword)
			user := f.member(t, userEmail)
			session := f.sessionFor(t, user)
			_, token := f.resetLink(t, uuid.Nil(), user)

			err := f.off(t, underWay, func() error {
				_, err := f.links.CompleteLink(context.Background(), resetInput(token))

				return err //nolint:wrapcheck // compared by the test
			})
			if !errors.Is(err, auth.ErrPasswordSignInOff) {
				t.Errorf("CompleteLink = %v, want auth.ErrPasswordSignInOff", err)
			}

			f.requireResetUntouched(t, user, token, session)
		})
	}
}

func TestAnInviteTakesNoPasswordWhilePasswordSignInIsOffAndStaysOpen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.createUser(t, adminEmail)
	_, token := f.invite(t, admin, userEmail)
	testutil.SetPasswordSignIn(t, f.pool, false)

	// Refused before the password is looked at: a weak one gets the same answer.
	for _, password := range []string{goodPassword, "short"} {
		_, err := f.links.CompleteLink(context.Background(), accounts.CompleteLinkInput{
			Token: token, DisplayName: goodName, Password: password,
		})
		if !errors.Is(err, auth.ErrPasswordSignInOff) {
			t.Errorf("CompleteLink = %v, want auth.ErrPasswordSignInOff", err)
		}
	}

	if _, err := f.links.OpenInvite(context.Background(), token); err != nil {
		t.Errorf("the invite is not open any more: %v", err)
	}

	if n := f.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want no new one", n)
	}
}

// A configured administrator without an account has no other way in: their setup link works, and the password is kept
// for when password sign-in is on.
func TestASetupLinkStillCreatesTheAdministratorWhilePasswordSignInIsOff(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.issue(t, adminEmail)
	testutil.SetPasswordSignIn(t, f.pool, false)

	completion, err := f.links.CompleteLink(context.Background(), accounts.CompleteLinkInput{
		Token: token, DisplayName: goodName, Password: goodPassword,
	})
	if err != nil {
		t.Fatalf("CompleteLink = %v", err)
	}

	testutil.RegisterSecret(t, completion.Token)

	if n := f.count(t, "SELECT count(*) FROM sessions WHERE user_id = $1", completion.UserID); n != 1 {
		t.Errorf("%d sessions, want the administrator signed in", n)
	}
}

func TestDeletingOnesAccountWhilePasswordSignInIsOffNeedsARecentSignIn(t *testing.T) {
	t.Parallel()

	for name, underWay := range moments() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			testutil.RegisterSecret(t, wrongPassword)
			user := f.member(t, userEmail)
			session, _ := f.session(t, user)
			f.clock.Advance(auth.ReconfirmationWindow + 1)

			err := f.off(t, underWay, func() error { return f.deleteOwn(user, session.ID, goodPassword) })
			if !errors.Is(err, auth.ErrReconfirmationRequired) {
				t.Errorf("Delete = %v, want auth.ErrReconfirmationRequired", err)
			}

			f.requireNotDeleted(t, user)

			fresh, _ := f.session(t, user)

			if err = f.deleteOwn(user, fresh.ID, ""); err != nil {
				t.Errorf("Delete right after signing in = %v", err)
			}
		})
	}
}
