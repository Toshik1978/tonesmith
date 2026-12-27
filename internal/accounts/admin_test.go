package accounts_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/authelia/otp/totp"
	"github.com/descope/virtualwebauthn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what an administrator does to accounts: list, disable, enable, end sessions and delete,
// with the last active administrator kept and a deleted person's address gone from the records, and remove a lost
// authenticator app (001/FR-011, 001/FR-020, 001/FR-039, 001/FR-040, 001/FR-041, 001/FR-042, 001/FR-052).

const opsEmail = "ops@example.com"

// userAdmin returns the user administration of the fixture's database and clock, with the fixture's administrators.
func (f *fixture) userAdmin() *accounts.UserAdmin {
	return accounts.NewUserAdmin(accounts.UserAdminConfig{
		DB:     store.NewDB(f.pool),
		Admins: accounts.NewAdmins([]string{adminEmail, opsEmail}),
		Clock:  f.clock,
		Settings: settings.NewService(settings.Config{
			DB: store.NewDB(f.pool), Registry: settings.Default(), Clock: f.clock,
		}),
		// Removing an authenticator app reads no key, so these settings need none to encrypt with.
		Authenticators: auth.NewAuthenticators(auth.AuthenticatorsConfig{
			DB: store.NewDB(f.pool),
			Settings: settings.NewService(settings.Config{
				DB: store.NewDB(f.pool), Registry: settings.Default(), Clock: f.clock,
			}),
			Clock: f.clock,
		}),
	})
}

// status returns the stored status of userID.
func (f *fixture) status(t *testing.T, userID uuid.UUID) string {
	t.Helper()

	var status string
	if err := f.pool.QueryRow(t.Context(), "SELECT status FROM users WHERE id = $1", userID).Scan(&status); err != nil {
		t.Fatalf("reading the status: %v", err)
	}

	return status
}

// sessionsOf counts the stored sessions of userID.
func (f *fixture) sessionsOf(t *testing.T, userID uuid.UUID) int {
	t.Helper()

	return f.count(t, "SELECT count(*) FROM sessions WHERE user_id = $1", userID)
}

// requireActionEvent fails unless there is exactly one event of kind, at at, by actor on target from the client of the
// administrator.
func (f *fixture) requireActionEvent(t *testing.T, kind string, actor, target uuid.UUID, at time.Time) {
	t.Helper()

	want := storedEvent{Kind: kind, HasActor: true, HasTarget: true, Detail: "{}", OccurredAt: at}
	if events := f.eventsOfKind(t, kind); len(events) != 1 || events[0] != want {
		t.Errorf("%s events = %+v, want only %+v", kind, events, want)
	}

	n := f.count(t, "SELECT count(*) FROM security_events WHERE kind = $1 AND actor_user_id = $2 "+
		"AND target_user_id = $3 AND ip = $4", kind, actor, target, issuerClient().IP)
	if n != 1 {
		t.Errorf("the %s event does not name the administrator, the user and the client", kind)
	}
}

func TestListShowsEveryAccountOldestFirst(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	late := f.createUser(t, "late@example.com")
	early := f.createUser(t, "early@example.com")
	f.exec(t, "UPDATE users SET created_at = $2 WHERE id = $1", late, issuedAt().Add(time.Hour))
	f.exec(t, "UPDATE users SET created_at = $2, status = 'disabled', last_sign_in_at = $3, "+
		"display_name = 'Early Bird' WHERE id = $1", early, issuedAt().Add(-time.Hour), issuedAt())

	list, err := f.userAdmin().List(t.Context())
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	ids := make([]uuid.UUID, len(list))
	for i, account := range list {
		ids[i] = account.ID
	}

	if want := []uuid.UUID{early, admin, late}; !slices.Equal(ids, want) {
		t.Fatalf("listed %v, want %v", ids, want)
	}

	first := list[0]
	want := accounts.User{
		ID: early, Email: "early@example.com", DisplayName: "Early Bird", CreatedAt: issuedAt().Add(-time.Hour),
	}
	if first.User != want || first.Status != accounts.StatusDisabled {
		t.Errorf("account = %+v with status %q, want %+v disabled", first.User, first.Status, want)
	}

	if first.LastSignInAt == nil || *first.LastSignInAt != issuedAt() {
		t.Errorf("last sign-in = %v, want %v", first.LastSignInAt, issuedAt())
	}

	if list[1].Status != accounts.StatusActive || list[1].LastSignInAt != nil {
		t.Errorf("account = %+v, want an active one that never signed in", list[1])
	}
}

func TestDisableEndsTheSessionsForGoodAndRevokesTheResetLink(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user := f.member(t, userEmail)
	other := f.member(t, "other@example.com")
	token := f.sessionFor(t, user)
	f.sessionFor(t, user)
	others := f.sessionFor(t, other)
	_, reset := f.resetLink(t, admin, user)
	_, otherReset := f.resetLink(t, admin, other)
	f.clock.Advance(time.Hour)

	if err := f.userAdmin().Disable(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("Disable: %v", err)
	}

	if got := f.status(t, user); got != accounts.StatusDisabled {
		t.Errorf("status = %q, want disabled", got)
	}

	f.requireActionEvent(t, "user_disabled", admin, user, issuedAt().Add(time.Hour))

	_, err := f.signIn(t).SignIn(t.Context(), auth.SignInInput{Email: userEmail, Password: goodPassword})
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("sign-in of the disabled user = %v, want ErrInvalidCredentials", err)
	}

	// Disabling again changes and records nothing.
	if err = f.userAdmin().Disable(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("second Disable: %v", err)
	}

	if events := f.eventsOfKind(t, "user_disabled"); len(events) != 1 {
		t.Errorf("%d user_disabled events after a second Disable, want 1", len(events))
	}

	if err = f.userAdmin().Enable(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	if _, err = f.sessions.Validate(t.Context(), token); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Validate(an earlier session) once enabled = %v, want ErrNoSession", err)
	}

	_, err = f.links.InspectLink(t.Context(), reset)
	requireLinkGone(t, err)

	if _, err = f.sessions.Validate(t.Context(), others); err != nil {
		t.Errorf("the other user's session: %v", err)
	}

	if _, err = f.links.InspectLink(t.Context(), otherReset); err != nil {
		t.Errorf("the other user's reset link: %v", err)
	}
}

