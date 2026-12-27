package auth_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	newPassword = "a brand new passphrase"
	bobEmail    = "bob@example.com"
	accountIP   = "192.0.2.40"
	otherIP     = "198.51.100.3"
)

// The tests in this file prove what users do to the security of their own account: they see their sessions and sign out
// everywhere (001/FR-012), a changed password ends their other sessions (001/FR-013), a sensitive action needs their
// password or a sign-in within the last five minutes (001/FR-014), and a wrong current password counts like a failed
// sign-in (001/FR-009).

// accountFixture is the account service on a sign-in fixture, so that both share the throttle and the sessions.
type accountFixture struct {
	*signInFixture

	account *auth.Account
}

func newAccountFixture(t *testing.T) *accountFixture {
	t.Helper()

	f := newSignInFixture(t)

	return &accountFixture{signInFixture: f, account: f.accountWith(t, f.hasher)}
}

// accountWith returns an account service on the database and clock of f that hashes with hasher.
func (f *signInFixture) accountWith(t *testing.T, hasher *auth.Hasher) *auth.Account {
	t.Helper()

	policy, err := auth.NewPasswordPolicy()
	if err != nil {
		t.Fatalf("NewPasswordPolicy: %v", err)
	}

	testutil.RegisterSecret(t, newPassword)

	return auth.NewAccount(auth.AccountConfig{
		DB:       store.NewDB(f.pool),
		Hasher:   hasher,
		Policy:   policy,
		Throttle: auth.NewThrottle(store.NewDB(f.pool), f.clock, nil),
		Clock:    f.clock,
	})
}

// signedIn creates a session of userID used from ip.
func (f *accountFixture) signedIn(t *testing.T, userID uuid.UUID, ip string) auth.Session {
	t.Helper()

	session, token, err := f.sessions.Create(context.Background(), userID, clientAt(ip))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return session
}

func (f *accountFixture) changePassword(userID uuid.UUID, session auth.Session, current, next string) error {
	return f.account.ChangePassword( //nolint:wrapcheck // the tests match the sentinels
		context.Background(), auth.ChangePasswordInput{
			UserID: userID, SessionID: session.ID, CurrentPassword: current, NewPassword: next,
			Client: clientAt(accountIP),
		},
	)
}

func (f *accountFixture) reconfirm(userID uuid.UUID, session auth.Session, password string) (
	auth.Reconfirmation, error,
) {
	return f.account.Reconfirm( //nolint:wrapcheck // the tests match the sentinels
		context.Background(), auth.ReconfirmInput{
			UserID: userID, SessionID: session.ID, Password: password, Client: clientAt(accountIP),
		},
	)
}

// complete completes reconfirmation in a transaction of its own, as the action it confirms does.
func (f *accountFixture) complete(t *testing.T, reconfirmation auth.Reconfirmation) error {
	t.Helper()

	return store.NewDB(f.pool).InTx(t.Context(), func(tx store.Tx) error { //nolint:wrapcheck // as above
		return reconfirmation.CompleteIn(t.Context(), tx)
	})
}

// sessionIDs returns the IDs of userID's stored sessions.
func (f *accountFixture) sessionIDs(t *testing.T, userID uuid.UUID) map[uuid.UUID]bool {
	t.Helper()

	rows, err := f.pool.Query(context.Background(), "SELECT id FROM sessions WHERE user_id = $1", userID)
	if err != nil {
		t.Fatalf("listing the sessions: %v", err)
	}

	listed, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatalf("listing the sessions: %v", err)
	}

	ids := map[uuid.UUID]bool{}
	for _, id := range listed {
		ids[id] = true
	}

	return ids
}

// requirePassword fails unless password is the stored password of userID.
func (f *accountFixture) requirePassword(t *testing.T, userID uuid.UUID, password string) {
	t.Helper()

	hash, _ := f.credential(t, userID)

	ok, err := f.hasher.Verify(t.Context(), password, hash)
	if err != nil || !ok {
		t.Errorf("the stored password of %v is not the expected one (%v)", userID, err)
	}
}

