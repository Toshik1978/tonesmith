package passkey_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/descope/virtualwebauthn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	publicURL = "https://tonesmith.example.com"
	adaEmail  = "ada@example.com"
	laptop    = "Laptop"
)

func startedAt() time.Time { return time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC) }

func testClient() auth.ClientInfo {
	return auth.ClientInfo{UserAgent: "Firefox", IP: netip.MustParseAddr("192.0.2.7")}
}

// The tests in this file prove that users add, list, rename and remove their passkeys (001/FR-022), only after a recent
// sign-in (001/FR-014), and never remove their last way to sign in (001/FR-025).

// device is an authenticator with one credential, which answers at the origin and for the host of rp.
type device struct {
	rp         virtualwebauthn.RelyingParty
	options    virtualwebauthn.AuthenticatorOptions
	credential virtualwebauthn.Credential
}

func newDevice() device {
	return device{
		rp:         virtualwebauthn.RelyingParty{ID: "tonesmith.example.com", Origin: publicURL},
		credential: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2),
	}
}

// create answers options, as the browser's toJSON gives it.
func (d device) create(t *testing.T, options json.RawMessage) json.RawMessage {
	t.Helper()

	parsed, err := virtualwebauthn.ParseAttestationOptions(string(options))
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}

	return json.RawMessage(virtualwebauthn.CreateAttestationResponse(
		d.rp, virtualwebauthn.NewAuthenticatorWithOptions(d.options), d.credential, *parsed,
	))
}

// fixture is the service on a fresh database, with ada, who has a password and is signed in.
type fixture struct {
	pool     *pgxpool.Pool
	clock    *clock.FakeClock
	sessions *auth.Sessions
	passkeys *passkey.Passkeys
	ada      auth.Session
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool := testutil.MigratedPool(t)
	f := &fixture{pool: pool, clock: clock.NewFakeClock(startedAt())}
	f.sessions = auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(pool), Clock: f.clock, Random: clock.NewFakeRandom(),
		IdleTimeout: 24 * time.Hour, AbsoluteTimeout: 48 * time.Hour,
	})
	f.passkeys = f.service(t, publicURL)
	f.ada = f.user(t, adaEmail)
	f.exec(t, "INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, 'hash', $2)",
		f.ada.UserID, startedAt())

	return f
}

func (f *fixture) service(t *testing.T, url string) *passkey.Passkeys {
	t.Helper()

	passkeys, err := passkey.New(passkey.Config{
		DB:       store.NewDB(f.pool),
		Sessions: f.sessions,
		Settings: settings.NewService(
			settings.Config{DB: store.NewDB(f.pool), Registry: settings.Default(), Clock: f.clock},
		),
		PublicURL: url,
		Clock:     f.clock,
		Random:    clock.NewFakeRandom(),
	})
	if err != nil {
		t.Fatalf("New(%q): %v", url, err)
	}

	return passkeys
}