func TestEnableReactivatesADisabledUserAndRecordsTheEvent(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user := f.member(t, userEmail)

	// Enabling an active user changes and records nothing.
	if err := f.userAdmin().Enable(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("Enable of an active user: %v", err)
	}

	if err := f.userAdmin().Disable(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("Disable: %v", err)
	}

	f.clock.Advance(time.Hour)

	if err := f.userAdmin().Enable(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	if got := f.status(t, user); got != accounts.StatusActive {
		t.Errorf("status = %q, want active", got)
	}

	f.requireActionEvent(t, "user_enabled", admin, user, issuedAt().Add(time.Hour))
}

func TestEndSessionsEndsEverySessionOfTheUserOnly(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user := f.member(t, userEmail)
	f.sessionFor(t, user)
	f.sessionFor(t, user)
	f.sessionFor(t, admin)
	f.clock.Advance(time.Hour)

	if err := f.userAdmin().EndSessions(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("EndSessions: %v", err)
	}

	if ended, kept := f.sessionsOf(t, user), f.sessionsOf(t, admin); ended != 0 || kept != 1 {
		t.Errorf("sessions of the user = %d and of the administrator = %d, want 0 and 1", ended, kept)
	}

	if got := f.status(t, user); got != accounts.StatusActive {
		t.Errorf("status = %q, want active", got)
	}

	f.requireActionEvent(t, "sessions_ended", admin, user, issuedAt().Add(time.Hour))
}

func TestAdministrationRefusesAnUnknownUser(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	unknown := uuid.NewV7()
	service := f.userAdmin()
	_, errRemoval := service.RemoveAuthenticator(t.Context(), admin, unknown, issuerClient())

	for name, err := range map[string]error{
		"RemoveAuthenticator": errRemoval,
		"Disable":             service.Disable(t.Context(), admin, unknown, issuerClient()),
		"Enable":              service.Enable(t.Context(), admin, unknown, issuerClient()),
		"EndSessions":         service.EndSessions(t.Context(), admin, unknown, issuerClient()),
		"Delete":              service.Delete(t.Context(), admin, unknown, issuerClient()),
	} {
		if !errors.Is(err, accounts.ErrUserNotFound) {
			t.Errorf("%s = %v, want ErrUserNotFound", name, err)
		}
	}

	if events := f.events(t); len(events) != 0 {
		t.Errorf("events = %+v, want none", events)
	}
}

func requireLastAdministrator(t *testing.T, action string, err error) {
	t.Helper()

	if !errors.Is(err, accounts.ErrLastAdministrator) {
		t.Errorf("%s = %v, want ErrLastAdministrator", action, err)
	}
}

// An administrator disables and deletes other accounts, never their own: that would skip the confirmation that deleting
// oneself asks for. Nor do they enable it, which a request under way while they are being disabled would do, or issue
// themselves a reset link, which would replace their password without asking for it. Ending one's own sessions stays
// possible.
func TestAdministratorsCannotChangeTheirOwnAccountThisWay(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	// With a second active administrator the refusal is not the one for the last.
	f.createUser(t, opsEmail)
	f.sessionFor(t, admin)
	service := f.userAdmin()

	_, _, linkErr := f.issueResetLink(t, admin, admin)

	for action, err := range map[string]error{
		"Disable":        service.Disable(t.Context(), admin, admin, issuerClient()),
		"Enable":         service.Enable(t.Context(), admin, admin, issuerClient()),
		"Delete":         service.Delete(t.Context(), admin, admin, issuerClient()),
		"IssueResetLink": linkErr,
	} {
		if !errors.Is(err, accounts.ErrOwnAccount) {
			t.Errorf("%s of one's own account = %v, want ErrOwnAccount", action, err)
		}
	}

	if f.status(t, admin) != accounts.StatusActive || f.sessionsOf(t, admin) != 1 || len(f.events(t)) != 0 {
		t.Error("a refused action changed or recorded something")
	}

	if err := service.EndSessions(t.Context(), admin, admin, issuerClient()); err != nil {
		t.Errorf("EndSessions of one's own account: %v", err)
	}
}

func TestListShowsWhenTheOpenResetLinkOfAnAccountEnds(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	open := f.member(t, "open@example.com")
	disabled := f.member(t, "disabled@example.com")
	revoked := f.member(t, "revoked@example.com")
	used := f.member(t, "used@example.com")

	link, _ := f.resetLink(t, admin, open)
	f.resetLink(t, admin, revoked)
	_, token := f.resetLink(t, admin, used)
	f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", disabled)
	// A disabled account can be given a link, which waits for the account to be enabled.
	waiting, _ := f.resetLink(t, admin, disabled)

	if err := f.links.RevokeResetLink(t.Context(), admin, revoked, issuerClient()); err != nil {
		t.Fatalf("RevokeResetLink: %v", err)
	}

	completion, err := f.links.CompleteLink(t.Context(), completeInput(token))
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	testutil.RegisterSecret(t, completion.Token)

	ends := func() map[uuid.UUID]time.Time {
		t.Helper()

		list, err := f.userAdmin().List(t.Context())
		if err != nil {
			t.Fatalf("List: %v", err)
		}

		ends := map[uuid.UUID]time.Time{}

		for _, account := range list {
			if account.ResetLinkExpiresAt != nil {
				ends[account.ID] = *account.ResetLinkExpiresAt
			}
		}

		if len(list) != 5 {
			t.Errorf("%d accounts listed, want each of the 5 once", len(list))
		}

		return ends
	}

	want := map[uuid.UUID]time.Time{open: link.ExpiresAt, disabled: waiting.ExpiresAt}
	if got := ends(); !maps.Equal(got, want) {
		t.Errorf("reset links end %v, want %v", got, want)
	}

	f.clock.Advance(link.ExpiresAt.Sub(f.clock.Now()))

	if got := ends(); len(got) != 0 {
		t.Errorf("reset links end %v once expired, want none", got)
	}
}

func TestTheLastActiveAdministratorCanBeNeitherDisabledNorDeleted(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	f.sessionFor(t, admin)
	// Neither a disabled administrator nor an active ordinary user counts.
	ops := f.createUser(t, opsEmail)
	user := f.createUser(t, userEmail)
	service := f.userAdmin()

	if err := service.Disable(t.Context(), admin, ops, issuerClient()); err != nil {
		t.Fatalf("Disable(ops): %v", err)
	}

	// An administrator acting on another is never the last one, unless their own account was disabled meanwhile; the
	// ordinary user stands for such an actor.
	requireLastAdministrator(t, "Disable", service.Disable(t.Context(), user, admin, issuerClient()))
	requireLastAdministrator(t, "Delete", service.Delete(t.Context(), user, admin, issuerClient()))

	if f.status(t, admin) != accounts.StatusActive || f.sessionsOf(t, admin) != 1 {
		t.Error("the refused actions changed the administrator")
	}

	if n := len(f.eventsOfKind(t, "user_disabled")) + len(f.eventsOfKind(t, "user_deleted")); n != 1 {
		t.Errorf("%d disable and delete events, want only the one for ops", n)
	}

	// With another active administrator it goes.
	if err := service.Enable(t.Context(), admin, ops, issuerClient()); err != nil {
		t.Fatalf("Enable(ops): %v", err)
	}

	if err := service.Disable(t.Context(), ops, admin, issuerClient()); err != nil {
		t.Fatalf("Disable(admin): %v", err)
	}

	// A disabled administrator is not the last active one.
	if err := service.Delete(t.Context(), ops, admin, issuerClient()); err != nil {
		t.Errorf("Delete of the disabled administrator: %v", err)
	}

	requireLastAdministrator(t, "Delete(ops)", service.Delete(t.Context(), user, ops, issuerClient()))
}

// Two changes that would each remove an administrator run at the same moment: exactly one is refused, and one stays
// active.
func TestAdministratorsRacingEachOtherLeaveOneActive(t *testing.T) {
	t.Parallel()

	// An action is done by the administrator actor, who asks from session, to other or to themselves.
	type action func(f *fixture, actor, session, other uuid.UUID) error

	disable := func(f *fixture, actor, _, other uuid.UUID) error {
		return f.userAdmin().Disable(context.Background(), actor, other, issuerClient())
	}
	remove := func(f *fixture, actor, _, other uuid.UUID) error {
		return f.userAdmin().Delete(context.Background(), actor, other, issuerClient())
	}
	leave := func(f *fixture, actor, session, _ uuid.UUID) error {
		return f.deleteOwn(actor, session, goodPassword)
	}

	// Each pair removes two different administrators: the first of the pair is run by one, the second by the other,
	// or, where byOne is set, both by the same one.
	for name, pair := range map[string]struct {
		first, second action
		byOne         bool
	}{
		"both disable":                  {first: disable, second: disable},
		"both delete":                   {first: remove, second: remove},
		"one deletes, one disables":     {first: remove, second: disable},
		"both delete their own":         {first: leave, second: leave},
		"deleting one's own, disabling": {first: leave, second: disable, byOne: true},
		"deleting one's own, deleting":  {first: leave, second: remove, byOne: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)

			for round := range 10 {
				f.exec(t, "DELETE FROM users")
				// Without a password, a session that just signed in is enough to delete one's account.
				admins := [2]uuid.UUID{f.createUser(t, adminEmail), f.createUser(t, opsEmail)}

				var sessions [2]uuid.UUID
				for i, id := range admins {
					session, _ := f.session(t, id)
					sessions[i] = session.ID
				}

				var (
					results [2]error
					start   = make(chan struct{})
					done    sync.WaitGroup
				)

				actor := 1
				if pair.byOne {
					actor = 0
				}

				done.Go(func() {
					<-start

					results[0] = pair.first(f, admins[0], sessions[0], admins[1])
				})
				done.Go(func() {
					<-start

					results[1] = pair.second(f, admins[actor], sessions[actor], admins[1-actor])
				})

				close(start)
				done.Wait()

				first, second := results[0], results[1]
				if first != nil {
					first, second = second, first
				}

				if first != nil || !errors.Is(second, accounts.ErrLastAdministrator) {
					t.Fatalf("round %d: results = %v, want one done and one ErrLastAdministrator", round, results)
				}

				if n := f.count(t, "SELECT count(*) FROM users WHERE status = 'active'"); n != 1 {
					t.Fatalf("round %d: %d active administrators, want 1", round, n)
				}
			}
		})
	}
}