// requireNoPassword fails unless userID has no stored password.
func (f *accountFixture) requireNoPassword(t *testing.T, userID uuid.UUID) {
	t.Helper()

	var n int

	err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM password_credentials WHERE user_id = $1",
		userID).Scan(&n)
	if err != nil {
		t.Fatalf("counting the credentials: %v", err)
	}

	if n != 0 {
		t.Error("a password was stored")
	}
}

// requireUnchanged fails unless ada still has adaPassword, her other session and no password_changed event.
func (f *accountFixture) requireUnchanged(t *testing.T, ada uuid.UUID, other auth.Session) {
	t.Helper()

	f.requirePassword(t, ada, adaPassword)

	if !f.sessionIDs(t, ada)[other.ID] {
		t.Error("a refused change ended the other session")
	}

	if events := f.eventsOf(t, "password_changed"); len(events) != 0 {
		t.Errorf("a refused change recorded %+v", events)
	}
}

// requireEvents fails unless the security events are exactly want.
func (f *accountFixture) requireEvents(t *testing.T, want ...signInEvent) {
	t.Helper()

	if got := f.events(t); !slices.Equal(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
}

// requireNotCounted fails unless no failure is counted against ada or the address of the requests.
func (f *accountFixture) requireNotCounted(t *testing.T) {
	t.Helper()

	if a, s := f.failures(t, auth.AccountBucket(adaEmail)), f.failures(t, "ip:"+accountIP); a != 0 || s != 0 {
		t.Errorf("failures counted = %d (account), %d (source); want none", a, s)
	}
}

// wrongCurrentPassword is the event of a wrong current password of userID at the time of the fake clock's start.
func wrongCurrentPassword(userID uuid.UUID) signInEvent {
	return signInEvent{
		Kind: "sign_in_failed", Target: userID, IP: accountIP, OccurredAt: attemptedAt(),
		Detail: `{"method": "password", "reason": "wrong_current_password"}`,
	}
}

func TestChangePasswordReplacesThePasswordAndEndsTheOtherSessions(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	bob := f.createUser(t, bobEmail, adaPassword, f.hasher)
	current := f.signedIn(t, ada, accountIP)
	other := f.signedIn(t, ada, otherIP)
	bobs := f.signedIn(t, bob, otherIP)

	f.clock.Advance(time.Hour)

	if err := f.changePassword(ada, current, adaPassword, newPassword); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}

	f.requirePassword(t, ada, newPassword)
	f.requirePassword(t, bob, adaPassword)
	f.requireNotCounted(t)

	if ids := f.sessionIDs(t, ada); len(ids) != 1 || !ids[current.ID] || ids[other.ID] {
		t.Errorf("ada's sessions = %v, want only the current one %v", ids, current.ID)
	}

	if !f.sessionIDs(t, bob)[bobs.ID] {
		t.Error("another user's session was ended")
	}

	// Giving the current password is no sign-in: it does not open the window for sensitive actions again.
	var authenticatedAt time.Time

	err := f.pool.QueryRow(context.Background(), "SELECT authenticated_at FROM sessions WHERE id = $1", current.ID).
		Scan(&authenticatedAt)
	if err != nil || !authenticatedAt.Equal(attemptedAt()) {
		t.Errorf("authenticated_at = %v (%v), want the time of the sign-in", authenticatedAt, err)
	}

	want := signInEvent{
		Kind: "password_changed", Actor: ada, Target: ada, IP: accountIP, OccurredAt: attemptedAt().Add(time.Hour),
		Detail: "{}",
	}
	if got := f.lastEvent(t); got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}

	f.requireSignedIn(t, adaEmail, newPassword, accountIP)
}

