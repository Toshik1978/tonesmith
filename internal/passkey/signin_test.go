package passkey_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"
	"uuid"

	"github.com/descope/virtualwebauthn"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// get answers the options of a sign-in for the account userID, as the browser's toJSON gives it.
func (d device) get(t *testing.T, options json.RawMessage, userID uuid.UUID) json.RawMessage {
	t.Helper()

	parsed, err := virtualwebauthn.ParseAssertionOptions(string(options))
	if err != nil {
		t.Fatalf("ParseAssertionOptions: %v", err)
	}

	d.options.UserHandle = userID[:]

	return json.RawMessage(virtualwebauthn.CreateAssertionResponse(
		d.rp, virtualwebauthn.NewAuthenticatorWithOptions(d.options), d.credential, *parsed,
	))
}

func (f *fixture) startSignIn(t *testing.T, client auth.ClientInfo) passkey.Ceremony {
	t.Helper()

	ceremony, err := f.passkeys.StartSignIn(context.Background(), client)
	if err != nil {
		t.Fatalf("StartSignIn: %v", err)
	}

	return ceremony
}

func (f *fixture) finishSignIn(id uuid.UUID, answer json.RawMessage) (auth.SignInResult, error) {
	return f.passkeys.FinishSignIn(context.Background(), passkey.SignInInput{ //nolint:wrapcheck // compared
		CeremonyID: id, Credential: answer, Client: testClient(),
	})
}

// signIn starts a sign-in and finishes it with d for the account userID.
func (f *fixture) signIn(t *testing.T, d device, userID uuid.UUID) (auth.SignInResult, error) {
	t.Helper()

	ceremony := f.startSignIn(t, testClient())

	result, err := f.finishSignIn(ceremony.ID, d.get(t, ceremony.Options, userID))
	if err == nil {
		testutil.RegisterSecret(t, result.Token)
	}

	return result, err
}

// requireCount checks the number that query counts.
func (f *fixture) requireCount(t *testing.T, what string, want int, query string, args ...any) {
	t.Helper()

	var got int
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&got); err != nil {
		t.Fatalf("counting %s: %v", what, err)
	}

	if got != want {
		t.Errorf("%d %s, want %d", got, what, want)
	}
}

func (f *fixture) requireSessions(t *testing.T, userID uuid.UUID, want int) {
	t.Helper()

	f.requireCount(t, "sessions", want, "SELECT count(*) FROM sessions WHERE user_id = $1", userID)
}

func (f *fixture) requireCeremonies(t *testing.T, want int) {
	t.Helper()

	f.requireCount(t, "ceremonies", want, "SELECT count(*) FROM passkey_ceremonies")
}

// requireFailures checks that want failed sign-ins are recorded, all with the method alone.
func (f *fixture) requireFailures(t *testing.T, want int) {
	t.Helper()

	f.requireCount(t, "failures", want, "SELECT count(*) FROM security_events WHERE kind = 'sign_in_failed'")
	f.requireCount(t, "failures with the method and the source alone", want, `
		SELECT count(*) FROM security_events WHERE kind = 'sign_in_failed' AND actor_user_id IS NULL
		AND target_user_id IS NULL AND ip IS NOT NULL AND detail = '{"method":"passkey"}'`)
}

// The tests in this file prove that a passkey signs its user in without an email address or a code (001/FR-021,
// 001/FR-023), that failures are recorded in bounded number (001/FR-043) and that signing in is recorded (001/FR-042).

