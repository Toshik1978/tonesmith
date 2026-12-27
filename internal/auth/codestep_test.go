package auth_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the step of the code: with an authenticator the password alone signs nobody in, and only
// a code of the app or a recovery code finishes the sign-in it starts, within ten minutes (001/FR-018), throttled like
// a password (001/FR-009).

const (
	unknownCode = "AAAA-AAAA-AAAA-AAAA"
	codeIP      = "192.0.2.7"
)

// startSignIn gives the right password of ada, who has an authenticator, and returns the token of the started sign-in.
func (f *authenticatorFixture) startSignIn(t *testing.T) string {
	t.Helper()

	result, err := f.attempt(adaEmail, adaPassword, codeIP)
	if err != nil || result.Started == nil {
		t.Fatalf("SignIn = %+v, %v; want a started sign-in", result, err)
	}

	testutil.RegisterSecret(t, result.Started.Token)

	return result.Started.Token
}

func (f *authenticatorFixture) finish(token, code string) (auth.CodeSignInResult, error) {
	return f.finishIn(context.Background(), token, code)
}

func (f *authenticatorFixture) finishIn(ctx context.Context, token, code string) (auth.CodeSignInResult, error) {
	return f.signIn.FinishWithCode( //nolint:wrapcheck // compared with the sentinels
		ctx, auth.CodeSignInInput{
			Token: token, Code: code, Client: auth.ClientInfo{UserAgent: firefox, IP: netip.MustParseAddr(codeIP)},
		},
	)
}

func (f *authenticatorFixture) requireRefused(t *testing.T, token, code string, want error) {
	t.Helper()

	if result, err := f.finish(token, code); !errors.Is(err, want) || result.Token != "" {
		t.Errorf("FinishWithCode = %+v, %v; want no session and %v", result, err, want)
	}
}

// requireFailures checks the failures counted against ada's account and against the source of the attempts.
func (f *authenticatorFixture) requireFailures(t *testing.T, account, source int) {
	t.Helper()

	got := [2]int{f.failures(t, auth.AccountBucket(adaEmail)), f.failures(t, "ip:"+codeIP)}
	if want := [2]int{account, source}; got != want {
		t.Errorf("failures of the account and the source = %v, want %v", got, want)
	}
}

// It gives no session, is no failure and clears none.
func TestTheRightPasswordOnlyStartsASignInWithAnAuthenticator(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)

	if _, err := f.attempt(adaEmail, wrongPassword, codeIP); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("SignIn with a wrong password = %v, want auth.ErrInvalidCredentials", err)
	}

	result, err := f.attempt(adaEmail, adaPassword, codeIP)
	if err != nil || result.Started == nil || result.Token != "" || result.UserID != f.ada {
		t.Fatalf("SignIn = %+v, %v; want a started sign-in of ada and no session", result, err)
	}

	testutil.RegisterSecret(t, result.Started.Token)
	requireSameTime(t, "expiry", result.Started.ExpiresAt, f.clock.Now().Add(10*time.Minute))
	f.requireFailures(t, 1, 1)

	if ids := f.sessionIDs(t, f.ada); len(ids) != 1 || !f.lastSignIn(t, f.ada).IsZero() {
		t.Errorf("the password alone left the sessions %v and the sign-in time %v", ids, f.lastSignIn(t, f.ada))
	}

	if events := f.eventsOf(t, "sign_in_succeeded"); len(events) != 0 {
		t.Errorf("the password alone recorded %+v", events)
	}

	if _, err = f.sessions.Validate(context.Background(), result.Started.Token); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Validate(started sign-in) = %v, want auth.ErrNoSession", err)
	}
}

func TestAStartedSignInIsStoredByTheHashOfItsToken(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)
	sum := sha256.Sum256([]byte(f.startSignIn(t)))

	var stored []byte

	err := f.pool.QueryRow(context.Background(), "SELECT token_hash FROM started_sign_ins").Scan(&stored)
	if err != nil || !bytes.Equal(stored, sum[:]) {
		t.Errorf("token_hash = %x, %v; want the SHA-256 of the token", stored, err)
	}
}