// user stores a user without a password and returns a new session of theirs.
func (f *fixture) user(t *testing.T, email string) auth.Session {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO users (id, email, display_name, status, created_at)
		VALUES ($1, $2, 'Test User', 'active', $3)`, id, email, startedAt())

	return f.session(t, id)
}

// passwordSignIn turns password sign-in on or off.
func (f *fixture) passwordSignIn(t *testing.T, on bool) {
	t.Helper()

	f.exec(t, "DELETE FROM settings WHERE scope = 'instance' AND key = $1", settings.PasswordSignInKey)
	f.exec(t, "INSERT INTO settings (scope, key, value, updated_at) VALUES ('instance', $1, to_jsonb($2::boolean), $3)",
		settings.PasswordSignInKey, on, startedAt())
}

func (f *fixture) session(t *testing.T, userID uuid.UUID) auth.Session {
	t.Helper()

	session, _, err := f.sessions.Create(context.Background(), userID, testClient())
	if err != nil {
		t.Fatalf("Sessions.Create: %v", err)
	}

	return session
}

func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()

	// A statement that waits for a lock that is never given back fails instead of hanging.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := f.pool.Exec(ctx, query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func (f *fixture) start(t *testing.T, session auth.Session) passkey.Ceremony {
	t.Helper()

	ceremony, err := f.passkeys.Start(context.Background(), session.UserID, session.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	return ceremony
}

func (f *fixture) finish(
	session auth.Session,
	id uuid.UUID,
	name string,
	answer json.RawMessage,
) (passkey.Passkey, error) {
	return f.passkeys.Finish(context.Background(), passkey.FinishInput{ //nolint:wrapcheck // compared
		UserID: session.UserID, SessionID: session.ID,
		CeremonyID: id, Credential: answer, Name: name, Client: testClient(),
	})
}

// add adds a passkey on d to the user of session.
func (f *fixture) add(t *testing.T, session auth.Session, d device, name string) passkey.Passkey {
	t.Helper()

	ceremony := f.start(t, session)

	added, err := f.finish(session, ceremony.ID, name, d.create(t, ceremony.Options))
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}

	return added
}

// fill gives the user of session n passkeys without a device.
func (f *fixture) fill(t *testing.T, session auth.Session, n int) {
	t.Helper()

	f.exec(t, `INSERT INTO passkeys (id, user_id, credential_id, credential, name, created_at)
		SELECT gen_random_uuid(), $1, uuid_send(gen_random_uuid()), '{}', 'Key', $2 FROM generate_series(1, $3)`,
		session.UserID, startedAt(), n)
}

func (f *fixture) names(t *testing.T, session auth.Session) string {
	t.Helper()

	listed, err := f.passkeys.List(context.Background(), session.UserID)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	names := make([]string, len(listed))
	for i := range listed {
		names[i] = listed[i].Name
	}

	return strings.Join(names, ",")
}

func (f *fixture) requireNames(t *testing.T, session auth.Session, want string) {
	t.Helper()

	if got := f.names(t, session); got != want {
		t.Errorf("the passkeys are %q, want %q", got, want)
	}
}

// requireEvents checks that want events of kind are stored, all by and about ada from her address, without a detail.
func (f *fixture) requireEvents(t *testing.T, kind string, want int) {
	t.Helper()

	var all, asExpected int

	err := f.pool.QueryRow(context.Background(), `
		SELECT count(*), count(*) FILTER (WHERE actor_user_id = $2 AND target_user_id = $2 AND ip = $3 AND detail = '{}')
		FROM security_events WHERE kind = $1`, kind, f.ada.UserID, testClient().IP).Scan(&all, &asExpected)
	if err != nil {
		t.Fatalf("reading the security events: %v", err)
	}

	if all != want || asExpected != want {
		t.Errorf("%d %s events, %d of them as expected; want %d", all, kind, asExpected, want)
	}
}

func requireError(t *testing.T, err, want error) {
	t.Helper()

	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

// A user adds several passkeys and sees each with its name and dates; each addition is recorded.
func TestAddedPasskeysAreListedAndRecorded(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	added := f.add(t, f.ada, newDevice(), "  "+laptop+" ")
	f.clock.Advance(time.Minute)
	f.add(t, f.ada, newDevice(), "Phone")

	f.requireNames(t, f.ada, "Laptop,Phone")
	f.requireEvents(t, "passkey_added", 2)

	listed, err := f.passkeys.List(context.Background(), f.ada.UserID)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if len(listed) != 2 {
		t.Fatalf("%d passkeys, want 2", len(listed))
	}

	first := listed[0]
	if first.ID != added.ID || !first.CreatedAt.Equal(startedAt()) || first.LastUsedAt != nil {
		t.Errorf("first passkey = %+v, want %v, added at %v and never used", first, added.ID, startedAt())
	}
}

// The browser is asked for a passkey of this user that it can find without a name, with the person verified, and not on
// a device that has one already.
func TestStartAsksForADiscoverableVerifiedPasskey(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	d := newDevice()
	f.add(t, f.ada, d, laptop)

	type selection struct {
		ResidentKey        string `json:"residentKey"`
		RequireResidentKey bool   `json:"requireResidentKey"`
		UserVerification   string `json:"userVerification"`
	}

	type creationOptions struct {
		Timeout                int       `json:"timeout"`
		Attestation            string    `json:"attestation"`
		AuthenticatorSelection selection `json:"authenticatorSelection"`
	}

	raw := f.start(t, f.ada).Options

	var got creationOptions
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decoding the options: %v", err)
	}

	want := creationOptions{
		Timeout: 300_000, Attestation: "none", AuthenticatorSelection: selection{"required", true, "required"},
	}
	if got != want {
		t.Errorf("options = %+v, want %+v", got, want)
	}

	parsed, err := virtualwebauthn.ParseAttestationOptions(string(raw))
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}

	if parsed.RelyingPartyID != "tonesmith.example.com" || parsed.UserName != adaEmail {
		t.Errorf("options = %+v, want the host and ada", parsed)
	}

	if !bytes.Equal([]byte(parsed.UserID), f.ada.UserID[:]) {
		t.Errorf("user handle = %x, want the 16 bytes of the user's ID", parsed.UserID)
	}

	if !d.credential.IsExcludedForAttestation(*parsed) {
		t.Error("the device that has a passkey already is not excluded")
	}
}

// An answer that does not hold is refused with the one error, and adds nothing.
func TestFinishRefusesAnAnswerThatDoesNotHold(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for name, answer := range map[string]func(t *testing.T, options json.RawMessage) json.RawMessage{
		"the person was not verified": func(t *testing.T, options json.RawMessage) json.RawMessage {
			t.Helper()

			d := newDevice()
			d.options.UserNotVerified = true

			return d.create(t, options)
		},
		"another origin": func(t *testing.T, options json.RawMessage) json.RawMessage {
			t.Helper()

			d := newDevice()
			d.rp.Origin = "https://phishing.example.net"

			return d.create(t, options)
		},
		"the challenge of another ceremony": func(t *testing.T, _ json.RawMessage) json.RawMessage {
			t.Helper()

			return newDevice().create(t, f.start(t, f.ada).Options)
		},
		"no answer of a device": func(*testing.T, json.RawMessage) json.RawMessage {
			return json.RawMessage(`{"id":"x"}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ceremony := f.start(t, f.ada)

			_, err := f.finish(f.ada, ceremony.ID, laptop, answer(t, ceremony.Options))
			requireError(t, err, passkey.ErrRefused)

			// The refused ceremony is used up: a good answer comes too late.
			_, err = f.finish(f.ada, ceremony.ID, laptop, newDevice().create(t, ceremony.Options))
			requireError(t, err, passkey.ErrRefused)

			f.requireNames(t, f.ada, "")
			f.requireEvents(t, "passkey_added", 0)
		})
	}
}