// A passkey signs its user in without an email address, also while password sign-in is off and without the code of the
// authenticator, and the sign-in is recorded with its method.
func TestAPasskeySignsItsUserIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	d := newDevice()
	added := f.add(t, f.ada, d, laptop)
	f.exec(t, "INSERT INTO authenticators (user_id, created_at, confirmed_at) VALUES ($1, $2, $2)",
		f.ada.UserID, startedAt())
	f.passwordSignIn(t, false)
	f.clock.Advance(time.Hour)

	result, err := f.signIn(t, d, f.ada.UserID)
	if err != nil {
		t.Fatalf("FinishSignIn: %v", err)
	}

	session, err := f.sessions.Validate(context.Background(), result.Token)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}

	now := f.clock.Now()
	if session != result.Session || result.UserID != f.ada.UserID || session.UserID != f.ada.UserID ||
		!session.AuthenticatedAt.Equal(now) || session.IP != testClient().IP {
		t.Errorf("result = %+v, session = %+v; want one session of ada from her address now", result, session)
	}

	f.requireCount(t, "sign-ins recorded", 1, `
		SELECT count(*) FROM security_events WHERE kind = 'sign_in_succeeded' AND actor_user_id = $1
		AND target_user_id = $1 AND ip = $2 AND detail = '{"method":"passkey"}'`, f.ada.UserID, testClient().IP)
	f.requireCount(t, "users with the time of the sign-in", 1,
		"SELECT count(*) FROM users WHERE id = $1 AND last_sign_in_at = $2", f.ada.UserID, now)
	f.requireCount(t, "passkeys with the time of the sign-in", 1,
		"SELECT count(*) FROM passkeys WHERE id = $1 AND last_used_at = $2", added.ID, now)
	f.requireCeremonies(t, 0)
}

// The browser is asked for any passkey of this service, with the person verified.
func TestStartSignInAsksForAnyVerifiedPasskey(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.add(t, f.ada, newDevice(), laptop)

	var got struct {
		Challenge        string `json:"challenge"`
		Timeout          int    `json:"timeout"`
		RPID             string `json:"rpId"`
		UserVerification string `json:"userVerification"`
		AllowCredentials []any  `json:"allowCredentials"`
	}
	if err := json.Unmarshal(f.startSignIn(t, testClient()).Options, &got); err != nil {
		t.Fatalf("decoding the options: %v", err)
	}

	if got.Challenge == "" || got.Timeout != 300_000 || got.RPID != "tonesmith.example.com" ||
		got.UserVerification != "required" || len(got.AllowCredentials) != 0 {
		t.Errorf("options = %+v, want a challenge for 5 minutes, the host, verification and no passkey named", got)
	}
}

// Every answer that does not hold gets the one error, signs nobody in and uses its ceremony up.
func TestFinishSignInRefusesAnAnswerThatDoesNotHold(t *testing.T) {
	t.Parallel()

	for name, answer := range map[string]func(t *testing.T, f *fixture, d device, options json.RawMessage) json.RawMessage{
		"no answer": func(*testing.T, *fixture, device, json.RawMessage) json.RawMessage {
			return json.RawMessage(`{}`)
		},
		"the person was not verified": func(t *testing.T, f *fixture, d device, options json.RawMessage) json.RawMessage {
			t.Helper()

			d.options.UserNotVerified = true

			return d.get(t, options, f.ada.UserID)
		},
		"another origin": func(t *testing.T, f *fixture, d device, options json.RawMessage) json.RawMessage {
			t.Helper()

			d.rp.Origin = "https://phishing.example.net"

			return d.get(t, options, f.ada.UserID)
		},
		"another key": func(t *testing.T, f *fixture, d device, options json.RawMessage) json.RawMessage {
			t.Helper()

			d.credential.Key = newDevice().credential.Key

			return d.get(t, options, f.ada.UserID)
		},
		"the challenge of another ceremony": func(t *testing.T, f *fixture, d device, _ json.RawMessage) json.RawMessage {
			t.Helper()

			other := f.startSignIn(t, testClient())
			answer := d.get(t, other.Options, f.ada.UserID)
			// Only the ceremony under test stays, as the cases count what is left.
			f.exec(t, "DELETE FROM passkey_ceremonies WHERE id = $1", other.ID)

			return answer
		},
		"an unknown passkey": func(t *testing.T, f *fixture, _ device, options json.RawMessage) json.RawMessage {
			t.Helper()

			return newDevice().get(t, options, f.ada.UserID)
		},
		"the passkey of another user": func(t *testing.T, f *fixture, d device, options json.RawMessage) json.RawMessage {
			t.Helper()

			return d.get(t, options, f.user(t, "bob@example.com").UserID)
		},
		"an unknown user": func(t *testing.T, _ *fixture, d device, options json.RawMessage) json.RawMessage {
			t.Helper()

			return d.get(t, options, uuid.NewV7())
		},
		"a disabled account": func(t *testing.T, f *fixture, d device, options json.RawMessage) json.RawMessage {
			t.Helper()

			f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", f.ada.UserID)

			return d.get(t, options, f.ada.UserID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			d := newDevice()
			f.add(t, f.ada, d, laptop)
			ceremony := f.startSignIn(t, testClient())

			result, err := f.finishSignIn(ceremony.ID, answer(t, f, d, ceremony.Options))
			requireError(t, err, passkey.ErrRefused)

			if result != (auth.SignInResult{}) {
				t.Errorf("result = %+v, want none", result)
			}

			f.requireSessions(t, f.ada.UserID, 1) // the one she added the passkey in
			f.requireCount(t, "used passkeys", 0, "SELECT count(*) FROM passkeys WHERE last_used_at IS NOT NULL")
			f.requireCeremonies(t, 0)
			f.requireFailures(t, 1)
		})
	}
}