// requireSignInRecorded fails unless the only sign-in recorded is ada's with second as its second step, beside the use
// of a recovery code when it was one.
func (f *authenticatorFixture) requireSignInRecorded(t *testing.T, second string) {
	t.Helper()

	want := signInEvent{
		Kind: "sign_in_succeeded", Actor: f.ada, Target: f.ada, IP: codeIP, OccurredAt: f.clock.Now(),
		Detail: `{"method": "password", "second": "` + second + `"}`,
	}
	if events := f.eventsOf(t, "sign_in_succeeded"); len(events) != 1 || events[0] != want {
		t.Errorf("sign_in_succeeded events = %+v, want only %+v", events, want)
	}

	if used := len(f.eventsOf(t, "recovery_code_used")); (used == 1) != (second == "recovery_code") {
		t.Errorf("%d recovery_code_used events, want one only for a recovery code", used)
	}
}

func TestACodeFinishesTheSignInOnce(t *testing.T) {
	t.Parallel()

	for second, recovery := range map[string]bool{"code": false, "recovery_code": true} {
		t.Run(second, func(t *testing.T) {
			t.Parallel()

			f := newAuthenticatorFixture(t)
			key := f.setUp(t)
			token := f.startSignIn(t)
			code, left := f.code(t, key, 0), 10

			if recovery {
				code, left = f.codes[0], 9
			}

			result, err := f.finish(token, code)
			if err != nil {
				t.Fatalf("FinishWithCode: %v", err)
			}

			testutil.RegisterSecret(t, result.Token)

			session, err := f.sessions.Validate(context.Background(), result.Token)
			if err != nil || session.UserID != f.ada || result.UserID != f.ada {
				t.Errorf("Validate(token) = %+v, %v; want a session of ada", session, err)
			}

			if result.RecoveryCodeUsed != recovery || result.RecoveryCodesLeft != left {
				t.Errorf("result = %+v, want recovery code used %v and %d left", result, recovery, left)
			}

			requireSameTime(t, "last_sign_in_at", f.lastSignIn(t, f.ada), f.clock.Now())
			f.requireFailures(t, 0, 0)
			f.requireSignInRecorded(t, second)
			f.requireRefused(t, token, f.codes[1], auth.ErrSignInExpired)
		})
	}
}

// Apps show the code as "123 456".
func TestACodeTypedWithASpaceFinishesTheSignIn(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)
	token := f.startSignIn(t)
	code := f.code(t, key, 0)

	result, err := f.finish(token, " "+code[:3]+" "+code[3:])
	if err != nil || result.Token == "" || result.RecoveryCodeUsed {
		t.Fatalf("FinishWithCode = %+v, %v; want a session by the app code", result, err)
	}

	testutil.RegisterSecret(t, result.Token)
}

func TestAWrongCodeIsCountedAndKeepsTheStep(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)
	token := f.startSignIn(t)

	for i, wrong := range []string{unknownCode, f.code(t, key, time.Hour)} {
		f.requireRefused(t, token, wrong, auth.ErrWrongCode)
		f.requireFailures(t, i+1, i+1)

		want := signInEvent{
			Kind: "sign_in_failed", Target: f.ada, IP: codeIP, OccurredAt: f.clock.Now(),
			Detail: `{"method": "password", "reason": "wrong_code"}`,
		}
		if events := f.eventsOf(t, "sign_in_failed"); len(events) != i+1 || events[i] != want {
			t.Errorf("sign_in_failed events = %+v, want %d of %+v", events, i+1, want)
		}
	}

	result, err := f.finish(token, f.code(t, key, 0))
	if err != nil {
		t.Fatalf("FinishWithCode after wrong codes: %v", err)
	}

	testutil.RegisterSecret(t, result.Token)
	f.requireFailures(t, 0, 2)
}