func TestChangePasswordRefusesWithoutCountingWhatIsNoGuess(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	current := f.signedIn(t, ada, accountIP)
	other := f.signedIn(t, ada, otherIP)

	for name, tt := range map[string]struct {
		current, next string
		want          error
	}{
		"no current password": {"", newPassword, auth.ErrCurrentPasswordRequired},
		"a current password that no account can have": {
			strings.Repeat("x", auth.MaxPasswordLength+1), newPassword, auth.ErrWrongCurrentPassword,
		},
		"a common new password":               {adaPassword, "unbelievable", auth.ErrPasswordTooCommon},
		"a common one with a wrong current":   {wrongPassword, "unbelievable", auth.ErrPasswordTooCommon},
		"a short new password with a current": {adaPassword, "short", auth.ErrPasswordTooShort},
	} {
		if err := f.changePassword(ada, current, tt.current, tt.next); !errors.Is(err, tt.want) {
			t.Errorf("ChangePassword with %s = %v, want %v", name, err, tt.want)
		}
	}

	f.requireUnchanged(t, ada, other)
	f.requireNotCounted(t)

	if events := f.events(t); len(events) != 0 {
		t.Errorf("events = %+v, want none", events)
	}
}

// requireGuessesAndOneRefusal fails unless the events are n wrong current passwords of userID and then one refusal,
// however often the block refused.
func (f *accountFixture) requireGuessesAndOneRefusal(t *testing.T, userID uuid.UUID, n int) {
	t.Helper()

	events := f.events(t)
	if len(events) != n+1 {
		t.Fatalf("events = %+v, want %d", events, n+1)
	}

	for _, event := range events[:n] {
		if event != wrongCurrentPassword(userID) {
			t.Errorf("event = %+v, want %+v", event, wrongCurrentPassword(userID))
		}
	}

	if got := f.failedEvents(t, "throttled"); got != 1 {
		t.Errorf("throttled events = %d, want 1", got)
	}
}

func TestAWrongCurrentPasswordIsAFailedSignIn(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	current := f.signedIn(t, ada, accountIP)
	other := f.signedIn(t, ada, otherIP)

	for i := range 5 {
		err := f.changePassword(ada, current, wrongPassword, newPassword)
		if !errors.Is(err, auth.ErrWrongCurrentPassword) {
			t.Fatalf("attempt %d: ChangePassword = %v, want auth.ErrWrongCurrentPassword", i+1, err)
		}
	}

	f.requireUnchanged(t, ada, other)

	for _, bucket := range []string{auth.AccountBucket(adaEmail), "ip:" + accountIP} {
		if n := f.failures(t, bucket); n != 5 {
			t.Errorf("failures of %s = %d, want 5", bucket, n)
		}
	}

	// The fifth wrong password blocks the account: nothing that asks for the password is checked until it ends.
	blockedUntil := attemptedAt().Add(time.Minute)

	var throttled *auth.ThrottledError
	if err := f.changePassword(ada, current, adaPassword, newPassword); !errors.As(err, &throttled) ||
		!throttled.RetryAt.Equal(blockedUntil) {
		t.Fatalf("ChangePassword while blocked = %v, want an *auth.ThrottledError until %v", err, blockedUntil)
	}

	if _, err := f.reconfirm(ada, current, adaPassword); !errors.As(err, &throttled) {
		t.Fatalf("Reconfirm while blocked = %v, want an *auth.ThrottledError", err)
	}

	f.requireThrottled(t, adaEmail, adaPassword, otherIP, blockedUntil)
	f.requireUnchanged(t, ada, other)
	f.requireGuessesAndOneRefusal(t, ada, 5)

	// Once the block ends, the right password changes it and clears the account's count.
	f.clock.Advance(time.Minute)

	if err := f.changePassword(ada, current, adaPassword, newPassword); err != nil {
		t.Fatalf("ChangePassword after the block: %v", err)
	}

	if n := f.failures(t, auth.AccountBucket(adaEmail)); n != 0 {
		t.Errorf("account failures after the change = %d, want 0", n)
	}
}

// A current password that was never checked is no wrong one: it must not count towards the block.
func TestChangePasswordThatGetsNoTurnIsNoFailure(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	current := f.signedIn(t, ada, accountIP)
	other := f.signedIn(t, ada, otherIP)

	release := auth.TakeEveryPlace(f.hasher)
	err := f.changePassword(ada, current, adaPassword, newPassword)

	release()

	if !errors.Is(err, auth.ErrBusy) {
		t.Errorf("ChangePassword with no turn to be had = %v, want auth.ErrBusy", err)
	}

	f.requireNotCounted(t)
	f.requireUnchanged(t, ada, other)
}