// authenticatorRows counts what userID has of an authenticator app: the app itself, its key, its recovery codes and
// the sign-ins that wait for one of its codes.
func (f *fixture) authenticatorRows(t *testing.T, userID uuid.UUID) int {
	t.Helper()

	return f.count(t, `SELECT
		(SELECT count(*) FROM authenticators WHERE user_id = $1)
		+ (SELECT count(*) FROM settings WHERE user_id = $1)
		+ (SELECT count(*) FROM recovery_codes WHERE user_id = $1)
		+ (SELECT count(*) FROM started_sign_ins WHERE user_id = $1)`, userID)
}

func TestRemovingAnAuthenticatorAppEndsTheSessionsAndStartedSignIns(t *testing.T) {
	t.Parallel()

	for name, byOperator := range map[string]bool{"by an administrator": false, "by the operator": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			a := f.raceAccount(t)
			a.setUpAuthenticator(t)
			a.f.startSignIn(t, a.f.signIn(t), goodPassword)
			adminSession := a.f.sessionFor(t, a.admin)
			f.clock.Advance(time.Hour)

			actor, client := a.admin, issuerClient()
			if byOperator {
				actor, client = uuid.Nil(), auth.ClientInfo{}
			}

			removed, err := f.userAdmin().RemoveAuthenticator(t.Context(), actor, a.user, client)
			if err != nil || !removed {
				t.Fatalf("RemoveAuthenticator = %v, %v; want an app removed", removed, err)
			}

			if n := f.authenticatorRows(t, a.user); n != 0 {
				t.Errorf("%d rows of the app remain", n)
			}

			if n := f.sessionsOf(t, a.user); n != 0 {
				t.Errorf("%d sessions of the user remain", n)
			}

			if _, err = f.sessions.Validate(t.Context(), adminSession); err != nil {
				t.Errorf("the administrator's session: %v", err)
			}

			f.requireRemovalRecorded(t, actor, a.user, issuedAt().Add(time.Hour))
		})
	}
}

// requireRemovalRecorded fails unless there is exactly one event of the removal of the authenticator app of user by
// actor at at; the zero actor is the operator, whom the event does not name.
func (f *fixture) requireRemovalRecorded(t *testing.T, actor, user uuid.UUID, at time.Time) {
	t.Helper()

	const kind = "authenticator_removed"

	if actor != uuid.Nil() {
		f.requireActionEvent(t, kind, actor, user, at)

		return
	}

	want := storedEvent{Kind: kind, HasTarget: true, Detail: "{}", OccurredAt: at}
	if events := f.eventsOfKind(t, kind); len(events) != 1 || events[0] != want {
		t.Errorf("%s events = %+v, want only %+v", kind, events, want)
	}
}

// Without an app in effect the password signs in already, so there is nothing to end; a setup that was started goes all
// the same, so that it cannot be confirmed later.
func TestRemovingAnAuthenticatorAppThatIsNotInEffectEndsNoSession(t *testing.T) {
	t.Parallel()

	for name, started := range map[string]bool{"without one": false, "with a setup that waits": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			a := f.raceAccount(t)

			if started {
				a.startAuthenticator(t, a.f.authenticators(t))
			}

			removed, err := f.userAdmin().RemoveAuthenticator(t.Context(), a.admin, a.user, issuerClient())
			if err != nil || removed {
				t.Fatalf("RemoveAuthenticator = %v, %v; want nothing removed", removed, err)
			}

			if n := f.authenticatorRows(t, a.user); n != 0 {
				t.Errorf("%d rows of the setup remain", n)
			}

			if n := f.sessionsOf(t, a.user); n != 1 {
				t.Errorf("%d sessions of the user, want the one", n)
			}

			if events := f.eventsOfKind(t, "authenticator_removed"); len(events) != 0 {
				t.Errorf("events = %+v, want none", events)
			}
		})
	}
}

// Their own app they remove in their account, which asks for a recent sign-in.
func TestAdministratorsCannotRemoveTheirOwnAuthenticatorAppThisWay(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	a := f.raceAccount(t)
	a.setUpAuthenticator(t)

	before := f.authenticatorRows(t, a.user)

	_, err := f.userAdmin().RemoveAuthenticator(t.Context(), a.user, a.user, issuerClient())
	if !errors.Is(err, accounts.ErrOwnAccount) {
		t.Errorf("RemoveAuthenticator = %v, want ErrOwnAccount", err)
	}

	if rows, sessions := f.authenticatorRows(t, a.user), f.sessionsOf(t, a.user); rows != before || sessions != 1 {
		t.Errorf("%d rows of the app and %d sessions, want %d and 1", rows, sessions, before)
	}
}

// ownRows counts the rows that belong to userID or to the address email.
func (f *fixture) ownRows(t *testing.T, userID uuid.UUID, email string) int {
	t.Helper()

	return f.count(t, `SELECT
		(SELECT count(*) FROM users WHERE id = $1)
		+ (SELECT count(*) FROM password_credentials WHERE user_id = $1)
		+ (SELECT count(*) FROM sessions WHERE user_id = $1)
		+ (SELECT count(*) FROM authenticators WHERE user_id = $1)
		+ (SELECT count(*) FROM recovery_codes WHERE user_id = $1)
		+ (SELECT count(*) FROM settings WHERE user_id = $1)
		+ (SELECT count(*) FROM one_time_links WHERE user_id = $1 OR lower(email) = $2)
		+ (SELECT count(*) FROM auth_throttle WHERE bucket = 'email:' || $2)
		+ (SELECT count(*) FROM recorded_refusals WHERE subject = 'email:' || $2)`, userID, email)
}

// eventsNaming counts the security events in which email appears anywhere.
func (f *fixture) eventsNaming(t *testing.T, email string) int {
	t.Helper()

	return f.count(t, "SELECT count(*) FROM security_events AS e WHERE strpos(lower(e::text), $1) > 0", email)
}

// history gives the address email a past from before its account and after: a failed sign-in, a revoked invite, a used
// invite, another link still open, failures until the address is blocked and, last, a session and a reset link. It
// returns the account.
func (f *fixture) history(t *testing.T, admin uuid.UUID, email string) uuid.UUID {
	t.Helper()

	signIn := f.signIn(t)
	fail := func(typed string) {
		t.Helper()

		_, err := signIn.SignIn(t.Context(), auth.SignInInput{Email: typed, Password: "not the password"})
		if err == nil {
			t.Fatal("a wrong password signed in")
		}
	}

	fail("  " + strings.ToUpper(email) + " ")

	revoked, _ := f.invite(t, admin, email)
	if err := f.links.RevokeInvite(t.Context(), admin, revoked.ID, issuerClient()); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}

	_, token := f.invite(t, admin, email)
	// An open setup link for the same address, as an administrator may have one beside an invite.
	f.exec(t, "INSERT INTO one_time_links (id, purpose, token_hash, email, created_at, expires_at) "+
		"VALUES (gen_random_uuid(), 'setup', sha256(convert_to($1, 'UTF8')), $1, $2, $3)",
		email, issuedAt(), issuedAt().Add(time.Hour))

	completion, err := f.links.CompleteLink(t.Context(), completeInput(token))
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	testutil.RegisterSecret(t, completion.Token)

	// Six attempts: the last finds the address blocked, which leaves a mark that the refusal is on record.
	for range 6 {
		fail(email)
	}

	f.resetLink(t, admin, completion.UserID)

	return completion.UserID
}