// Giving the password again neither clears the wrong codes nor earns new attempts.
func TestWhoKnowsThePasswordGetsFewCodes(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)
	token := f.startSignIn(t)

	for range 4 {
		f.requireRefused(t, token, unknownCode, auth.ErrWrongCode)
	}

	token = f.startSignIn(t)
	f.requireFailures(t, 4, 4)
	f.requireRefused(t, token, unknownCode, auth.ErrWrongCode)

	for range 2 {
		var throttled *auth.ThrottledError
		if _, err := f.finish(token, f.code(t, key, 0)); !errors.As(err, &throttled) {
			t.Fatalf("FinishWithCode in the block = %v, want an *auth.ThrottledError", err)
		}
	}

	f.requireThrottled(t, adaEmail, adaPassword, codeIP, f.clock.Now().Add(time.Minute))

	if n := f.failedEvents(t, "throttled"); n != 1 {
		t.Errorf("throttled events = %d, want 1 for the block", n)
	}

	// The step goes on waiting, so the right code works once the block is over.
	f.clock.Advance(time.Minute)

	result, err := f.finish(token, f.code(t, key, 0))
	if err != nil {
		t.Fatalf("FinishWithCode after the block: %v", err)
	}

	testutil.RegisterSecret(t, result.Token)
}

func TestAStartedSignInEnds(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(t *testing.T, f *authenticatorFixture){
		"after 10 minutes": func(_ *testing.T, f *authenticatorFixture) { f.clock.Advance(10 * time.Minute) },
		"with the sessions": func(t *testing.T, f *authenticatorFixture) {
			t.Helper()

			if err := f.account.EndAllSessions(context.Background(), f.ada, authenticatorClient()); err != nil {
				t.Fatalf("EndAllSessions: %v", err)
			}
		},
		"with a change of the password": func(t *testing.T, f *authenticatorFixture) {
			t.Helper()

			testutil.RegisterSecret(t, newPassword)

			if err := f.changePassword(f.ada, f.session, adaPassword, newPassword); err != nil {
				t.Fatalf("ChangePassword: %v", err)
			}
		},
		"with the removal of the app": func(t *testing.T, f *authenticatorFixture) {
			t.Helper()

			// The confirmation was a minute ago, which is recent enough.
			if err := f.remove(); err != nil {
				t.Fatalf("Remove: %v", err)
			}
		},
		"with a disabled account": func(t *testing.T, f *authenticatorFixture) {
			t.Helper()
			f.disable(t, f.ada)
		},
		"with the account": func(t *testing.T, f *authenticatorFixture) {
			t.Helper()
			f.exec(t, "DELETE FROM users WHERE id = $1", f.ada)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAuthenticatorFixture(t)
			f.setUp(t)
			token := f.startSignIn(t)
			code := f.codes[0]

			end(t, f)

			sessions := f.sessionCount(t)
			f.requireRefused(t, token, code, auth.ErrSignInExpired)
			// A token that names no step leaves nothing behind.
			f.requireFailures(t, 0, 0)

			if n := f.failedEvents(t, "wrong_code"); n != 0 || f.sessionCount(t) != sessions {
				t.Errorf("an ended step recorded %d wrong codes and left %d sessions", n, f.sessionCount(t))
			}
		})
	}
}

// A started sign-in makes one session at most.
func TestTwoRightCodesTogetherMakeOneSession(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)
	token := f.startSignIn(t)

	var (
		results [2]auth.CodeSignInResult
		errs    [2]error
		wg      sync.WaitGroup
	)

	holdUp(t, f.pool, "security_events", len(errs), func() {
		for i := range errs {
			wg.Go(func() { results[i], errs[i] = f.finish(token, f.codes[i]) })
		}
	})

	wg.Wait()

	for _, result := range results {
		if result.Token != "" {
			testutil.RegisterSecret(t, result.Token)
		}
	}

	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs[:]...), auth.ErrSignInExpired) {
		t.Errorf("FinishWithCode = %v, want one success and one auth.ErrSignInExpired", errs)
	}

	if ids := f.sessionIDs(t, f.ada); len(ids) != 2 || f.left(t) != 9 {
		t.Errorf("%d sessions and %d recovery codes, want the earlier and one new session, and 9", len(ids), f.left(t))
	}

	f.requireFailures(t, 0, 0)
}

// An attempt that the service could not decide is no failure.
func TestACodeThatCannotBeCheckedIsNotCounted(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)
	token := f.startSignIn(t)
	f.exec(t, "DELETE FROM settings WHERE key = 'auth.authenticator_key'")

	_, err := f.finish(token, f.code(t, key, 0))
	if err == nil || errors.Is(err, auth.ErrWrongCode) || errors.Is(err, auth.ErrSignInExpired) {
		t.Errorf("FinishWithCode without the key = %v, want a failure of the service", err)
	}

	f.requireFailures(t, 0, 0)
}