// Nor is a fault of the service, before or after the current password was found right.
func TestChangePasswordThatTheServiceFailsIsNoFailure(t *testing.T) {
	t.Parallel()

	t.Run("an unreadable stored hash", func(t *testing.T) {
		t.Parallel()

		f := newAccountFixture(t)
		ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
		current := f.signedIn(t, ada, accountIP)
		f.exec(t, "UPDATE password_credentials SET hash = 'not a hash'")

		if err := f.changePassword(ada, current, adaPassword, newPassword); !errors.Is(err, auth.ErrMalformedHash) {
			t.Errorf("ChangePassword = %v, want auth.ErrMalformedHash", err)
		}

		f.requireNotCounted(t)
	})

	t.Run("a new password that cannot be hashed", func(t *testing.T) {
		t.Parallel()

		f := newAccountFixture(t)
		ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
		current := f.signedIn(t, ada, accountIP)
		other := f.signedIn(t, ada, otherIP)
		f.account = f.accountWith(t, auth.NewHasher(testutil.FailingRandom{}, fastParams(), passwordChecks))

		if err := f.changePassword(ada, current, adaPassword, newPassword); !errors.Is(err, testutil.ErrNoEntropy) {
			t.Errorf("ChangePassword = %v, want testutil.ErrNoEntropy", err)
		}

		f.requireNotCounted(t)
		f.requireUnchanged(t, ada, other)
	})

	t.Run("a change that cannot be recorded", func(t *testing.T) {
		t.Parallel()

		f := newAccountFixture(t)
		ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
		current := f.signedIn(t, ada, accountIP)
		other := f.signedIn(t, ada, otherIP)
		f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT refuse CHECK (false) NOT VALID")

		err := f.changePassword(ada, current, adaPassword, newPassword)
		if err == nil || !strings.Contains(err.Error(), "refuse") || errors.Is(err, auth.ErrWrongCurrentPassword) {
			t.Errorf("ChangePassword = %v, want the error of the database", err)
		}

		f.requireNotCounted(t)
		f.requireUnchanged(t, ada, other)
	})
}

// A database that fails while a current password is judged is reported as it is, not as the judgement.
func TestACurrentPasswordThatTheDatabaseFailsIsNotSwallowed(t *testing.T) {
	t.Parallel()

	t.Run("a wrong one that cannot be recorded", func(t *testing.T) {
		t.Parallel()

		f := newAccountFixture(t)
		ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
		current := f.signedIn(t, ada, accountIP)
		f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT refuse CHECK (false) NOT VALID")

		_, err := f.reconfirm(ada, current, wrongPassword)
		if err == nil || !strings.Contains(err.Error(), "refuse") || errors.Is(err, auth.ErrWrongCurrentPassword) {
			t.Errorf("Reconfirm = %v, want the error of the database", err)
		}
	})

	t.Run("a right one that cannot be settled", func(t *testing.T) {
		t.Parallel()

		f := newAccountFixture(t)
		ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
		current := f.signedIn(t, ada, accountIP)
		other := f.signedIn(t, ada, otherIP)
		f.exec(t, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE ''refused''; END'`)
		f.exec(t, "CREATE TRIGGER refuse BEFORE DELETE ON auth_throttle FOR EACH ROW EXECUTE FUNCTION refuse()")

		err := f.changePassword(ada, current, adaPassword, newPassword)
		if !errors.Is(err, auth.ErrAttemptStillCounted) {
			t.Errorf("ChangePassword = %v, want auth.ErrAttemptStillCounted", err)
		}

		f.requireUnchanged(t, ada, other)
	})
}

func TestChangePasswordHashesWithTheCurrentParameters(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	older := fastParams()
	older.Iterations++
	ada := f.createUser(t, adaEmail, adaPassword, auth.NewHasher(clock.NewFakeRandom(), older, passwordChecks))
	current := f.signedIn(t, ada, accountIP)

	if err := f.changePassword(ada, current, adaPassword, newPassword); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}

	hash, _ := f.credential(t, ada)
	if needed, err := f.hasher.NeedsRehash(hash); err != nil || needed {
		t.Errorf("NeedsRehash(new hash) = %v, %v; want false", needed, err)
	}
}

