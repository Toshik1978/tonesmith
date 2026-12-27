package accounts_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what an administrator does to accounts: list, disable, enable, end sessions and delete,
// with the last active administrator kept and a deleted person's address gone from the records (001/FR-011,
// 001/FR-039, 001/FR-040, 001/FR-041, 001/FR-042, 001/FR-052).

const opsEmail = "ops@example.com"

// userAdmin returns the user administration of the fixture's database and clock, with the fixture's administrators.
func (f *fixture) userAdmin() *accounts.UserAdmin {
	return accounts.NewUserAdmin(accounts.UserAdminConfig{
		DB:     store.NewDB(f.pool),
		Admins: accounts.NewAdmins([]string{adminEmail, opsEmail}),
		Clock:  f.clock,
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

	for name, err := range map[string]error{
		"Disable":     service.Disable(t.Context(), admin, unknown, issuerClient()),
		"Enable":      service.Enable(t.Context(), admin, unknown, issuerClient()),
		"EndSessions": service.EndSessions(t.Context(), admin, unknown, issuerClient()),
		"Delete":      service.Delete(t.Context(), admin, unknown, issuerClient()),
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

	_, _, linkErr := f.links.IssueResetLink(t.Context(), admin, admin, issuerClient())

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

// Two administrators act on each other at the same moment: exactly one is refused, and one stays active.
func TestAdministratorsRacingEachOtherLeaveOneActive(t *testing.T) {
	t.Parallel()

	type action func(s *accounts.UserAdmin, actor, id uuid.UUID) error

	disable := func(s *accounts.UserAdmin, actor, id uuid.UUID) error {
		return s.Disable(context.Background(), actor, id, issuerClient())
	}
	remove := func(s *accounts.UserAdmin, actor, id uuid.UUID) error {
		return s.Delete(context.Background(), actor, id, issuerClient())
	}

	for name, pair := range map[string][2]action{
		"both disable":              {disable, disable},
		"both delete":               {remove, remove},
		"one deletes, one disables": {remove, disable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			service := f.userAdmin()

			for round := range 10 {
				f.exec(t, "DELETE FROM users")
				admin := f.createUser(t, adminEmail)
				ops := f.createUser(t, opsEmail)

				var (
					results [2]error
					start   = make(chan struct{})
					done    sync.WaitGroup
				)

				for i, ids := range [2][2]uuid.UUID{{admin, ops}, {ops, admin}} {
					done.Go(func() {
						<-start

						results[i] = pair[i](service, ids[0], ids[1])
					})
				}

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

// ownRows counts the rows that belong to userID or to the address email.
func (f *fixture) ownRows(t *testing.T, userID uuid.UUID, email string) int {
	t.Helper()

	return f.count(t, `SELECT
		(SELECT count(*) FROM users WHERE id = $1)
		+ (SELECT count(*) FROM password_credentials WHERE user_id = $1)
		+ (SELECT count(*) FROM sessions WHERE user_id = $1)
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

func TestDeleteRemovesEverythingOfThePersonAndEmptiesTheirAddressInTheEvents(t *testing.T) {
	t.Parallel()

	const keptEmail = "keeper@example.com"

	f := newFixture(t)
	admin := f.issuer(t)
	keeper := f.history(t, admin, keptEmail)
	user := f.history(t, admin, userEmail)
	// An invite the user issued goes with them.
	_, issued := f.invite(t, user, inviteeEmail)
	kept, keptNaming := f.ownRows(t, keeper, keptEmail), f.eventsNaming(t, keptEmail)

	if f.eventsNaming(t, userEmail) == 0 || f.ownRows(t, user, userEmail) < 6 {
		t.Fatal("the history left too little to prove anything")
	}

	events := len(f.events(t))
	f.clock.Advance(time.Hour)

	if err := f.userAdmin().Delete(t.Context(), admin, user, issuerClient()); err != nil {
		t.Fatalf("Delete: %v", err)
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

	f.requireDeletionRecorded(t, admin, user)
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

// requireDeletionRecorded fails unless there is one user_deleted event by admin that names user, who is
// gone.
func (f *fixture) requireDeletionRecorded(t *testing.T, admin, user uuid.UUID) {
	t.Helper()

	want := storedEvent{
		Kind: "user_deleted", HasActor: true, HasTarget: true, Detail: "{}",
		OccurredAt: issuedAt().Add(time.Hour),
	}
	if got := f.eventsOfKind(t, "user_deleted"); len(got) != 1 || got[0] != want {
		t.Errorf("user_deleted events = %+v, want only %+v", got, want)
	}

	n := f.count(t, "SELECT count(*) FROM security_events WHERE kind = 'user_deleted' AND actor_user_id = $1 "+
		"AND target_user_id = $2 AND ip = $3", admin, user, issuerClient().IP)
	if n != 1 {
		t.Error("the deletion event does not name the administrator and their client")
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

	config := f.pool.Config()
	maps.Copy(config.ConnConfig.RuntimeParams, parameters)

	pool, err := pgxpool.NewWithConfig(context.Background(), config)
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
	token       string
}

func (f *fixture) raceAccount(t *testing.T) raceAccount {
	t.Helper()

	a := raceAccount{f: f.unrepeated(t), admin: f.issuer(t), user: f.member(t, userEmail)}

	f.sessionFor(t, a.user)
	_, a.token = f.resetLink(t, a.admin, a.user)

	return a
}

// accountChange is a change of an account that may run into its deletion.
type accountChange struct {
	// prepare makes what the change needs and returns it.
	prepare func(t *testing.T, a raceAccount) func() error
	// refused is what the change returns when the deletion came first.
	refused error
}

// accountChanges returns every change of an account that exists, deleting it a second time included.
func accountChanges() map[string]accountChange {
	return map[string]accountChange{
		"signing in": {func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			signIn := a.f.signIn(t)

			return func() error {
				_, err := a.f.signInWith(t, signIn, goodPassword)

				return err
			}
		}, auth.ErrInvalidCredentials},
		"completing its reset link": {func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			return func() error {
				completion, err := a.f.links.CompleteLink(context.Background(), resetInput(a.token))
				registerIfAny(t, completion.Token)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, accounts.ErrLinkGone},
		"issuing a reset link": {func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			return func() error {
				_, url, err := a.f.links.IssueResetLink(context.Background(), a.admin, a.user, issuerClient())
				_, token, _ := strings.Cut(url, "#")
				registerIfAny(t, token)

				return err //nolint:wrapcheck // compared by the test as it is
			}
		}, accounts.ErrUserNotFound},
		"revoking its reset link": {func(_ *testing.T, a raceAccount) func() error {
			return func() error {
				return a.f.links.RevokeResetLink(context.Background(), a.admin, a.user, issuerClient())
			}
		}, accounts.ErrUserNotFound},
		"disabling it": {func(_ *testing.T, a raceAccount) func() error {
			return func() error {
				return a.f.userAdmin().Disable(context.Background(), a.admin, a.user, issuerClient())
			}
		}, accounts.ErrUserNotFound},
		"enabling it": {func(t *testing.T, a raceAccount) func() error {
			t.Helper()

			a.f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", a.user)

			return func() error {
				return a.f.userAdmin().Enable(context.Background(), a.admin, a.user, issuerClient())
			}
		}, accounts.ErrUserNotFound},
		"ending its sessions": {func(_ *testing.T, a raceAccount) func() error {
			return func() error {
				return a.f.userAdmin().EndSessions(context.Background(), a.admin, a.user, issuerClient())
			}
		}, accounts.ErrUserNotFound},
		"deleting it too": {func(_ *testing.T, a raceAccount) func() error {
			return func() error {
				return a.f.userAdmin().Delete(context.Background(), a.admin, a.user, issuerClient())
			}
		}, accounts.ErrUserNotFound},
	}
}

// Every change of an account takes the account's row first, as deleting it does, so whichever comes first, both finish
// and nothing of the deleted account remains.
func TestADeletionRacingAChangeOfTheAccountLeavesNothing(t *testing.T) {
	t.Parallel()

	for name, tc := range accountChanges() {
		for _, deletionFirst := range []bool{false, true} {
			order := map[bool]string{false: "the change first", true: "the deletion first"}[deletionFirst]

			t.Run(name+", "+order, func(t *testing.T) {
				t.Parallel()

				f := newFixture(t)
				a := f.raceAccount(t)
				change := tc.prepare(t, a)
				remove := func() error {
					return a.f.userAdmin().Delete(context.Background(), a.admin, a.user, issuerClient())
				}

				var changed, removed, want error

				if deletionFirst {
					removed, changed = f.inTurn(t, a.user, remove, change)
					want = tc.refused
				} else {
					changed, removed = f.inTurn(t, a.user, change, remove)
				}

				// Of two deletions, the one that comes second finds nothing.
				if name == "deleting it too" && !deletionFirst {
					if !errors.Is(removed, accounts.ErrUserNotFound) {
						t.Errorf("the second deletion: %v, want ErrUserNotFound", removed)
					}
				} else if removed != nil {
					t.Errorf("deleting the account: %v", removed)
				}

				if !errors.Is(changed, want) {
					t.Errorf("%s = %v, want %v", name, changed, want)
				}

				f.requireNothingLeft(t, a.user, userEmail)
			})
		}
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

// After the account come its sessions, then its links and credentials: whoever waits for the sessions holds no link
// yet.
func TestAChangeOfAnAccountLocksItsSessionsBeforeItsLinks(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(a raceAccount) error{
		"disabling": func(a raceAccount) error {
			return a.f.userAdmin().Disable(context.Background(), a.admin, a.user, issuerClient())
		},
		"completing a reset link": func(a raceAccount) error {
			completion, err := a.f.links.CompleteLink(context.Background(), resetInput(a.token))
			registerIfAny(t, completion.Token)

			return err //nolint:wrapcheck // reported by the test as it is
		},
		"deleting": func(a raceAccount) error {
			return a.f.userAdmin().Delete(context.Background(), a.admin, a.user, issuerClient())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			a := f.raceAccount(t)

			holder, err := f.pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			defer func() { _ = holder.Rollback(context.Background()) }()

			_, err = holder.Exec(t.Context(), "SELECT 1 FROM sessions WHERE user_id = $1 FOR UPDATE", a.user)
			if err != nil {
				t.Fatalf("locking the sessions: %v", err)
			}

			result := make(chan error, 1)

			go func() { result <- change(a) }()

			f.waitForLockWaits(t, 1)

			_, err = f.pool.Exec(
				t.Context(),
				"SELECT 1 FROM one_time_links WHERE user_id = $1 FOR UPDATE NOWAIT",
				a.user,
			)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("the link is locked while the sessions are waited for: %v", err)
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