func TestACeremonyWorksOnceForFiveMinutesInItsSession(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	bob := f.user(t, "bob@example.com")
	ceremony := f.start(t, f.ada)

	// Neither another session of the user nor another user can finish it, and it stays open for its own session.
	for _, session := range []auth.Session{f.session(t, f.ada.UserID), bob} {
		_, err := f.finish(session, ceremony.ID, laptop, newDevice().create(t, ceremony.Options))
		requireError(t, err, passkey.ErrRefused)
	}

	f.clock.Advance(5*time.Minute - time.Second)

	if _, err := f.finish(f.ada, ceremony.ID, laptop, newDevice().create(t, ceremony.Options)); err != nil {
		t.Fatalf("Finish just before the ceremony ends: %v", err)
	}

	_, err := f.finish(f.ada, ceremony.ID, "Again", newDevice().create(t, ceremony.Options))
	requireError(t, err, passkey.ErrRefused)

	f.requireNames(t, f.ada, laptop)
	f.requireNames(t, bob, "")

	session := f.session(t, f.ada.UserID)
	late := f.start(t, session)
	f.clock.Advance(5 * time.Minute)

	_, err = f.finish(session, late.ID, "Late", newDevice().create(t, late.Options))
	requireError(t, err, passkey.ErrRefused)
}

// A session that ends while its passkey is being added adds none: whoever ended it wants its holder out.
func TestStartingAgainReplacesTheEarlierStartOfTheSession(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	session := f.ada
	elsewhere := f.session(t, session.UserID)

	earlier, others := f.start(t, session), f.start(t, elsewhere)
	latest := f.start(t, session)

	f.requireCeremonies(t, 2)

	d := newDevice()
	_, err := f.finish(session, earlier.ID, "Phone", d.create(t, earlier.Options))
	requireError(t, err, passkey.ErrRefused)

	if _, err = f.finish(session, latest.ID, "Phone", d.create(t, latest.Options)); err != nil {
		t.Errorf("finishing the latest start: %v", err)
	}

	if _, err = f.finish(elsewhere, others.ID, "Laptop", newDevice().create(t, others.Options)); err != nil {
		t.Errorf("finishing the start of another session: %v", err)
	}
}