// The counter of a passkey is stored at each sign-in, and an answer whose counter went back comes from a copy.
func TestFinishSignInRefusesACounterThatWentBack(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	d := newDevice()
	f.add(t, f.ada, d, laptop)

	for _, step := range []struct {
		counter uint32
		want    error
	}{{5, nil}, {4, passkey.ErrRefused}, {6, nil}, {5, passkey.ErrRefused}} {
		d.credential.Counter = step.counter

		if _, err := f.signIn(t, d, f.ada.UserID); !errors.Is(err, step.want) {
			t.Fatalf("signing in with the counter at %d: %v, want %v", step.counter, err, step.want)
		}
	}
}

func TestASignInCeremonyWorksOnceForFiveMinutes(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	d := newDevice()
	f.add(t, f.ada, d, laptop)

	ceremony, late := f.startSignIn(t, testClient()), f.startSignIn(t, testClient())
	answer := d.get(t, ceremony.Options, f.ada.UserID)

	f.clock.Advance(5*time.Minute - time.Second)

	// Holding the ceremony makes both wait for it, so they are in flight together.
	ctx := context.Background()

	blocker, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = blocker.Rollback(ctx) })

	_, err = blocker.Exec(ctx, "SELECT 1 FROM passkey_ceremonies WHERE id = $1 FOR UPDATE", ceremony.ID)
	if err != nil {
		t.Fatalf("locking the ceremony: %v", err)
	}

	finished := make(chan error, 2)

	for range 2 {
		go func() {
			_, finishErr := f.finishSignIn(ceremony.ID, answer)
			finished <- finishErr
		}()
	}

	testutil.AwaitLockWaiters(t, f.pool, 2)

	if err = blocker.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	first, second := <-finished, <-finished
	if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), passkey.ErrRefused) {
		t.Errorf("the sign-ins = %v and %v, want one done and one refused", first, second)
	}

	f.clock.Advance(time.Second)

	_, err = f.finishSignIn(late.ID, d.get(t, late.Options, f.ada.UserID))
	requireError(t, err, passkey.ErrRefused)
	f.requireSessions(t, f.ada.UserID, 2)
}

// A ceremony is good only for what it was started for.
func TestACeremonyDoesNotServeTheOtherPurpose(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	d := newDevice()
	f.add(t, f.ada, d, laptop)

	adding, signingIn := f.start(t, f.ada), f.startSignIn(t, testClient())

	_, err := f.finishSignIn(adding.ID, d.get(t, adding.Options, f.ada.UserID))
	requireError(t, err, passkey.ErrRefused)

	_, err = f.finish(f.ada, signingIn.ID, "Other", newDevice().create(t, adding.Options))
	requireError(t, err, passkey.ErrRefused)

	f.requireCeremonies(t, 2)
	f.requireNames(t, f.ada, laptop)
	f.requireSessions(t, f.ada.UserID, 1)
}