// Neither a session that has ended nor the session of another user changes anything.
func TestChangePasswordNeedsASessionOfTheUser(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	bob := f.createUser(t, bobEmail, adaPassword, f.hasher)
	ended := f.signedIn(t, ada, accountIP)
	other := f.signedIn(t, ada, otherIP)
	bobs := f.signedIn(t, bob, otherIP)

	if err := f.sessions.Delete(context.Background(), ada, ended.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	for name, session := range map[string]auth.Session{"ended": ended, "another user's": bobs} {
		if err := f.changePassword(ada, session, adaPassword, newPassword); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("ChangePassword from the %s session = %v, want auth.ErrNoSession", name, err)
		}
	}

	f.requireUnchanged(t, ada, other)

	if !f.sessionIDs(t, bob)[bobs.ID] {
		t.Error("another user's session was ended")
	}
}

func TestAccountOfAUserWhoIsGone(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	gone := uuid.NewV7()

	if err := f.changePassword(gone, auth.Session{}, adaPassword, newPassword); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("ChangePassword = %v, want auth.ErrNoSession", err)
	}

	if _, err := f.reconfirm(gone, auth.Session{}, adaPassword); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Reconfirm = %v, want auth.ErrNoSession", err)
	}

	if err := f.account.EndAllSessions(t.Context(), gone, clientAt(accountIP)); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("EndAllSessions = %v, want auth.ErrNoSession", err)
	}
}

// overlap runs first and then second while the row of userID is held, so that both have read what they read before it
// and then get the row in that order.
func (f *accountFixture) overlap(t *testing.T, userID uuid.UUID, first, second func()) {
	t.Helper()

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(t.Context(), "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", userID); err != nil {
		t.Fatalf("locking the user: %v", err)
	}

	var wg sync.WaitGroup

	wg.Go(first)
	testutil.AwaitLockWaiters(t, f.pool, 1)
	wg.Go(second)
	testutil.AwaitLockWaiters(t, f.pool, 2)

	if err = holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	wg.Wait()
}

// A sign-in that checked the old password while it was being changed must not leave a session behind.
func TestASignInWithTheOldPasswordThatOverlapsAChangeGetsNoSession(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	current := f.signedIn(t, ada, accountIP)

	var changeErr, signInErr error

	f.overlap(t, ada,
		func() { changeErr = f.changePassword(ada, current, adaPassword, newPassword) },
		func() { _, signInErr = f.attempt(adaEmail, adaPassword, otherIP) },
	)

	if changeErr != nil || !errors.Is(signInErr, auth.ErrInvalidCredentials) {
		t.Errorf("ChangePassword = %v, SignIn = %v; want auth.ErrInvalidCredentials for the second", changeErr,
			signInErr)
	}

	if ids := f.sessionIDs(t, ada); len(ids) != 1 || !ids[current.ID] {
		t.Errorf("sessions = %v, want only the current one %v", ids, current.ID)
	}
}

// One that is stored just before the change has its session ended by it.
func TestASignInThatPrecedesAnOverlappingChangeLosesItsSession(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	current := f.signedIn(t, ada, accountIP)

	var (
		changeErr, signInErr error
		signedIn             auth.SignInResult
	)

	f.overlap(t, ada,
		func() { signedIn, signInErr = f.attempt(adaEmail, adaPassword, otherIP) },
		func() { changeErr = f.changePassword(ada, current, adaPassword, newPassword) },
	)

	if changeErr != nil || signInErr != nil {
		t.Fatalf("ChangePassword = %v, SignIn = %v; want both to succeed", changeErr, signInErr)
	}

	testutil.RegisterSecret(t, signedIn.Token)

	if ids := f.sessionIDs(t, ada); len(ids) != 1 || !ids[current.ID] {
		t.Errorf("sessions = %v, want only the current one %v", ids, current.ID)
	}
}

