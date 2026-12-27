package auth_test

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/authelia/otp/totp"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file and in recovery_test.go prove what protects a password with an authenticator app: one app per
// user with a password, in effect only after a right code (001/FR-017), ten recovery codes, each usable once, that can
// be replaced (001/FR-019), codes that work once and around their half-minute only (001/FR-018), and changes that need
// a sign-in within the last five minutes (001/FR-014).

// authenticatorFixture is the service of the authenticator apps on an account fixture, with ada, who has a password and
// is signed in.
type authenticatorFixture struct {
	*accountFixture

	t              *testing.T
	db             *store.DB
	authenticators *auth.Authenticators
	codes          []string // the recovery codes that the last confirmation gave
	ada            uuid.UUID
	session        auth.Session
}

func newAuthenticatorFixture(t *testing.T) *authenticatorFixture {
	t.Helper()

	f := &authenticatorFixture{accountFixture: newAccountFixture(t), t: t}
	f.db = store.NewDB(f.pool)

	key := config.EncryptionKey{ID: "k1", Key: bytes.Repeat([]byte{7}, 32)}
	testutil.RegisterEncryptionKeys(t, key)

	keyring, err := secrets.NewKeyring([]config.EncryptionKey{key}, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	f.authenticators = auth.NewAuthenticators(auth.AuthenticatorsConfig{
		DB: f.db,
		Settings: settings.NewService(settings.Config{
			DB: f.db, Registry: settings.Default(), Keyring: keyring, Clock: f.clock,
		}),
		Clock:  f.clock,
		Random: clock.NewFakeRandom(),
	})
	f.signIn = f.signInWithCodes(t)
	f.ada = f.createUser(t, adaEmail, adaPassword, f.hasher)
	f.session = f.signedIn(t, f.ada, accountIP)

	return f
}

// signInWithCodes returns the password sign-in of f that checks the codes of the authenticator apps.
func (f *authenticatorFixture) signInWithCodes(t *testing.T) *auth.PasswordSignIn {
	t.Helper()

	signIn, err := auth.NewPasswordSignIn(t.Context(), auth.PasswordSignInConfig{
		DB:             f.db,
		Hasher:         f.hasher,
		Throttle:       auth.NewThrottle(f.db, f.clock, nil),
		Sessions:       f.sessions,
		Authenticators: f.authenticators,
		Clock:          f.clock,
	})
	if err != nil {
		t.Fatalf("NewPasswordSignIn: %v", err)
	}

	return signIn
}

// start starts a setup for ada and returns its key.
func (f *authenticatorFixture) start(t *testing.T) string {
	t.Helper()

	setup, err := f.authenticators.Start(context.Background(), f.ada, f.session.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	testutil.RegisterSecret(t, setup.Key)

	return setup.Key
}

// registerCodes registers recovery codes with the leak audit, as shown and as they are hashed.
func (f *authenticatorFixture) registerCodes(codes []string) {
	for _, code := range codes {
		testutil.RegisterSecret(f.t, code, strings.ReplaceAll(code, "-", ""))
	}
}

func (f *authenticatorFixture) confirm(code string) error {
	codes, err := f.authenticators.Confirm(context.Background(), f.ada, f.session.ID, code, authenticatorClient())
	if err == nil {
		f.codes = codes
		f.registerCodes(codes)
	}

	return err //nolint:wrapcheck // compared with the sentinels
}

func (f *authenticatorFixture) remove() error {
	return f.authenticators.Remove( //nolint:wrapcheck // compared with the sentinels
		context.Background(), f.ada, f.session.ID, authenticatorClient(),
	)
}

func (f *authenticatorFixture) check(userID uuid.UUID, code string) error {
	return f.db.InTx(context.Background(), func(tx store.Tx) error { //nolint:wrapcheck // compared with the sentinels
		return f.authenticators.CheckCodeIn(context.Background(), tx, userID, code)
	})
}

// code returns the code that an app with key shows the given time after now.
func (f *authenticatorFixture) code(t *testing.T, key string, after time.Duration) string {
	t.Helper()

	code, err := totp.GenerateCode(key, f.clock.Now().Add(after))
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	return code
}

// setUp gives ada a confirmed authenticator, moves the clock past the code that confirmed it and returns the key.
func (f *authenticatorFixture) setUp(t *testing.T) string {
	t.Helper()

	key := f.start(t)
	if err := f.confirm(f.code(t, key, 0)); err != nil {
		t.Fatalf("Confirm: %v", err)
	}

	f.clock.Advance(time.Minute)

	return key
}

// stored returns how many authenticators and how many keys of them are stored.
func (f *authenticatorFixture) stored(t *testing.T) [2]int {
	t.Helper()

	var n [2]int

	err := f.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM authenticators),
		(SELECT count(*) FROM settings WHERE key = 'auth.authenticator_key')`).Scan(&n[0], &n[1])
	if err != nil {
		t.Fatalf("counting the authenticators: %v", err)
	}

	return n
}

func authenticatorClient() auth.ClientInfo {
	return auth.ClientInfo{UserAgent: firefox, IP: netip.MustParseAddr(accountIP)}
}

func TestAnAuthenticatorTakesNoEffectWithoutACorrectCode(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	other := f.signedIn(t, f.ada, otherIP)
	key := f.start(t)
	code := f.code(t, key, 0)

	if err := f.check(f.ada, code); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("CheckCodeIn before the confirmation = %v, want auth.ErrWrongCode", err)
	}

	for _, wrong := range []string{f.code(t, key, time.Hour), "12345"} {
		if err := f.confirm(wrong); !errors.Is(err, auth.ErrWrongCode) {
			t.Errorf("Confirm with a wrong code = %v, want auth.ErrWrongCode", err)
		}
	}

	if ids := f.sessionIDs(t, f.ada); !ids[other.ID] || len(f.events(t)) != 0 {
		t.Errorf("a refused confirmation left the sessions %v and the events %+v", ids, f.events(t))
	}

	if err := f.check(f.ada, code); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("CheckCodeIn after a refused confirmation = %v, want auth.ErrWrongCode", err)
	}
}

func TestConfirmingAnAuthenticatorEndsTheOtherSessions(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.signedIn(t, f.ada, otherIP)
	bob := f.createUser(t, bobEmail, adaPassword, f.hasher)
	bobs := f.signedIn(t, bob, otherIP)
	key := f.start(t)

	if err := f.confirm(f.code(t, key, 0)); err != nil {
		t.Fatalf("Confirm: %v", err)
	}

	if ids := f.sessionIDs(t, f.ada); !ids[f.session.ID] || len(ids) != 1 {
		t.Errorf("ada's sessions = %v, want only the current one %v", ids, f.session.ID)
	}

	if !f.sessionIDs(t, bob)[bobs.ID] {
		t.Error("another user's session was ended")
	}

	want := signInEvent{
		Kind:       "authenticator_added",
		Actor:      f.ada,
		Target:     f.ada,
		IP:         accountIP,
		OccurredAt: attemptedAt(),
		Detail:     "{}",
	}
	if events := f.events(t); len(events) != 1 || events[0] != want {
		t.Errorf("events = %+v, want %+v", events, want)
	}

	if err := f.confirm(f.code(t, key, 30*time.Second)); !errors.Is(err, auth.ErrNoAuthenticatorSetup) {
		t.Errorf("Confirm again = %v, want auth.ErrNoAuthenticatorSetup", err)
	}
}

func TestTheSetupShowsTheKeyAsAnImageToo(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)

	setup, err := f.authenticators.Start(context.Background(), f.ada, f.session.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	testutil.RegisterSecret(t, setup.Key)

	if len(setup.Key) != 32 { // 20 bytes in base32
		t.Errorf("the key has %d characters, want 32", len(setup.Key))
	}

	if _, err = png.Decode(bytes.NewReader(setup.QRCode)); err != nil {
		t.Errorf("the QR code is no PNG: %v", err)
	}
}

func TestStartingAgainMakesANewKeyUntilOneIsConfirmed(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	earlier := f.start(t)
	key := f.start(t)

	if err := f.confirm(f.code(t, earlier, 0)); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("Confirm with a code of the earlier key = %v, want auth.ErrWrongCode", err)
	}

	if err := f.confirm(f.code(t, key, 0)); err != nil {
		t.Fatalf("Confirm: %v", err)
	}

	if _, err := f.authenticators.Start(context.Background(), f.ada, f.session.ID); !errors.Is(err,
		auth.ErrAuthenticatorExists) {
		t.Errorf("Start with a confirmed authenticator = %v, want auth.ErrAuthenticatorExists", err)
	}

	if err := f.check(f.ada, f.code(t, key, 30*time.Second)); err != nil {
		t.Errorf("CheckCodeIn after a refused start = %v, want the confirmed key to work", err)
	}
}

func TestStartIsRefusedWithoutAPassword(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	bob := f.createUser(t, bobEmail, "", f.hasher)

	_, err := f.authenticators.Start(context.Background(), bob, f.signedIn(t, bob, otherIP).ID)
	if !errors.Is(err, auth.ErrPasswordRequired) {
		t.Errorf("Start without a password = %v, want auth.ErrPasswordRequired", err)
	}
}

func TestACodeIsAcceptedOnceAndOnlyAroundItsTimeStep(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.start(t)
	confirming := f.code(t, key, 0)

	if err := f.confirm(confirming); err != nil {
		t.Fatalf("Confirm: %v", err)
	}

	if err := f.check(f.ada, confirming); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("CheckCodeIn with the code of the confirmation = %v, want auth.ErrWrongCode", err)
	}

	f.clock.Advance(5 * time.Minute)

	for _, tt := range []struct {
		name  string
		after time.Duration
		want  error
	}{
		{"two steps before", -time.Minute, auth.ErrWrongCode},
		{"two steps after", time.Minute, auth.ErrWrongCode},
		{"the step before", -30 * time.Second, nil},
		{"the step before again", -30 * time.Second, auth.ErrWrongCode},
		{"the step after", 30 * time.Second, nil},
		{"a step before the last accepted one", 0, auth.ErrWrongCode},
	} {
		if err := f.check(f.ada, f.code(t, key, tt.after)); !errors.Is(err, tt.want) {
			t.Errorf("CheckCodeIn with the code of %s = %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestACodeWorksForItsOwnerAlone(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)
	bob := f.createUser(t, bobEmail, adaPassword, f.hasher)

	if err := f.check(bob, f.code(t, key, 0)); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("CheckCodeIn for another user = %v, want auth.ErrWrongCode", err)
	}

	session := f.signedIn(t, bob, otherIP)
	if err := f.authenticators.Remove(context.Background(), bob, session.ID, authenticatorClient()); err != nil {
		t.Fatalf("Remove by another user: %v", err)
	}

	if err := f.check(f.ada, f.code(t, key, 0)); err != nil {
		t.Errorf("CheckCodeIn after another user's removal: %v", err)
	}
}

func TestRemovingAnAuthenticatorDeletesItsKey(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)

	for range 2 { // the second removal finds nothing and records nothing
		if err := f.remove(); err != nil {
			t.Fatalf("Remove: %v", err)
		}
	}

	if n := f.stored(t); n != [2]int{} {
		t.Errorf("authenticators and keys after the removal = %v, want none", n)
	}

	if err := f.check(f.ada, f.code(t, key, 0)); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("CheckCodeIn after the removal = %v, want auth.ErrWrongCode", err)
	}

	want := signInEvent{
		Kind: "authenticator_removed", Actor: f.ada, Target: f.ada, IP: accountIP,
		OccurredAt: attemptedAt().Add(time.Minute), Detail: "{}",
	}
	if events := f.events(t); len(events) != 2 || events[1] != want {
		t.Errorf("events = %+v, want authenticator_added and %+v", events, want)
	}
}

func TestRemovingAWaitingSetupRecordsNothing(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.start(t)

	if err := f.remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	if n := f.stored(t); n != [2]int{} || len(f.events(t)) != 0 {
		t.Errorf("authenticators and keys = %v, events = %+v; want none", n, f.events(t))
	}
}

func TestChangingAnAuthenticatorNeedsARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.start(t)

	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	_, startErr := f.authenticators.Start(context.Background(), f.ada, f.session.ID)

	for name, err := range map[string]error{
		"Start": startErr, "Confirm": f.confirm(f.code(t, key, 0)), "Remove": f.remove(),
	} {
		if !errors.Is(err, auth.ErrReconfirmationRequired) {
			t.Errorf("%s without a recent sign-in = %v, want auth.ErrReconfirmationRequired", name, err)
		}
	}

	if n := f.stored(t); n != [2]int{1, 1} {
		t.Errorf("authenticators and keys = %v, want the waiting setup kept", n)
	}
}

func TestTheKeyIsStoredEncrypted(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)

	var exposed int

	err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM settings
		WHERE key = 'auth.authenticator_key' AND user_id = $1 AND (value IS NOT NULL OR ciphertext IS NULL
			OR position(convert_to($2, 'UTF8') IN ciphertext) > 0)`, f.ada, key).Scan(&exposed)
	if err != nil || exposed != 0 || f.stored(t) != [2]int{1, 1} {
		t.Errorf("keys stored in the clear = %d, %v; want one encrypted key", exposed, err)
	}
}