// removal is one of the two ways an account is deleted.
type removal struct {
	// prepare makes what deleting user needs and returns the deletion; admin is who deletes for the person.
	prepare func(t *testing.T, f *fixture, admin, user uuid.UUID) func() error
	// gone is what the deletion returns when the account is deleted already.
	gone error
	// kind is the event that records it, and byAdmin whether its actor is the administrator.
	kind    string
	byAdmin bool
}

func byAdministrator() removal {
	return removal{
		prepare: func(_ *testing.T, f *fixture, admin, user uuid.UUID) func() error {
			return func() error {
				return f.userAdmin().Delete(context.Background(), admin, user, issuerClient())
			}
		},
		gone: accounts.ErrUserNotFound, kind: "user_deleted", byAdmin: true,
	}
}

func byTheirUser() removal {
	return removal{
		prepare: func(t *testing.T, f *fixture, _, user uuid.UUID) func() error {
			t.Helper()

			// They ask from the session they had first.
			var session uuid.UUID

			err := f.pool.QueryRow(t.Context(), "SELECT id FROM sessions WHERE user_id = $1 ORDER BY id LIMIT 1", user).
				Scan(&session)
			if err != nil {
				t.Fatalf("finding the session: %v", err)
			}

			return func() error { return f.deleteOwn(user, session, goodPassword) }
		},
		gone: auth.ErrNoSession, kind: "account_deleted",
	}
}

func removals() map[string]removal {
	return map[string]removal{"by an administrator": byAdministrator(), "by its user": byTheirUser()}
}

func TestDeleteRemovesEverythingOfThePersonAndEmptiesTheirAddressInTheEvents(t *testing.T) {
	t.Parallel()

	const keptEmail = "keeper@example.com"

	for name, way := range removals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			admin := f.issuer(t)
			keeper := f.history(t, admin, keptEmail)
			user := f.history(t, admin, userEmail)
			// An invite the user issued goes with them.
			_, issued := f.invite(t, user, inviteeEmail)
			remove := way.prepare(t, f, admin, user)
			kept, keptNaming := f.ownRows(t, keeper, keptEmail), f.eventsNaming(t, keptEmail)

			if f.eventsNaming(t, userEmail) == 0 || f.ownRows(t, user, userEmail) < 6 {
				t.Fatal("the history left too little to prove anything")
			}

			events := len(f.events(t))
			f.clock.Advance(time.Hour)

			if err := remove(); err != nil {
				t.Fatalf("deleting: %v", err)
			}

			f.requireNothingLeft(t, user, userEmail)

			if n := len(f.events(t)); n != events+1 {
				t.Errorf("%d events, want the %d earlier ones and the deletion", n, events)
			}

			rows, naming := f.ownRows(t, keeper, keptEmail), f.eventsNaming(t, keptEmail)
			if rows != kept || naming != keptNaming {
				t.Errorf("another person has %d rows and %d events, want %d and %d", rows, naming, kept, keptNaming)
			}

			_, err := f.links.InspectLink(t.Context(), issued)
			requireLinkGone(t, err)

			f.requireDeletionRecorded(t, way, admin, user)
		})
	}
}

// An address is the same person's however it is capitalised or padded, in the account as in the records of it.
func TestADeletionFindsTheAddressInAnySpelling(t *testing.T) {
	t.Parallel()

	for name, way := range removals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			admin := f.issuer(t)
			user := f.history(t, admin, userEmail)
			remove := way.prepare(t, f, admin, user)

			recorder := securitylog.NewRecorder(f.pool, f.clock)

			for kind, spelling := range map[securitylog.Kind]string{
				securitylog.SetupLinkIssued: "User@Example.COM",
				securitylog.SignInFailed:    "  " + userEmail + " ",
			} {
				err := recorder.Record(t.Context(), securitylog.Event{Kind: kind, TargetEmail: spelling})
				if err != nil {
					t.Fatalf("Record: %v", err)
				}
			}

			f.exec(t, "UPDATE users SET email = ' User@Example.com ' WHERE id = $1", user)
			// The history left the address blocked for a minute after its failed sign-ins.
			f.clock.Advance(time.Minute)

			if err := remove(); err != nil {
				t.Fatalf("deleting: %v", err)
			}

			f.requireNothingLeft(t, user, userEmail)
		})
	}
}

// requireNothingLeft fails when a row of the deleted account userID, or one that names it by email, remains.
func (f *fixture) requireNothingLeft(t *testing.T, userID uuid.UUID, email string) {
	t.Helper()

	if n := f.ownRows(t, userID, email); n != 0 {
		t.Errorf("%d rows of the deleted person remain", n)
	}

	if n := f.eventsNaming(t, email); n != 0 {
		t.Errorf("%d events still hold the address of the deleted person", n)
	}
}

// requireDeletionRecorded fails unless there is one event of the deletion that names user, and who deleted them, by ID.
func (f *fixture) requireDeletionRecorded(t *testing.T, way removal, admin, user uuid.UUID) {
	t.Helper()

	want := storedEvent{
		Kind: way.kind, HasActor: true, HasTarget: true, Detail: "{}", OccurredAt: issuedAt().Add(time.Hour),
	}
	if got := f.eventsOfKind(t, way.kind); len(got) != 1 || got[0] != want {
		t.Errorf("%s events = %+v, want only %+v", way.kind, got, want)
	}

	actor := user
	if way.byAdmin {
		actor = admin
	}

	n := f.count(t, `SELECT count(*) FROM security_events
		WHERE kind = $1 AND actor_user_id = $2 AND target_user_id = $3 AND ip = $4`,
		way.kind, actor, user, issuerClient().IP)
	if n != 1 {
		t.Error("the deletion event does not name who deleted whom, and their client")
	}
}

func TestADeletedAddressCanBeInvitedAgain(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	user := f.history(t, admin, userEmail)

	if err := f.userAdmin().Delete(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, token := f.invite(t, admin, userEmail)

	completion, err := f.links.CompleteLink(t.Context(), completeInput(token))
	if err != nil || completion.UserID == user {
		t.Fatalf("CompleteLink = %v, %v; want a new account", completion.UserID, err)
	}

	testutil.RegisterSecret(t, completion.Token)
}

// A deleted administrator stays one by the configuration, so the operator can set them up again.
func TestADeletedAdministratorCanBeSetUpAgain(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	ops := f.createUser(t, opsEmail)

	if err := f.userAdmin().Delete(t.Context(), admin, ops, issuerClient()); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, token := f.issue(t, opsEmail)

	completion, err := f.links.CompleteLink(t.Context(), completeInput(token))
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	testutil.RegisterSecret(t, completion.Token)
}

// onPoolWith returns f with its services on a pool of their own, whose connections have the PostgreSQL parameters
// given.
func (f *fixture) onPoolWith(t *testing.T, parameters map[string]string) *fixture {
	t.Helper()

	poolConfig := f.pool.Config()
	maps.Copy(poolConfig.ConnConfig.RuntimeParams, parameters)

	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		t.Fatalf("opening a pool: %v", err)
	}

	t.Cleanup(pool.Close)

	other := *f
	other.pool = pool
	other.queries = dbq.New(pool)
	other.sessions = auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(pool), Clock: f.clock, Random: f.random,
		IdleTimeout: 14 * 24 * time.Hour, AbsoluteTimeout: 30 * 24 * time.Hour,
	})
	other.links = other.service([]string{adminEmail, opsEmail})

	return &other
}