// changeWhileHashIsReplaced starts a change of the password of userID and, once it waits for their row, after having
// checked the current password, stores replacement as their hash. It returns what the change ended with.
func (f *accountFixture) changeWhileHashIsReplaced(
	t *testing.T,
	userID uuid.UUID,
	current auth.Session,
	replacement string,
) error {
	t.Helper()

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(t.Context(), "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", userID); err != nil {
		t.Fatalf("locking the user: %v", err)
	}

	var (
		wg        sync.WaitGroup
		changeErr error
	)

	wg.Go(func() { changeErr = f.changePassword(userID, current, adaPassword, newPassword) })
	testutil.AwaitLockWaiters(t, f.pool, 1)

	if _, err = holder.Exec(t.Context(), "UPDATE password_credentials SET hash = $1", replacement); err != nil {
		t.Fatalf("replacing the hash: %v", err)
	}

	if err = holder.Commit(t.Context()); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	wg.Wait()

	return changeErr
}

// The stored hash can be replaced between the check of the current password and the change: by a reset, which makes the
// password given a wrong one, or by a sign-in that rehashed the same password, which does not.
func TestChangePasswordChecksAgainWhenTheHashIsReplacedMeanwhile(t *testing.T) {
	t.Parallel()

	older := fastParams()
	older.Iterations++

	for name, tt := range map[string]struct {
		replacement string
		want        error
	}{
		"the same password rehashed": {replacement: adaPassword},
		"another password":           {replacement: "the password after the reset", want: auth.ErrWrongCurrentPassword},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAccountFixture(t)
			ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
			current := f.signedIn(t, ada, accountIP)
			other := f.signedIn(t, ada, otherIP)

			replacement, err := auth.NewHasher(clock.NewFakeRandom(), older, passwordChecks).
				Hash(t.Context(), tt.replacement)
			if err != nil {
				t.Fatalf("Hash: %v", err)
			}

			changeErr := f.changeWhileHashIsReplaced(t, ada, current, replacement)
			if !errors.Is(changeErr, tt.want) {
				t.Fatalf("ChangePassword = %v, want %v", changeErr, tt.want)
			}

			if tt.want == nil {
				f.requirePassword(t, ada, newPassword)
				f.requireNotCounted(t)

				return
			}

			f.requirePassword(t, ada, tt.replacement)

			if !f.sessionIDs(t, ada)[other.ID] {
				t.Error("a refused change ended the other session")
			}

			if n := f.failures(t, auth.AccountBucket(adaEmail)); n != 1 {
				t.Errorf("account failures = %d, want 1", n)
			}
		})
	}
}

// Hashing is expensive, so a session that may not set a first password must not cause it.
func TestARefusedFirstPasswordIsNotHashed(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, "", f.hasher)
	current := f.signedIn(t, ada, accountIP)
	f.account = f.accountWith(t, auth.NewHasher(testutil.FailingRandom{}, fastParams(), passwordChecks))

	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	if err := f.changePassword(ada, current, "", newPassword); !errors.Is(err, auth.ErrReconfirmationRequired) {
		t.Errorf("ChangePassword = %v, want auth.ErrReconfirmationRequired before the password is hashed", err)
	}
}