// Another user's session, a session that ended and a disabled account change nothing of anybody.
func TestChangingAnAuthenticatorNeedsASessionOfTheUser(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)
	bob := f.createUser(t, bobEmail, adaPassword, f.hasher)
	bobs := f.signedIn(t, bob, otherIP)
	ctx := context.Background()

	refused := func(t *testing.T, userID, sessionID uuid.UUID) {
		t.Helper()

		_, start := f.authenticators.Start(ctx, userID, sessionID)
		_, confirm := f.authenticators.Confirm(ctx, userID, sessionID, f.code(t, key, 0), authenticatorClient())
		_, renew := f.authenticators.RenewRecoveryCodes(ctx, userID, sessionID, authenticatorClient())
		remove := f.authenticators.Remove(ctx, userID, sessionID, authenticatorClient())

		for name, err := range map[string]error{
			"Start": start, "Confirm": confirm, "RenewRecoveryCodes": renew, "Remove": remove,
		} {
			if !errors.Is(err, auth.ErrNoSession) {
				t.Errorf("%s = %v, want auth.ErrNoSession", name, err)
			}
		}
	}

	refused(t, f.ada, bobs.ID)
	refused(t, bob, f.session.ID)
	f.disable(t, f.ada)
	refused(t, f.ada, f.session.ID)

	if n := f.stored(t); n != [2]int{1, 1} || f.left(t) != 10 || len(f.events(t)) != 1 {
		t.Errorf("stored = %v, codes left = %d, events = %+v; want everything as it was", n, f.left(t), f.events(t))
	}
}