// A passkey that is removed, or an account that is disabled, while the sign-in finishes signs nobody in.
func TestFinishSignInSeesAChangeMadeMeanwhile(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]string{
		"the passkey is removed":  "DELETE FROM passkeys WHERE user_id = $1",
		"the account is disabled": "UPDATE users SET status = 'disabled' WHERE id = $1",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			ctx := context.Background()
			d := newDevice()
			f.add(t, f.ada, d, laptop)
			ceremony := f.startSignIn(t, testClient())
			answer := d.get(t, ceremony.Options, f.ada.UserID)

			changing, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}

			t.Cleanup(func() { _ = changing.Rollback(ctx) })

			// Both changes lock the user first.
			for _, statement := range []string{"SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE", change} {
				if _, err = changing.Exec(ctx, statement, f.ada.UserID); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}

			finished := make(chan error, 1)

			go func() {
				_, finishErr := f.finishSignIn(ceremony.ID, answer)
				finished <- finishErr
			}()

			testutil.AwaitLockWaiters(t, f.pool, 1)

			if err = changing.Commit(ctx); err != nil {
				t.Fatalf("Commit: %v", err)
			}

			requireError(t, <-finished, passkey.ErrRefused)
			f.requireSessions(t, f.ada.UserID, 1)
		})
	}
}

// A client that hangs up neither keeps its refused answer off the record nor leaves a right one half done, whether it
// is gone before the ceremony is taken or while the account is being looked at.
func TestFinishSignInGoesOnWhenTheClientHangsUp(t *testing.T) {
	t.Parallel()

	for _, gone := range []string{"at once", "while waiting for the account"} {
		for _, refused := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, refused %v", gone, refused), func(t *testing.T) {
				t.Parallel()

				finishAfterHangingUp(t, gone == "at once", refused)
			})
		}
	}
}

// finishAfterHangingUp finishes a sign-in for a client that is gone before or during it.
func finishAfterHangingUp(t *testing.T, atOnce, refused bool) {
	t.Helper()

	f := newFixture(t)
	d := newDevice()
	f.add(t, f.ada, d, laptop)
	ceremony := f.startSignIn(t, testClient())
	answer := d.get(t, ceremony.Options, f.ada.UserID)

	if refused {
		f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", f.ada.UserID)
	}

	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()

	blocker, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = blocker.Rollback(context.Background()) })

	if atOnce {
		hangUp()
	} else {
		_, err = blocker.Exec(context.Background(), "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", f.ada.UserID)
		if err != nil {
			t.Fatalf("locking the user: %v", err)
		}
	}

	var result auth.SignInResult

	finished := make(chan error, 1)

	go func() {
		var finishErr error

		result, finishErr = f.passkeys.FinishSignIn(ctx, passkey.SignInInput{
			CeremonyID: ceremony.ID, Credential: answer, Client: testClient(),
		})
		finished <- finishErr
	}()

	if !atOnce {
		testutil.AwaitLockWaiters(t, f.pool, 1)
		hangUp()
		// A statement that ends with the request is cancelled well within this time.
		time.Sleep(200 * time.Millisecond)
	}

	if err = blocker.Rollback(context.Background()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	err = <-finished
	f.requireCeremonies(t, 0)

	if refused {
		requireError(t, err, passkey.ErrRefused)
		f.requireFailures(t, 1)

		return
	}

	if err != nil {
		t.Fatalf("FinishSignIn: %v", err)
	}

	testutil.RegisterSecret(t, result.Token)
	f.requireSessions(t, f.ada.UserID, 2)
}

// Failures are recorded once per source and quarter of an hour, however many there are.
func TestFailedSignInsAreRecordedOncePerSourceAndQuarterOfAnHour(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	fail := func(ip string) {
		_, err := f.passkeys.FinishSignIn(context.Background(), passkey.SignInInput{
			CeremonyID: uuid.NewV7(), Credential: json.RawMessage(`{}`),
			Client: auth.ClientInfo{IP: netip.MustParseAddr(ip)},
		})
		requireError(t, err, passkey.ErrRefused)
	}

	fail("192.0.2.7")
	fail("192.0.2.7")
	f.requireFailures(t, 1)

	fail("192.0.2.8")
	f.requireFailures(t, 2)

	f.clock.Advance(15 * time.Minute)
	fail("192.0.2.7")
	f.requireFailures(t, 3)
}