func TestFinishAddsNothingForASessionThatEnds(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	ceremony := f.start(t, f.ada)
	answer := newDevice().create(t, ceremony.Options)

	blocker, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = blocker.Rollback(ctx) })

	if _, err = blocker.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", f.ada.UserID); err != nil {
		t.Fatalf("locking the user: %v", err)
	}

	finished := make(chan error, 1)

	go func() {
		_, finishErr := f.finish(f.ada, ceremony.ID, laptop, answer)
		finished <- finishErr
	}()

	testutil.AwaitLockWaiters(t, f.pool, 1)
	f.exec(t, "DELETE FROM sessions WHERE id = $1", f.ada.ID)

	if err = blocker.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	requireError(t, <-finished, auth.ErrNoSession)
	f.requireNames(t, f.ada, "")
}

// Adding a passkey needs a recent sign-in, when it is finished as well as when it is started: the sign-in that was
// recent at the start may no longer be.
func TestFinishRequiresARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.clock.Advance(auth.ReconfirmationWindow - time.Minute)
	ceremony := f.start(t, f.ada)
	f.clock.Advance(time.Minute + time.Second)

	_, err := f.finish(f.ada, ceremony.ID, laptop, newDevice().create(t, ceremony.Options))
	requireError(t, err, auth.ErrReconfirmationRequired)

	f.requireNames(t, f.ada, "")
	f.requireEvents(t, "passkey_added", 0)
}

func TestStartRequiresARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	_, err := f.passkeys.Start(context.Background(), f.ada.UserID, f.ada.ID)
	requireError(t, err, auth.ErrReconfirmationRequired)
}

func TestAUserHasAtMostTwentyPasskeys(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fill(t, f.ada, 19)

	elsewhere := f.session(t, f.ada.UserID)

	ceremony, second := f.start(t, f.ada), f.start(t, elsewhere)
	if _, err := f.finish(f.ada, ceremony.ID, laptop, newDevice().create(t, ceremony.Options)); err != nil {
		t.Fatalf("adding the 20th passkey: %v", err)
	}

	_, err := f.finish(elsewhere, second.ID, "One more", newDevice().create(t, second.Options))
	requireError(t, err, passkey.ErrLimitReached)

	_, err = f.passkeys.Start(context.Background(), f.ada.UserID, f.ada.ID)
	requireError(t, err, passkey.ErrLimitReached)
}

// Additions that finish at the same moment do not pass the limit together.
func TestConcurrentAdditionsKeepTheLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	f.fill(t, f.ada, 19)
	// Each addition comes from a session of its own, so that only the user's lock can order them.
	sessions := []auth.Session{f.ada, f.session(t, f.ada.UserID)}
	ceremonies := make([]passkey.Ceremony, len(sessions))
	answers := make([]json.RawMessage, len(sessions))

	for i := range sessions {
		ceremonies[i] = f.start(t, sessions[i])
		answers[i] = newDevice().create(t, ceremonies[i].Options)
	}

	blocker, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = blocker.Rollback(ctx) })

	if _, err = blocker.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", f.ada.UserID); err != nil {
		t.Fatalf("locking the user: %v", err)
	}

	finished := make(chan error, len(sessions))

	for i := range sessions {
		go func() {
			_, finishErr := f.finish(sessions[i], ceremonies[i].ID, laptop, answers[i])
			finished <- finishErr
		}()
	}

	testutil.AwaitLockWaiters(t, f.pool, len(sessions))

	if err = blocker.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	first, second := <-finished, <-finished
	if first != nil {
		first, second = second, first
	}

	if first != nil || !errors.Is(second, passkey.ErrLimitReached) {
		t.Errorf("the additions = %v and %v, want one done and one refused", first, second)
	}

	if n := len(strings.Split(f.names(t, f.ada), ",")); n != 20 {
		t.Errorf("%d passkeys, want 20", n)
	}
}