func TestAChangeThatCannotBeRecordedIsNotMade(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	other := f.signedIn(t, f.ada, otherIP)
	key := f.start(t)
	f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT refuse CHECK (false) NOT VALID")

	if err := f.confirm(f.code(t, key, 0)); err == nil {
		t.Fatal("Confirm = nil, want the error of recording it")
	}

	if !f.sessionIDs(t, f.ada)[other.ID] || f.left(t) != 0 {
		t.Error("a confirmation without a record ended a session or made recovery codes")
	}

	f.exec(t, "ALTER TABLE security_events DROP CONSTRAINT refuse")

	if err := f.confirm(f.code(t, key, 0)); err != nil {
		t.Fatalf("Confirm with the same code afterwards: %v", err)
	}

	f.exec(t, "ALTER TABLE security_events ADD CONSTRAINT refuse CHECK (false) NOT VALID")

	if _, err := f.renew(); err == nil {
		t.Error("RenewRecoveryCodes = nil, want the error of recording it")
	}

	if err := f.useCode(f.codes[0]); err != nil {
		t.Errorf("an earlier code after a renewal without a record: %v", err)
	}

	if err := f.remove(); err == nil {
		t.Error("Remove = nil, want the error of recording it")
	}

	if n := f.stored(t); n != [2]int{1, 1} || f.left(t) != 9 {
		t.Errorf("stored = %v, codes left = %d; want the authenticator kept", n, f.left(t))
	}
}