func TestChangePasswordSetsAFirstPasswordOnlyWithinFiveMinutesOfSigningIn(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, "", f.hasher)
	current := f.signedIn(t, ada, accountIP)
	other := f.signedIn(t, ada, otherIP)

	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	err := f.changePassword(ada, current, "", newPassword)
	if !errors.Is(err, auth.ErrReconfirmationRequired) {
		t.Fatalf("ChangePassword long after signing in = %v, want auth.ErrReconfirmationRequired", err)
	}

	f.requireNoPassword(t, ada)

	if !f.sessionIDs(t, ada)[other.ID] || len(f.events(t)) != 0 {
		t.Error("a refused first password changed something")
	}

	// A session that authenticated exactly five minutes ago is still within the window.
	f.exec(t, "UPDATE sessions SET authenticated_at = $2 WHERE id = $1", current.ID, f.clock.Now())
	f.clock.Advance(auth.ReconfirmationWindow)

	if err = f.changePassword(ada, current, "", newPassword); err != nil {
		t.Fatalf("ChangePassword within the window: %v", err)
	}

	f.requirePassword(t, ada, newPassword)

	if ids := f.sessionIDs(t, ada); len(ids) != 1 || !ids[current.ID] {
		t.Errorf("sessions = %v, want only the current one %v", ids, current.ID)
	}

	if got := f.lastEvent(t); got.Kind != "password_changed" || got.Actor != ada || got.Target != ada {
		t.Errorf("event = %+v, want password_changed by and for ada", got)
	}
}

// Nor does it set one from a session that is ending at that moment: it waits for the sign-out, and is refused.
func TestChangePasswordSetsNoFirstPasswordFromASessionThatIsEnding(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, "", f.hasher)
	current := f.signedIn(t, ada, accountIP)

	var (
		wg                      sync.WaitGroup
		signOutErr, passwordErr error
	)

	// The sign-out has ended the session, and waits to record it.
	holdUp(t, f.pool, "security_events", 2, func() {
		wg.Go(func() { signOutErr = f.sessions.SignOut(t.Context(), ada, current.ID, auth.ClientInfo{}) })
		testutil.AwaitLockWaiters(t, f.pool, 1)
		wg.Go(func() { passwordErr = f.changePassword(ada, current, "", newPassword) })
	})
	wg.Wait()

	if signOutErr != nil || !errors.Is(passwordErr, auth.ErrNoSession) {
		t.Errorf("SignOut = %v, ChangePassword = %v; want auth.ErrNoSession for the second", signOutErr, passwordErr)
	}

	f.requireNoPassword(t, ada)
}

func TestReconfirmWithThePassword(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)
	current := f.signedIn(t, ada, accountIP)

	for password, want := range map[string]error{
		"": auth.ErrCurrentPasswordRequired, wrongPassword: auth.ErrWrongCurrentPassword,
	} {
		if _, err := f.reconfirm(ada, current, password); !errors.Is(err, want) {
			t.Fatalf("Reconfirm = %v, want %v", err, want)
		}
	}

	f.requireEvents(t, wrongCurrentPassword(ada))

	reconfirmation, err := f.reconfirm(ada, current, adaPassword)
	if err != nil {
		t.Fatalf("Reconfirm with the right password: %v", err)
	}

	// Settled before the action it confirms runs, so a refused action leaves no failure for the right password; the
	// source keeps the wrong one.
	if a, s := f.failures(t, auth.AccountBucket(adaEmail)), f.failures(t, "ip:"+accountIP); a != 0 || s != 1 {
		t.Errorf("failures counted = %d (account), %d (source); want 0 and 1", a, s)
	}

	// A password confirms however long ago the session signed in, as long as it has not ended.
	f.clock.Advance(time.Hour)

	if err = f.complete(t, reconfirmation); err != nil {
		t.Fatalf("CompleteIn: %v", err)
	}

	if err = f.sessions.Delete(t.Context(), ada, current.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if err = f.complete(t, reconfirmation); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("CompleteIn after the session ended = %v, want auth.ErrNoSession", err)
	}
}

// The session of another user confirms nothing, with the password or without.
func TestReconfirmNeedsASessionOfTheUser(t *testing.T) {
	t.Parallel()

	for name, password := range map[string]string{"with a password": adaPassword, "without one": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAccountFixture(t)
			ada := f.createUser(t, adaEmail, password, f.hasher)
			bob := f.createUser(t, bobEmail, "", f.hasher)
			bobs := f.signedIn(t, bob, otherIP)

			reconfirmation, err := f.reconfirm(ada, bobs, password)
			if err != nil {
				t.Fatalf("Reconfirm: %v", err)
			}

			if err = f.complete(t, reconfirmation); !errors.Is(err, auth.ErrNoSession) {
				t.Errorf("CompleteIn with another user's session = %v, want auth.ErrNoSession", err)
			}
		})
	}
}