// unrepeated returns f on connections on which a deadlock is not ended in time to be repeated unseen: waiting for long
// fails instead.
func (f *fixture) unrepeated(t *testing.T) *fixture {
	t.Helper()

	return f.onPoolWith(t, map[string]string{"deadlock_timeout": "1min", "lock_timeout": "10s"})
}

// registerIfAny registers secret with the leak audit unless there is none: a refused action hands out nothing, and an
// action run beside the test must not end it.
func registerIfAny(t *testing.T, secret string) {
	t.Helper()

	if secret != "" {
		testutil.RegisterSecret(t, secret)
	}
}

// raceAccount is an account with a password, a session and an open reset link, and the administrator who acts.
type raceAccount struct {
	f           *fixture
	admin, user uuid.UUID
	session     uuid.UUID // the session the user asks from
	token       string    // the reset link
}

func (f *fixture) raceAccount(t *testing.T) raceAccount {
	t.Helper()

	a := raceAccount{f: f.unrepeated(t), admin: f.issuer(t), user: f.member(t, userEmail)}

	session, _ := f.session(t, a.user)
	a.session = session.ID
	_, a.token = f.resetLink(t, a.admin, a.user)

	return a
}

// accountChange is a change of an account that may run into its deletion.
type accountChange struct {
	// prepare makes what the change needs and returns it.
	prepare func(t *testing.T, a raceAccount) func() error
	// refused is what the change returns when the deletion came first.
	refused error
	// endsSession says that the change ends the session of the user, who then cannot delete the account from it.
	endsSession bool
	// ofDisabled says that the account is disabled before the change, so its user cannot delete it unless the change
	// comes first.
	ofDisabled bool
	// deletes says that the change deletes the account itself.
	deletes bool
}

// accountChanges returns every change of an account that exists, deleting it a second time included.
func accountChanges() map[string]accountChange {
	changes := administrationChanges()
	maps.Copy(changes, ownChanges())

	return changes
}

// plainly is a change that needs no preparation.
func plainly(change func(a raceAccount) error) func(t *testing.T, a raceAccount) func() error {
	return func(_ *testing.T, a raceAccount) func() error {
		return func() error { return change(a) }
	}
}

// administrationChanges are the changes that others make to the account.
func administrationChanges() map[string]accountChange {
	ctx := context.Background()

	return map[string]accountChange{
		"issuing a reset link": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			return func() error {
				_, url, err := a.f.issueResetLink(t, a.admin, a.user)
				_, token, _ := strings.Cut(url, "#")
				registerIfAny(t, token)

				return err
			}
		}, refused: accounts.ErrUserNotFound},
		"revoking its reset link": {prepare: plainly(func(a raceAccount) error {
			return a.f.links.RevokeResetLink(ctx, a.admin, a.user, issuerClient())
		}), refused: accounts.ErrUserNotFound},
		"disabling it": {prepare: plainly(func(a raceAccount) error {
			return a.f.userAdmin().Disable(ctx, a.admin, a.user, issuerClient())
		}), refused: accounts.ErrUserNotFound, endsSession: true},
		"enabling it": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			a.f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", a.user)

			return func() error { return a.f.userAdmin().Enable(ctx, a.admin, a.user, issuerClient()) }
		}, refused: accounts.ErrUserNotFound, ofDisabled: true},
		"an administrator ending its sessions": {prepare: plainly(func(a raceAccount) error {
			return a.f.userAdmin().EndSessions(ctx, a.admin, a.user, issuerClient())
		}), refused: accounts.ErrUserNotFound, endsSession: true},
		"an administrator removing its authenticator app": {
			prepare: func(t *testing.T, a raceAccount) func() error {
				t.Helper()

				a.setUpAuthenticator(t)

				return func() error {
					_, err := a.f.userAdmin().RemoveAuthenticator(ctx, a.admin, a.user, issuerClient())

					return err //nolint:wrapcheck // compared by the test as it is
				}
			},
			refused: accounts.ErrUserNotFound, endsSession: true,
		},
		// It locks every account before it looks at the administrator's ways to sign in.
		"turning password sign-in off": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			return a.turnPasswordSignInOff(t)
		}},
		"an administrator deleting it": {prepare: plainly(func(a raceAccount) error {
			return a.f.userAdmin().Delete(ctx, a.admin, a.user, issuerClient())
		}), refused: accounts.ErrUserNotFound, endsSession: true, deletes: true},
	}
}

// turnPasswordSignInOff links the administrator to an identity provider, so that they can sign in without a password,
// and returns what has them turn password sign-in off.
func (a raceAccount) turnPasswordSignInOff(t *testing.T) func() error {
	t.Helper()

	provider := uuid.NewV7()
	a.f.exec(t, "INSERT INTO identity_providers (id, slug, display_name, issuer, client_id, enabled, created_at, "+
		"updated_at) VALUES ($1, 'switch', 'Switch', 'https://switch.example.com', 'tonesmith', true, $2, $2)",
		provider, issuedAt())
	a.f.exec(t, "INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, linked_at) "+
		"VALUES ($1, $2, $3, 'https://switch.example.com', 'admin', $4)",
		uuid.NewV7(), a.admin, provider, issuedAt())

	service := settings.NewService(settings.Config{
		DB: store.NewDB(a.f.pool), Registry: settings.Default(), Clock: a.f.clock,
		Guards: []settings.Guard{oidc.PasswordSignInGuard()},
	})

	return func() error {
		_, err := service.Put(context.Background(), settings.Actor{UserID: a.admin, Admin: true},
			settings.ScopeInstance, settings.PasswordSignInKey, json.RawMessage("false"))

		return err //nolint:wrapcheck // compared by the test as it is
	}
}