// A passkey belongs to one account, whichever adds it first.
func TestAPasskeyIsAddedOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	bob := f.user(t, "bob@example.com")
	d := newDevice()
	f.add(t, f.ada, d, laptop)

	for _, session := range []auth.Session{f.ada, bob} {
		ceremony := f.start(t, session)

		_, err := f.finish(session, ceremony.ID, "Again", d.create(t, ceremony.Options))
		requireError(t, err, passkey.ErrExists)
	}

	f.requireNames(t, f.ada, laptop)
	f.requireNames(t, bob, "")
}

func TestThereAreNoPasskeysWithoutADomainName(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for url, want := range map[string]bool{
		"https://tonesmith.example.com:8443": true,
		"http://localhost:8080":              true,
		"http://192.0.2.1:8080":              false,
		"https://[2001:db8::1]":              false,
		"https://nas":                        false,
	} {
		passkeys := f.service(t, url)
		if got := passkeys.Available(); got != want {
			t.Errorf("Available at %s = %t, want %t", url, got, want)
		}

		_, err := passkeys.Start(context.Background(), f.ada.UserID, f.ada.ID)
		if errors.Is(err, passkey.ErrUnavailable) == want {
			t.Errorf("Start at %s: %v", url, err)
		}

		_, err = passkeys.Finish(context.Background(), passkey.FinishInput{
			UserID: f.ada.UserID, SessionID: f.ada.ID, Name: laptop,
		})
		if errors.Is(err, passkey.ErrUnavailable) == want {
			t.Errorf("Finish at %s: %v", url, err)
		}
	}
}

func TestRenameChangesTheName(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	added := f.add(t, f.ada, newDevice(), laptop)

	// A name needs no recent sign-in.
	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	renamed, err := f.passkeys.Rename(context.Background(), f.ada.UserID, added.ID, " Old laptop ")
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}

	if renamed.ID != added.ID || renamed.Name != "Old laptop" {
		t.Errorf("Rename = %+v, want %v called Old laptop", renamed, added.ID)
	}

	f.requireNames(t, f.ada, "Old laptop")
}

func TestANameHasOneToEightyCharacters(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	added := f.add(t, f.ada, newDevice(), strings.Repeat("ä", 80))
	ceremony := f.start(t, f.ada)
	answer := newDevice().create(t, ceremony.Options)

	for _, name := range []string{"", "  ", strings.Repeat("a", 81), "Lap\x00top", "Lap\xfftop"} {
		_, err := f.passkeys.Rename(context.Background(), f.ada.UserID, added.ID, name)
		requireError(t, err, passkey.ErrInvalidName)

		_, err = f.finish(f.ada, ceremony.ID, name, answer)
		requireError(t, err, passkey.ErrInvalidName)
	}

	f.requireNames(t, f.ada, strings.Repeat("ä", 80))

	// The refused names did not use up the ceremony.
	if _, err := f.finish(f.ada, ceremony.ID, laptop, answer); err != nil {
		t.Errorf("Finish with a good name: %v", err)
	}
}

func TestRemoveDeletesThePasskeyAndRecordsIt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	added := f.add(t, f.ada, newDevice(), laptop)
	f.add(t, f.ada, newDevice(), "Phone")

	if err := f.passkeys.Remove(context.Background(), f.ada.UserID, f.ada.ID, added.ID, testClient()); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	f.requireNames(t, f.ada, "Phone")
	f.requireEvents(t, "passkey_removed", 1)
}

func TestRemoveRequiresARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	added := f.add(t, f.ada, newDevice(), laptop)
	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	err := f.passkeys.Remove(context.Background(), f.ada.UserID, f.ada.ID, added.ID, testClient())
	requireError(t, err, auth.ErrReconfirmationRequired)

	f.requireNames(t, f.ada, laptop)
	f.requireEvents(t, "passkey_removed", 0)
}