// raceOnce runs accept in two transactions at once, the second while the first has not committed yet, and fails unless
// the first is accepted and the second is refused.
func (f *authenticatorFixture) raceOnce(t *testing.T, accept func(tx store.Tx) error) {
	t.Helper()

	accepted, commit := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(commit) })

	var (
		wg            sync.WaitGroup
		first, second error
	)

	wg.Go(func() {
		first = f.db.InTx(context.Background(), func(tx store.Tx) error {
			err := accept(tx)

			close(accepted)
			<-commit

			return err
		})
	})

	t.Cleanup(func() {
		release()
		wg.Wait()
	})

	<-accepted
	wg.Go(func() { second = f.db.InTx(context.Background(), accept) })
	testutil.AwaitLockWaiters(t, f.pool, 1)
	release()
	wg.Wait()

	if first != nil || !errors.Is(second, auth.ErrWrongCode) {
		t.Errorf("the first = %v, the second = %v; want nil and auth.ErrWrongCode", first, second)
	}
}

func TestOfTwoRequestsWithOneCodeOneSucceeds(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	code := f.code(t, f.setUp(t), 0)

	f.raceOnce(t, func(tx store.Tx) error {
		return f.authenticators.CheckCodeIn(context.Background(), tx, f.ada, code)
	})
}