// ownChanges are the changes that the user makes, or whoever holds a password or link of theirs.
func ownChanges() map[string]accountChange {
	ctx := context.Background()
	changePassword := func(a raceAccount, session uuid.UUID) error {
		return a.f.userAccount().ChangePassword(ctx, auth.ChangePasswordInput{
			UserID: a.user, SessionID: session, CurrentPassword: goodPassword, NewPassword: newPassword,
		})
	}

	return map[string]accountChange{
		"signing in": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			signIn := a.f.signIn(t)

			return func() error {
				_, err := a.f.signInWith(t, signIn, goodPassword)

				return err
			}
		}, refused: auth.ErrInvalidCredentials},
		"signing in with a passkey": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			return a.passkeySignIn(t, a.f.passkeys(t))
		}, refused: passkey.ErrRefused},
		"signing in through a provider": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			provider := a.f.provider(t)
			provider.link(t, a.user)

			return provider.flow(t, oidc.StartInput{Intent: oidc.IntentSignIn})
		}, refused: oidc.ErrSignInRefused},
		"starting to link an identity": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			provider := a.f.provider(t)
			input := oidc.StartInput{ProviderSlug: raceSlug, Intent: oidc.IntentLink, Session: a.signedIn(t)}

			return func() error {
				_, state, err := provider.flows.Start(context.Background(), input)
				registerIfAny(t, state)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, refused: auth.ErrNoSession},
		"linking an identity": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			provider := a.f.provider(t)

			return provider.flow(t, oidc.StartInput{Intent: oidc.IntentLink, Session: a.signedIn(t)})
		}, refused: auth.ErrNoSession},
		"unlinking an identity": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			provider := a.f.provider(t)
			id := provider.link(t, a.user)
			session := *a.signedIn(t)

			return func() error { return provider.flows.Unlink(ctx, session, id, issuerClient()) }
		}, refused: auth.ErrNoSession},
		"finishing a sign-in with a code": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			_, codes := a.setUpAuthenticator(t)
			signIn := a.f.signIn(t)
			token := a.f.startSignIn(t, signIn, goodPassword)

			return func() error {
				result, err := signIn.FinishWithCode(ctx, auth.CodeSignInInput{Token: token, Code: codes[0]})
				registerIfAny(t, result.Token)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, refused: auth.ErrSignInExpired},
		"completing its reset link": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			return func() error {
				completion, err := a.f.links.CompleteLink(ctx, resetInput(a.token))
				registerIfAny(t, completion.Token)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, refused: accounts.ErrLinkGone, endsSession: true},
		"changing the password": {prepare: plainly(func(a raceAccount) error {
			return changePassword(a, a.session)
		}), refused: auth.ErrNoSession},
		"changing the password elsewhere": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			other, _ := a.f.session(t, a.user)

			return func() error { return changePassword(a, other.ID) }
		}, refused: auth.ErrNoSession, endsSession: true},
		"signing out everywhere": {prepare: plainly(func(a raceAccount) error {
			return a.f.userAccount().EndAllSessions(ctx, a.user, issuerClient())
		}), refused: auth.ErrNoSession, endsSession: true},
		"its user deleting it": {prepare: plainly(func(a raceAccount) error {
			return a.f.deleteOwn(a.user, a.session, goodPassword)
		}), refused: auth.ErrNoSession, endsSession: true, deletes: true},
		"starting to set up an authenticator app": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			authenticators := a.f.authenticators(t)

			return func() error {
				setup, err := authenticators.Start(ctx, a.user, a.session)
				registerIfAny(t, setup.Key)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, refused: auth.ErrNoSession},
		"setting up an authenticator app": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			authenticators := a.f.authenticators(t)
			code := a.startAuthenticator(t, authenticators)

			return func() error {
				codes, err := authenticators.Confirm(ctx, a.user, a.session, code, issuerClient())
				registerRecoveryCodes(t, codes)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, refused: auth.ErrNoSession},
		"removing its password": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			a.addPasskey(t)
			authenticators, _ := a.setUpAuthenticator(t)

			return func() error { return authenticators.RemovePassword(ctx, a.user, a.session, issuerClient()) }
		}, refused: auth.ErrNoSession},
		"starting to add a passkey": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			passkeys := a.f.passkeys(t)

			return func() error {
				_, err := passkeys.Start(ctx, a.user, a.session)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, refused: auth.ErrNoSession},
		"adding a passkey": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			return a.passkeyAddition(t, a.f.passkeys(t))
		}, refused: auth.ErrNoSession},
		"renaming a passkey": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			passkeys, id := a.f.passkeys(t), a.addPasskey(t)

			return func() error {
				_, err := passkeys.Rename(ctx, a.user, id, "Phone")

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, refused: auth.ErrNoSession},
		"removing a passkey": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			passkeys, id := a.f.passkeys(t), a.addPasskey(t)

			return func() error { return passkeys.Remove(ctx, a.user, a.session, id, issuerClient()) }
		}, refused: auth.ErrNoSession},
		"removing its authenticator app": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			authenticators, _ := a.setUpAuthenticator(t)

			return func() error { return authenticators.Remove(ctx, a.user, a.session, issuerClient()) }
		}, refused: auth.ErrNoSession},
		"renewing its recovery codes": {prepare: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			authenticators, _ := a.setUpAuthenticator(t)

			return func() error {
				codes, err := authenticators.RenewRecoveryCodes(ctx, a.user, a.session, issuerClient())
				registerRecoveryCodes(t, codes)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, refused: auth.ErrNoSession},
	}
}

// authenticators returns the service of the authenticator apps on the database and clock of f.
func (f *fixture) authenticators(t *testing.T) *auth.Authenticators {
	t.Helper()

	return auth.NewAuthenticators(auth.AuthenticatorsConfig{
		DB: store.NewDB(f.pool),
		Settings: settings.NewService(settings.Config{
			DB: store.NewDB(f.pool), Registry: settings.Default(), Keyring: raceKeyring(t), Clock: f.clock,
		}),
		Clock:  f.clock,
		Random: f.random,
	})
}

// startAuthenticator starts the setup of an authenticator app for the account and returns the code that confirms it.
func (a raceAccount) startAuthenticator(t *testing.T, authenticators *auth.Authenticators) string {
	t.Helper()

	setup, err := authenticators.Start(t.Context(), a.user, a.session)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	testutil.RegisterSecret(t, setup.Key)

	code, err := totp.GenerateCode(setup.Key, a.f.clock.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	return code
}

// passkeys returns the service of the passkeys on the database and clock of f.
func (f *fixture) passkeys(t *testing.T) *passkey.Passkeys {
	t.Helper()

	passkeys, err := passkey.New(passkey.Config{
		DB:       store.NewDB(f.pool),
		Sessions: f.sessions,
		Settings: settings.NewService(settings.Config{
			DB: store.NewDB(f.pool), Registry: settings.Default(), Clock: f.clock,
		}),
		PublicURL: "https://tonesmith.example.com", Clock: f.clock, Random: f.random,
	})
	if err != nil {
		t.Fatalf("passkey.New: %v", err)
	}

	return passkeys
}

// passkeyAddition starts to add a passkey to the account and returns what finishes it with the answer of a device.
func (a raceAccount) passkeyAddition(t *testing.T, passkeys *passkey.Passkeys) func() error {
	t.Helper()

	ceremony, err := passkeys.Start(t.Context(), a.user, a.session)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	options, err := virtualwebauthn.ParseAttestationOptions(string(ceremony.Options))
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}

	answer := virtualwebauthn.CreateAttestationResponse(
		virtualwebauthn.RelyingParty{ID: "tonesmith.example.com", Origin: "https://tonesmith.example.com"},
		virtualwebauthn.NewAuthenticator(), virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2), *options,
	)

	return func() error {
		_, err := passkeys.Finish(context.Background(), passkey.FinishInput{
			UserID: a.user, SessionID: a.session, CeremonyID: ceremony.ID, Credential: []byte(answer),
			Name: "Laptop", Client: issuerClient(),
		})

		return err //nolint:wrapcheck // compared by the test as it is
	}
}

// passkeySignIn gives the account a passkey, starts a sign-in with it and returns what finishes it.
func (a raceAccount) passkeySignIn(t *testing.T, passkeys *passkey.Passkeys) func() error {
	t.Helper()

	rp := virtualwebauthn.RelyingParty{ID: "tonesmith.example.com", Origin: "https://tonesmith.example.com"}
	authenticator := virtualwebauthn.NewAuthenticatorWithOptions(
		virtualwebauthn.AuthenticatorOptions{UserHandle: a.user[:]},
	)
	credential := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)

	addition, err := passkeys.Start(t.Context(), a.user, a.session)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	creation, err := virtualwebauthn.ParseAttestationOptions(string(addition.Options))
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}

	_, err = passkeys.Finish(t.Context(), passkey.FinishInput{
		UserID: a.user, SessionID: a.session, CeremonyID: addition.ID, Name: "Laptop", Client: issuerClient(),
		Credential: []byte(virtualwebauthn.CreateAttestationResponse(rp, authenticator, credential, *creation)),
	})
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	ceremony, err := passkeys.StartSignIn(t.Context(), issuerClient())
	if err != nil {
		t.Fatalf("StartSignIn: %v", err)
	}

	assertion, err := virtualwebauthn.ParseAssertionOptions(string(ceremony.Options))
	if err != nil {
		t.Fatalf("ParseAssertionOptions: %v", err)
	}

	answer := virtualwebauthn.CreateAssertionResponse(rp, authenticator, credential, *assertion)

	return func() error {
		result, err := passkeys.FinishSignIn(context.Background(), passkey.SignInInput{
			CeremonyID: ceremony.ID, Credential: []byte(answer), Client: issuerClient(),
		})
		registerIfAny(t, result.Token)

		return err //nolint:wrapcheck // compared by the test as it is
	}
}