// A passkey is never removed when it is the last way to sign in, for which a password counts only while password
// sign-in is on.
func TestRemoveKeepsTheLastWayToSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	added := f.add(t, f.ada, newDevice(), laptop)

	f.passwordSignIn(t, false)

	err := f.passkeys.Remove(context.Background(), f.ada.UserID, f.ada.ID, added.ID, testClient())
	requireError(t, err, auth.ErrLastSignInMethod)
	f.requireNames(t, f.ada, laptop)

	f.passwordSignIn(t, true)

	if err = f.passkeys.Remove(context.Background(), f.ada.UserID, f.ada.ID, added.ID, testClient()); err != nil {
		t.Fatalf("Remove while the password signs in: %v", err)
	}

	bob := f.user(t, "bob@example.com") // without a password
	only := f.add(t, bob, newDevice(), laptop)

	err = f.passkeys.Remove(context.Background(), bob.UserID, bob.ID, only.ID, testClient())
	requireError(t, err, auth.ErrLastSignInMethod)
	f.requireNames(t, bob, laptop)
}

// A passkey can go while the user has an identity at an enabled provider, and removing it ends the other sessions.
func TestRemoveAllowsAnotherWayThanAPassword(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	bob := f.user(t, "bob@example.com") // without a password
	f.session(t, bob.UserID)
	only := f.add(t, bob, newDevice(), laptop)
	provider := uuid.NewV7()
	f.exec(t, `INSERT INTO identity_providers
		(id, slug, display_name, issuer, client_id, enabled, created_at, updated_at)
		VALUES ($1, 'corp', 'Corp ID', 'https://id.example.com', 'tonesmith', true, $2, $2)`, provider, startedAt())
	f.exec(t, `INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, linked_at)
		VALUES ($1, $2, $3, 'https://id.example.com', 'bob', $4)`, uuid.NewV7(), bob.UserID, provider, startedAt())

	if err := f.passkeys.Remove(context.Background(), bob.UserID, bob.ID, only.ID, testClient()); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	f.requireNames(t, bob, "")

	var sessions int

	err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM sessions WHERE user_id = $1", bob.UserID).
		Scan(&sessions)
	if err != nil || sessions != 1 {
		t.Errorf("%d sessions, %v; want the current one only", sessions, err)
	}
}

func TestConcurrentRemovalsKeepTheLastWayToSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	bob := f.user(t, "bob@example.com") // without a password
	ids := []uuid.UUID{f.add(t, bob, newDevice(), laptop).ID, f.add(t, bob, newDevice(), "Phone").ID}

	// Holding the passkeys makes both removals wait at the latest when they delete, so they are in flight together.
	blocker, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = blocker.Rollback(ctx) })

	if _, err = blocker.Exec(ctx, "SELECT 1 FROM passkeys WHERE user_id = $1 FOR UPDATE", bob.UserID); err != nil {
		t.Fatalf("locking the passkeys: %v", err)
	}

	removed := make(chan error, len(ids))

	// Both come from one session: each ends the others.
	for _, id := range ids {
		go func() { removed <- f.passkeys.Remove(ctx, bob.UserID, bob.ID, id, testClient()) }()
	}

	testutil.AwaitLockWaiters(t, f.pool, len(ids))

	if err = blocker.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	first, second := <-removed, <-removed
	if first != nil || !errors.Is(second, auth.ErrLastSignInMethod) {
		t.Errorf("the removals = %v and %v, want one done and then one refused", first, second)
	}
}

// Nobody sees, renames or removes the passkey of another user.
func TestPasskeysAreReachedOnlyByTheirUser(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	bob := f.user(t, "bob@example.com") // without a password, so that this passkey is his last way to sign in
	bobs := f.add(t, bob, newDevice(), "Bob's phone")

	f.requireNames(t, f.ada, "")

	_, err := f.passkeys.Rename(ctx, f.ada.UserID, bobs.ID, "Mine")
	requireError(t, err, passkey.ErrNotFound)

	err = f.passkeys.Remove(ctx, f.ada.UserID, f.ada.ID, bobs.ID, testClient())
	requireError(t, err, passkey.ErrNotFound)

	f.requireNames(t, bob, "Bob's phone")
	f.requireEvents(t, "passkey_removed", 0)
}

// Browsers use the host in lower case, however the operator wrote it.
func TestAPublicURLWithCapitalsGivesPasskeysOfTheLowerCaseHost(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.passkeys = f.service(t, "https://ToneSmith.Example.com")

	f.add(t, f.ada, newDevice(), laptop) // the device answers for tonesmith.example.com

	f.requireNames(t, f.ada, laptop)
}