// Anybody can start a sign-in, so a source has at most 100 open, a /64 network being one source.
func TestStartSignInLimitsTheOpenCeremoniesPerSource(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	from := func(ip string) auth.ClientInfo { return auth.ClientInfo{IP: netip.MustParseAddr(ip)} }
	requireTooMany := func(ip string) {
		t.Helper()

		_, err := f.passkeys.StartSignIn(context.Background(), from(ip))
		requireError(t, err, passkey.ErrTooManySignIns)
	}

	first := f.startSignIn(t, from("2001:db8:1:2::1"))
	f.exec(t, `INSERT INTO passkey_ceremonies (id, intent, data, expires_at, source)
		SELECT gen_random_uuid(), intent, data, expires_at, source FROM passkey_ceremonies, generate_series(1, 98)`)
	f.startSignIn(t, from("2001:db8:1:2::1")) // the hundredth

	requireTooMany("2001:db8:1:2:ffff::9")
	f.requireCeremonies(t, 100)
	f.startSignIn(t, from("2001:db8:1:3::1"))

	// One that is finished frees its place, whether or not it signs anybody in.
	_, err := f.finishSignIn(first.ID, json.RawMessage(`{}`))
	requireError(t, err, passkey.ErrRefused)
	f.startSignIn(t, from("2001:db8:1:2::1"))
	requireTooMany("2001:db8:1:2::1")

	// Those that never are free it when they expire, and the next start removes them.
	f.clock.Advance(5 * time.Minute)
	f.startSignIn(t, from("2001:db8:1:2::1"))
	f.requireCeremonies(t, 1)
}

// Starts that run at the same moment cannot pass the limit together.
func TestConcurrentStartsKeepTheLimitOfASource(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()

	f.startSignIn(t, testClient())
	f.exec(t, `INSERT INTO passkey_ceremonies (id, intent, data, expires_at, source)
		SELECT gen_random_uuid(), intent, data, expires_at, source FROM passkey_ceremonies, generate_series(1, 98)`)
	// Each start stops at its insert, so that without an order between them both would have counted 99.
	f.exec(t, `CREATE FUNCTION hold_insert() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN PERFORM pg_advisory_xact_lock_shared(1); RETURN NEW; END $$`)
	f.exec(t, `CREATE TRIGGER hold_insert BEFORE INSERT ON passkey_ceremonies
		FOR EACH ROW EXECUTE FUNCTION hold_insert()`)

	blocker, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = blocker.Rollback(ctx) })

	if _, err = blocker.Exec(ctx, "SELECT pg_advisory_xact_lock(1)"); err != nil {
		t.Fatalf("holding the inserts: %v", err)
	}

	started := make(chan error, 2)

	for range 2 {
		go func() {
			_, startErr := f.passkeys.StartSignIn(ctx, testClient())
			started <- startErr
		}()
	}

	testutil.AwaitLockWaiters(t, f.pool, 2)

	if err = blocker.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	first, second := <-started, <-started
	if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), passkey.ErrTooManySignIns) {
		t.Errorf("the starts = %v and %v, want one done and one refused", first, second)
	}

	f.requireCeremonies(t, 100)
}

// Some password managers, such as Keeper, give the output of an extension that nobody asked for.
func TestAnExtensionThatNobodyAskedForIsIgnored(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	d := newDevice()

	ceremony := f.start(t, f.ada)

	_, err := f.finish(f.ada, ceremony.ID, "Manager", withCredProps(t, d.create(t, ceremony.Options)))
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	f.requireNames(t, f.ada, "Manager")

	started := f.startSignIn(t, testClient())

	result, err := f.finishSignIn(started.ID, withCredProps(t, d.get(t, started.Options, f.ada.UserID)))
	if err != nil {
		t.Fatalf("FinishSignIn: %v", err)
	}

	testutil.RegisterSecret(t, result.Token)

	if result.Session.UserID != f.ada.UserID {
		t.Errorf("signed in %v, want ada", result.Session.UserID)
	}
}

// withCredProps returns answer with the output of the credProps extension.
func withCredProps(t *testing.T, answer json.RawMessage) json.RawMessage {
	t.Helper()

	var fields map[string]any
	if err := json.Unmarshal(answer, &fields); err != nil {
		t.Fatalf("decoding the answer: %v", err)
	}

	fields["clientExtensionResults"] = map[string]any{"credProps": map[string]any{"rk": true}}

	changed, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("encoding the answer: %v", err)
	}

	return changed
}