// Hanging up must not keep a wrong code off the record.
func TestAWrongCodeOfAClientThatHasGoneIsCounted(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)
	token := f.startSignIn(t)
	wrong := f.code(t, key, time.Hour)

	holder, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(context.Background(), "LOCK TABLE settings IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatalf("locking the settings: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)

	go func() {
		_, attemptErr := f.finishIn(ctx, token, wrong)
		result <- attemptErr
	}()

	testutil.AwaitLockWaiters(t, f.pool, 1)
	cancel()
	// Gives an attempt that heeds the cancellation the time to give up before the lock goes.
	time.Sleep(100 * time.Millisecond)

	if err = holder.Rollback(context.Background()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	if err = <-result; !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("FinishWithCode = %v, want auth.ErrWrongCode", err)
	}

	f.requireFailures(t, 1, 1)
}

// A right current password is no more than the password at sign-in: with an authenticator it clears no wrong code, or
// whoever has the password and any session could guess codes without the limit of the account (001/FR-009).
func TestARightCurrentPasswordClearsNoWrongCode(t *testing.T) {
	t.Parallel()

	for name, give := range map[string]func(f *authenticatorFixture, current, next string) (string, error){
		"to change the password": func(f *authenticatorFixture, current, next string) (string, error) {
			return next, f.changePassword(f.ada, f.session, current, next)
		},
		"to confirm a deletion": func(f *authenticatorFixture, current, _ string) (string, error) {
			_, err := f.reconfirm(f.ada, f.session, current)

			return current, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAuthenticatorFixture(t)
			key := f.setUp(t)
			testutil.RegisterSecret(t, newPassword)

			password, next := adaPassword, newPassword

			var token string

			for wrong := 1; wrong <= 5; wrong++ {
				result, err := f.attempt(adaEmail, password, codeIP)
				if err != nil || result.Started == nil {
					t.Fatalf("SignIn after %d wrong codes = %+v, %v; want a started sign-in", wrong-1, result, err)
				}

				token = result.Started.Token
				testutil.RegisterSecret(t, token)
				f.requireRefused(t, token, unknownCode, auth.ErrWrongCode)

				if wrong == 5 {
					break
				}

				used := password

				if password, err = give(f, password, next); err != nil {
					t.Fatalf("the current password after %d wrong codes: %v", wrong, err)
				}

				if password != used {
					next = used
				}

				if got := f.failures(t, auth.AccountBucket(adaEmail)); got != wrong {
					t.Fatalf("failures of the account = %d after %d wrong codes", got, wrong)
				}
			}

			var throttled *auth.ThrottledError
			if _, err := f.finish(token, f.code(t, key, 0)); !errors.As(err, &throttled) {
				t.Errorf("FinishWithCode after five wrong codes = %v, want an *auth.ThrottledError", err)
			}
		})
	}
}

// The ten minutes hold also for a code that had to wait for its turn.
func TestACodeThatWaitsPastTheExpiryIsRefused(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)
	token := f.startSignIn(t)
	f.clock.Advance(10*time.Minute - time.Second)

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })

	if _, err = holder.Exec(t.Context(), "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", f.ada); err != nil {
		t.Fatalf("locking the user: %v", err)
	}

	var (
		result    auth.CodeSignInResult
		finishErr error
		wg        sync.WaitGroup
	)

	wg.Go(func() { result, finishErr = f.finish(token, f.codes[0]) })
	testutil.AwaitLockWaiters(t, f.pool, 1)
	f.clock.Advance(time.Second)

	if err = holder.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	wg.Wait()

	if !errors.Is(finishErr, auth.ErrSignInExpired) || result.Token != "" {
		t.Errorf("FinishWithCode = %+v, %v; want no session and auth.ErrSignInExpired", result, finishErr)
	}

	f.requireFailures(t, 0, 0)

	if f.left(t) != 10 {
		t.Errorf("%d recovery codes left, want all 10", f.left(t))
	}
}