// addPasskey gives the account a passkey, another way to sign in than its password, and returns its ID.
func (a raceAccount) addPasskey(t *testing.T) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	a.f.exec(t, `INSERT INTO passkeys (id, user_id, credential_id, credential, name, created_at)
		VALUES ($1, $2, $3, '{}', 'Laptop', $4)`, id, a.user, id[:], a.f.clock.Now())

	return id
}

// setUpAuthenticator gives the account a confirmed authenticator app and returns the service of it and the recovery
// codes.
func (a raceAccount) setUpAuthenticator(t *testing.T) (*auth.Authenticators, []string) {
	t.Helper()

	authenticators := a.f.authenticators(t)
	code := a.startAuthenticator(t, authenticators)

	codes, err := authenticators.Confirm(t.Context(), a.user, a.session, code, issuerClient())
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}

	registerRecoveryCodes(t, codes)

	return authenticators, codes
}

// registerRecoveryCodes registers recovery codes with the leak audit, as shown and as they are hashed.
func registerRecoveryCodes(t *testing.T, codes []string) {
	t.Helper()

	for _, code := range codes {
		testutil.RegisterSecret(t, code, strings.ReplaceAll(code, "-", ""))
	}
}

// Every change of an account but signing out takes the account's row first, as deleting it does, so whichever comes
// first, both finish
// and nothing of the deleted account remains. A change that ends the user's session and comes first leaves the user
// unable to delete the account from it.
func TestADeletionRacingAChangeOfTheAccountLeavesNothing(t *testing.T) {
	t.Parallel()

	for way, remover := range removals() {
		for name, change := range accountChanges() {
			for _, deletionFirst := range []bool{false, true} {
				order := map[bool]string{false: "the change first", true: "the deletion first"}[deletionFirst]

				t.Run(way+", "+name+", "+order, func(t *testing.T) {
					t.Parallel()

					raceDeletion(t, remover, change, deletionFirst)
				})
			}
		}
	}
}

// raceDeletion runs the deletion by remover and change at once, and requires what their order calls for.
func raceDeletion(t *testing.T, remover removal, change accountChange, deletionFirst bool) {
	t.Helper()

	f := newFixture(t)
	a := f.raceAccount(t)
	remove := remover.prepare(t, a.f, a.admin, a.user)
	act := change.prepare(t, a)

	var changed, removed error

	if deletionFirst {
		removed, changed = f.inTurn(t, a.user, remove, act)
	} else {
		changed, removed = f.inTurn(t, a.user, act, remove)
	}

	wantChanged, wantRemoved := raceOutcome(remover, change, deletionFirst)
	if deletionFirst && change.ofDisabled && !remover.byAdmin {
		wantChanged, wantRemoved = nil, auth.ErrNoSession
	}

	if !errors.Is(changed, wantChanged) {
		t.Errorf("the change: %v, want %v", changed, wantChanged)
	}

	if !errors.Is(removed, wantRemoved) {
		t.Errorf("deleting the account: %v, want %v", removed, wantRemoved)
	}

	if wantRemoved == nil || change.deletes {
		f.requireNothingLeft(t, a.user, userEmail)
	} else {
		f.requireRefusedDeletion(t, remover, a.user)
	}
}

// raceOutcome returns what the change and the deletion by remover are to return when run in that order.
func raceOutcome(remover removal, change accountChange, deletionFirst bool) (changed, removed error) {
	// The user can delete only from a session that is still there.
	lostSession := !remover.byAdmin && change.endsSession

	switch {
	case deletionFirst:
		return change.refused, nil
	case lostSession:
		return nil, auth.ErrNoSession
	case change.deletes:
		return nil, remover.gone
	default:
		return nil, nil
	}
}

// requireRefusedDeletion fails unless the account user is still there and no deletion by remover is on record.
func (f *fixture) requireRefusedDeletion(t *testing.T, remover removal, user uuid.UUID) {
	t.Helper()

	if n := f.count(t, "SELECT count(*) FROM users WHERE id = $1", user); n != 1 {
		t.Error("the account is gone although its deletion was refused")
	}

	if events := f.eventsOfKind(t, remover.kind); len(events) != 0 {
		t.Errorf("a refused deletion recorded %+v", events)
	}
}

// raceHolding runs first and then second while both wait for the rows that the statement hold locks, lets them go on
// and returns their errors.
func (f *fixture) raceHolding(t *testing.T, hold string, arg any, first, second func() error) (error, error) {
	t.Helper()

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()

	tag, err := holder.Exec(t.Context(), hold, arg)
	if err != nil || tag.RowsAffected() == 0 {
		t.Fatalf("locking: %d rows, %v", tag.RowsAffected(), err)
	}

	firstResult, secondResult := make(chan error, 1), make(chan error, 1)

	go func() { firstResult <- first() }()

	f.waitForLockWaits(t, 1)

	go func() { secondResult <- second() }()

	f.waitForLockWaits(t, 2)

	if err = holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	return <-firstResult, <-secondResult
}

// A link for the address of the account, left open, ends with the account: a completion under way neither deadlocks
// with the deletion nor brings the account back.
func TestADeletionRacingTheCompletionOfALeftoverLinkDoesNotBringTheAccountBack(t *testing.T) {
	t.Parallel()

	for name, deletionFirst := range map[string]bool{"the completion first": false, "the deletion first": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			admin := f.issuer(t)
			_, token := f.issue(t, opsEmail)
			ops := f.createUser(t, opsEmail)
			other := f.unrepeated(t)

			complete := func() error {
				_, err := other.links.CompleteLink(context.Background(), completeInput(token))

				return err //nolint:wrapcheck // compared by the test as it is
			}
			remove := func() error {
				return other.userAdmin().Delete(context.Background(), admin, ops, issuerClient())
			}

			const hold = "SELECT 1 FROM one_time_links WHERE email = $1 FOR UPDATE"

			var completed, removed error

			want := accounts.ErrAccountExists
			if deletionFirst {
				removed, completed = f.raceHolding(t, hold, opsEmail, remove, complete)
				want = accounts.ErrLinkGone
			} else {
				completed, removed = f.raceHolding(t, hold, opsEmail, complete, remove)
			}

			if removed != nil || !errors.Is(completed, want) {
				t.Errorf("deletion = %v, completion = %v; want nil and %v", removed, completed, want)
			}

			if n := f.count(t, "SELECT count(*) FROM users WHERE email = $1", opsEmail); n != 0 {
				t.Error("the deleted account is there again")
			}
		})
	}
}

// The event of a revocation holds the invited address; a deletion that runs into it empties that one too.
func TestADeletionRacingTheRevocationOfALeftoverInviteEmptiesItsEventToo(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	admin := f.issuer(t)
	link, _ := f.invite(t, admin, userEmail)
	user := f.createUser(t, userEmail)
	other := f.unrepeated(t)

	revoked, removed := f.raceHolding(t, "SELECT 1 FROM one_time_links WHERE id = $1 FOR UPDATE", link.ID,
		func() error { return other.links.RevokeInvite(context.Background(), admin, link.ID, issuerClient()) },
		func() error { return other.userAdmin().Delete(context.Background(), admin, user, issuerClient()) })
	if revoked != nil || removed != nil {
		t.Fatalf("revocation = %v, deletion = %v", revoked, removed)
	}

	if n := f.eventsNaming(t, userEmail); n != 0 {
		t.Errorf("%d events hold the address", n)
	}
}