// Of two confirmations at once, one confirms, and its recovery codes are the ones that stay.
func TestOfTwoConfirmationsAtOnceOneSucceeds(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	code := f.code(t, f.start(t), 0)

	var codes [2][]string

	var errs [2]error

	confirm := func(i int) func() {
		return func() {
			codes[i], errs[i] = f.authenticators.Confirm(
				context.Background(), f.ada, f.session.ID, code, authenticatorClient(),
			)
			f.registerCodes(codes[i])
		}
	}

	f.overlap(t, f.ada, confirm(0), confirm(1))

	if errs[0] != nil || !errors.Is(errs[1], auth.ErrNoAuthenticatorSetup) {
		t.Fatalf("Confirm = %v and %v, want nil and auth.ErrNoAuthenticatorSetup", errs[0], errs[1])
	}

	if err := f.useCode(codes[0][0]); err != nil || f.left(t) != 9 {
		t.Errorf("a code of the confirmation that won: %v, %d left", err, f.left(t))
	}
}

// Apps show the code as "123 456".
func TestACodeTypedWithASpaceIsAccepted(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.start(t)
	code := f.code(t, key, 0)

	if err := f.confirm(code[:3] + " " + code[3:]); err != nil {
		t.Fatalf("Confirm: %v", err)
	}

	code = f.code(t, key, 30*time.Second)
	if err := f.check(f.ada, " "+code[:3]+" "+code[3:]+" "); err != nil {
		t.Errorf("CheckCodeIn: %v", err)
	}
}

// Nobody could ever give a right code then, so it must show as a failure of the service and not as wrong codes.
func TestAConfirmedAuthenticatorWithoutAKeyIsNoWrongCode(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	key := f.setUp(t)
	f.exec(t, "DELETE FROM settings WHERE key = 'auth.authenticator_key'")

	if err := f.check(f.ada, f.code(t, key, 0)); err == nil || errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("CheckCodeIn = %v, want an error other than auth.ErrWrongCode", err)
	}
}

func TestAnAuthenticatorIsAddedWhenItIsConfirmed(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)

	requireAddedAt := func(want *time.Time) {
		t.Helper()

		got, err := f.authenticators.AddedAt(t.Context(), f.ada)
		if err != nil {
			t.Fatalf("AddedAt: %v", err)
		}

		if (got == nil) != (want == nil) || (got != nil && (!got.Equal(*want) || got.Location() != time.UTC)) {
			t.Errorf("AddedAt = %v, want %v", got, want)
		}
	}

	requireAddedAt(nil)

	key := f.start(t)
	requireAddedAt(nil) // a setup that waits is no authenticator

	f.clock.Advance(time.Minute)

	code, err := totp.GenerateCode(key, f.clock.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	if err = f.confirm(code); err != nil {
		t.Fatalf("Confirm: %v", err)
	}

	requireAddedAt(new(f.clock.Now().UTC()))
}