func TestReconfirmWithoutAPasswordCompletesOnlyWithinFiveMinutesOfSigningIn(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, "", f.hasher)
	current := f.signedIn(t, ada, accountIP)

	reconfirmation, err := f.reconfirm(ada, current, "")
	if err != nil {
		t.Fatalf("Reconfirm without a password: %v", err)
	}

	f.clock.Advance(auth.ReconfirmationWindow)

	if err = f.complete(t, reconfirmation); err != nil {
		t.Fatalf("CompleteIn within the window: %v", err)
	}

	f.clock.Advance(time.Second)

	if err = f.complete(t, reconfirmation); !errors.Is(err, auth.ErrReconfirmationRequired) {
		t.Errorf("CompleteIn past the window = %v, want auth.ErrReconfirmationRequired", err)
	}

	if events := f.events(t); len(events) != 0 {
		t.Errorf("re-confirmation recorded %+v", events)
	}
}

func TestListSessionsListsTheUsersValidSessionsMostRecentlyUsedFirst(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, "", f.hasher)
	bob := f.createUser(t, bobEmail, "", f.hasher)
	older := f.signedIn(t, ada, accountIP)

	f.clock.Advance(time.Hour)

	newer := f.signedIn(t, ada, otherIP)
	bobs := f.signedIn(t, bob, otherIP)
	idle := f.signedIn(t, ada, otherIP)
	worn := f.signedIn(t, ada, otherIP)
	f.exec(t, "UPDATE sessions SET idle_expires_at = $2 WHERE id = $1", idle.ID, f.clock.Now())
	f.exec(t, "UPDATE sessions SET absolute_expires_at = $2 WHERE id = $1", worn.ID, f.clock.Now())

	for userID, want := range map[uuid.UUID][]auth.Session{ada: {newer, older}, bob: {bobs}} {
		got, err := f.account.ListSessions(t.Context(), userID)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}

		if !slices.Equal(got, want) {
			t.Errorf("sessions = %+v, want %+v", got, want)
		}
	}

	if got := older.IP; got != netip.MustParseAddr(accountIP) || older.UserAgent != firefox {
		t.Errorf("session = %+v, want its device and address", older)
	}
}

func TestEndAllSessionsEndsEverySessionOfTheUserOnly(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, "", f.hasher)
	bob := f.createUser(t, bobEmail, "", f.hasher)
	f.signedIn(t, ada, accountIP)
	f.signedIn(t, ada, otherIP)
	bobs := f.signedIn(t, bob, otherIP)

	if err := f.account.EndAllSessions(t.Context(), ada, clientAt(accountIP)); err != nil {
		t.Fatalf("EndAllSessions: %v", err)
	}

	if ids := f.sessionIDs(t, ada); len(ids) != 0 {
		t.Errorf("ada still has sessions %v", ids)
	}

	if !f.sessionIDs(t, bob)[bobs.ID] {
		t.Error("another user's session was ended")
	}

	want := signInEvent{
		Kind: "sessions_ended", Actor: ada, Target: ada, IP: accountIP, OccurredAt: attemptedAt(), Detail: "{}",
	}
	f.requireEvents(t, want)
}

func TestEndAllSessionsThatCannotBeRecordedKeepsTheSessions(t *testing.T) {
	t.Parallel()

	f := newAccountFixture(t)
	ada := f.createUser(t, adaEmail, "", f.hasher)
	current := f.signedIn(t, ada, accountIP)
	f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT refuse CHECK (false) NOT VALID")

	if err := f.account.EndAllSessions(t.Context(), ada, clientAt(accountIP)); err == nil {
		t.Fatal("EndAllSessions = nil, want the error of recording it")
	}

	if !f.sessionIDs(t, ada)[current.ID] {
		t.Error("the sessions ended without a record")
	}
}