// What the account that is deleted does itself takes its rows in the other order: the row it changes first, and the
// account only for its event. PostgreSQL ends one of the two transactions, that one is repeated, and both finish.
func TestWhatAUserDoesWhileTheirAccountIsDeletedFinishes(t *testing.T) {
	t.Parallel()

	const lockSessions = "SELECT 1 FROM sessions WHERE user_id = $1 FOR UPDATE"

	type actor struct {
		f               *fixture
		id, member, ops uuid.UUID
		session, invite uuid.UUID
	}

	tests := map[string]struct {
		hold string // locks the rows that the request changes
		act  func(a actor) error
		kind string
	}{
		"revoking an invite they issued": {
			"SELECT 1 FROM one_time_links WHERE issued_by = $1 AND purpose = 'invite' FOR UPDATE",
			func(a actor) error {
				return a.f.links.RevokeInvite(context.Background(), a.id, a.invite, issuerClient())
			},
			"invite_revoked",
		},
		"signing out": {
			lockSessions,
			func(a actor) error {
				return a.f.sessions.SignOut(context.Background(), a.id, a.session, issuerClient())
			},
			"signed_out",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			a := actor{f: f, id: f.issuer(t), ops: f.createUser(t, opsEmail)}

			session, token, err := f.sessions.Create(t.Context(), a.id, auth.ClientInfo{})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}

			testutil.RegisterSecret(t, token)
			a.session = session.ID
			link, _ := f.invite(t, a.id, inviteeEmail)
			a.invite = link.ID

			acted, removed := f.raceHolding(t, tc.hold, a.id,
				func() error { return tc.act(a) },
				func() error { return f.userAdmin().Delete(context.Background(), a.ops, a.id, issuerClient()) })
			if removed != nil {
				t.Errorf("deleting the account: %v", removed)
			}

			want := 1

			switch {
			case errors.Is(acted, auth.ErrNoSession):
				want = 0
			case acted != nil:
				t.Errorf("the request: %v, want it done, or refused because the session ended", acted)
			}

			if events := f.eventsOfKind(t, tc.kind); len(events) != want {
				t.Errorf("%d %s events after the request returned %v, want %d", len(events), tc.kind, acted, want)
			}

			if n := f.count(t, "SELECT count(*) FROM users WHERE id = $1", a.id); n != 0 {
				t.Error("the account is still there")
			}
		})
	}
}

const removingThePassword = "removing the password"

// After the account come its sessions, then its links and credentials: whoever waits for the sessions holds none of
// those yet.
func TestAChangeOfAnAccountLocksItsSessionsBeforeItsLinks(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(t *testing.T, a raceAccount) func() error{
		"disabling": plainly(func(a raceAccount) error {
			return a.f.userAdmin().Disable(context.Background(), a.admin, a.user, issuerClient())
		}),
		"completing a reset link": plainly(func(a raceAccount) error {
			completion, err := a.f.links.CompleteLink(context.Background(), resetInput(a.token))
			registerIfAny(t, completion.Token)

			return err //nolint:wrapcheck // reported by the test as it is
		}),
		"deleting": plainly(func(a raceAccount) error {
			return a.f.userAdmin().Delete(context.Background(), a.admin, a.user, issuerClient())
		}),
		"deleting one's own": plainly(func(a raceAccount) error {
			return a.f.deleteOwn(a.user, a.session, goodPassword)
		}),
		"removing the authenticator app": func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			a.setUpAuthenticator(t)

			return func() error {
				_, err := a.f.userAdmin().RemoveAuthenticator(context.Background(), a.admin, a.user, issuerClient())

				return err //nolint:wrapcheck // reported by the test as it is
			}
		},
		removingThePassword: func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			a.addPasskey(t)
			authenticators, _ := a.setUpAuthenticator(t)
			a.f.session(t, a.user) // another session, for the removal to end

			return func() error {
				return authenticators.RemovePassword(context.Background(), a.user, a.session, issuerClient())
			}
		},
		"adding a passkey": func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			return a.passkeyAddition(t, a.f.passkeys(t))
		},
		"linking an identity": func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			provider := a.f.provider(t)

			return provider.flow(t, oidc.StartInput{Intent: oidc.IntentLink, Session: a.signedIn(t)})
		},
		"unlinking an identity": func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			provider := a.f.provider(t)
			id := provider.link(t, a.user)
			session := *a.signedIn(t)

			return func() error {
				return provider.flows.Unlink(context.Background(), session, id, issuerClient())
			}
		},
		"removing a passkey": func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			passkeys, id := a.f.passkeys(t), a.addPasskey(t)

			return func() error {
				return passkeys.Remove(context.Background(), a.user, a.session, id, issuerClient())
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			a := f.raceAccount(t)
			act := change(t, a)

			holder, err := f.pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			defer func() { _ = holder.Rollback(context.Background()) }()

			// The removal of the password locks the session it is asked from first, to see how recent its sign-in is,
			// so
			// there the others are held.
			var free uuid.UUID
			if name == removingThePassword {
				free = a.session
			}

			_, err = holder.Exec(t.Context(), "SELECT 1 FROM sessions WHERE user_id = $1 AND id <> $2 FOR UPDATE",
				a.user, free)
			if err != nil {
				t.Fatalf("locking the sessions: %v", err)
			}

			result := make(chan error, 1)

			go func() { result <- act() }()

			f.waitForLockWaits(t, 1)

			// None of these is locked yet: NOWAIT fails on a row that is.
			for what, query := range map[string]string{
				"the link":              "SELECT 1 FROM one_time_links WHERE user_id = $1 FOR UPDATE NOWAIT",
				"the authenticator app": "SELECT 1 FROM authenticators WHERE user_id = $1 FOR UPDATE NOWAIT",
				"the password":          "SELECT 1 FROM password_credentials WHERE user_id = $1 FOR UPDATE NOWAIT",
				"the passkey":           "SELECT 1 FROM passkeys WHERE user_id = $1 FOR UPDATE NOWAIT",
				"the identity":          "SELECT 1 FROM external_identities WHERE user_id = $1 FOR UPDATE NOWAIT",
			} {
				if _, err = f.pool.Exec(t.Context(), query, a.user); err != nil {
					t.Errorf("%s is locked while the sessions are waited for: %v", what, err)
				}
			}

			if err = holder.Rollback(t.Context()); err != nil {
				t.Fatalf("Rollback: %v", err)
			}

			if err = <-result; err != nil {
				t.Errorf("%s: %v", name, err)
			}
		})
	}
}

func TestListSaysWhichAccountsHaveAnAuthenticator(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	confirmed := f.createUser(t, "confirmed@example.com")
	waiting := f.createUser(t, "waiting@example.com")
	f.createUser(t, "none@example.com")

	f.exec(t, "INSERT INTO authenticators (user_id, created_at, confirmed_at) VALUES ($1, $2, $2)",
		confirmed, f.clock.Now())
	f.exec(t, "INSERT INTO authenticators (user_id, created_at) VALUES ($1, $2)", waiting, f.clock.Now())

	list, err := f.userAdmin().List(t.Context())
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	got := map[string]bool{}
	for _, account := range list {
		got[account.Email] = account.HasAuthenticator
	}

	want := map[string]bool{
		"confirmed@example.com": true, "waiting@example.com": false, "none@example.com": false,
	}
	if !maps.Equal(got, want) {
		t.Errorf("accounts with an authenticator = %v, want %v", got, want)
	}
}

// raceKeyring returns a keyring with one made-up key.
func raceKeyring(t *testing.T) *secrets.Keyring {
	t.Helper()

	encryptionKey := config.EncryptionKey{ID: "k1", Key: bytes.Repeat([]byte{7}, 32)}
	testutil.RegisterEncryptionKeys(t, encryptionKey)

	keyring, err := secrets.NewKeyring([]config.EncryptionKey{encryptionKey}, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	return keyring
}
