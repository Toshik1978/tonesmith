package export_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The archive of a user's data (001/FR-051), and the event that records it (001/FR-042).

// The made-up secrets the fixture stores. None of them protects anything; the tests check that none of them, nor any
// form the database keeps them in, reaches an archive.
const (
	passwordHash   = "$argon2id$v=19$m=19456,t=2,p=1$bWFkZS11cC1zYWx0$bWFkZS11cC1oYXNoLW9mLWEtcGFzc3dvcmQ"
	secretValue    = "made-up-api-token-5f1c9e"
	bobSecretValue = "made-up-api-token-of-bob-77d2"
	vaultValue     = "made-up-internal-key-0e6a"
	botValue       = "made-up-bot-token-91d3"
	resetToken     = "made-up-reset-token-a41f"
	keyID          = "export-test-key-3b8e"
)

const (
	idleTimeout     = 2 * time.Hour
	absoluteTimeout = 30 * 24 * time.Hour
)

const (
	adaEmail   = "ada@example.com"
	adminEmail = "root@example.com"
	bobEmail   = "bob@example.com"
	corpIssuer = "https://id.example.com"
	carolEmail = "carol@example.com"
)

func exportedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

// exportRegistry declares settings of each kind the export treats differently: plain user settings with and without a
// stored value, secrets with and without one, an internal one, and instance settings, which belong to no user.
func exportRegistry(t *testing.T) *settings.Registry {
	t.Helper()

	registry, err := settings.NewRegistry(
		settings.Declaration{Key: "ui.theme", Scope: settings.ScopeUser, Type: settings.TypeString, Default: "auto"},
		settings.Declaration{Key: "ui.verbose", Scope: settings.ScopeUser, Type: settings.TypeBoolean, Default: false},
		settings.Declaration{Key: "ui.token", Scope: settings.ScopeUser, Type: settings.TypeSecret},
		settings.Declaration{Key: "ui.hook", Scope: settings.ScopeUser, Type: settings.TypeSecret},
		settings.Declaration{Key: "ui.vault", Scope: settings.ScopeUser, Type: settings.TypeSecret, Internal: true},
		settings.Declaration{Key: "ui.bot", Scope: settings.ScopeInstance, Type: settings.TypeSecret},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return registry
}

// fixture is an export builder on a fresh database, with a fake clock and the services that store what it exports.
type fixture struct {
	pool     *pgxpool.Pool
	clock    *clock.FakeClock
	settings *settings.Service
	sessions *auth.Sessions
	builder  *export.Builder
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool := testutil.MigratedPool(t)
	f := &fixture{pool: pool, clock: clock.NewFakeClock(exportedAt())}

	testutil.RegisterSecret(t, passwordHash, secretValue, bobSecretValue, vaultValue, botValue, resetToken)

	key := sha256.Sum256([]byte(keyID))
	keys := []config.EncryptionKey{{ID: keyID, Key: key[:]}}
	testutil.RegisterEncryptionKeys(t, keys...)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	f.settings = settings.NewService(settings.Config{
		DB: store.NewDB(pool), Registry: exportRegistry(t), Keyring: keyring, Clock: f.clock,
	})
	f.sessions = auth.NewSessions(auth.SessionsConfig{
		DB: store.NewDB(pool), Clock: f.clock, Random: clock.RealRandom{},
		IdleTimeout: idleTimeout, AbsoluteTimeout: absoluteTimeout,
	})
	f.builder = export.NewBuilder(export.Config{
		DB: store.NewDB(pool), Settings: f.settings, Clock: f.clock,
		Songs: songs.NewSongs(store.NewDB(pool), f.clock, nil),
	})

	return f
}

func (f *fixture) user(t *testing.T, email, name string, createdAt time.Time) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()

	err := dbq.New(f.pool).CreateUser(context.Background(), dbq.CreateUserParams{
		ID: id, Email: email, DisplayName: name, CreatedAt: createdAt,
	})
	if err != nil {
		t.Fatalf("CreateUser(%q): %v", email, err)
	}

	return id
}

func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()

	if _, err := f.pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// session signs userID in at the fixture's time and returns the session's ID and token.
func (f *fixture) session(t *testing.T, userID uuid.UUID, userAgent, ip string) (uuid.UUID, string) {
	t.Helper()

	session, token, err := f.sessions.Create(context.Background(), userID, auth.ClientInfo{
		UserAgent: userAgent, IP: netip.MustParseAddr(ip),
	})
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}

	testutil.RegisterSecret(t, token)

	return session.ID, token
}

// record stores event at the fixture's time and moves the clock on by a minute.
func (f *fixture) record(t *testing.T, event securitylog.Event) {
	t.Helper()

	if err := securitylog.NewRecorder(f.pool, f.clock).Record(context.Background(), event); err != nil {
		t.Fatalf("Record(%s): %v", event.Kind, err)
	}

	f.clock.Advance(time.Minute)
}

func (f *fixture) putSetting(t *testing.T, userID uuid.UUID, key, value string) {
	t.Helper()

	_, err := f.settings.Put(context.Background(), settings.Actor{UserID: userID}, settings.ScopeUser, key,
		json.RawMessage(value))
	if err != nil {
		t.Fatalf("Put(%s): %v", key, err)
	}
}

// populated is a database in which Ada has data of every kind the export holds, and other people have data the
// export must leave out.
type populated struct {
	passkeyID, identityID uuid.UUID

	ada, admin, bob, gone uuid.UUID
	current, other        uuid.UUID
	tokens                []string
	signInAt, settingsAt  time.Time
}

func (f *fixture) populate(t *testing.T) populated {
	t.Helper()

	ctx := context.Background()
	queries := dbq.New(f.pool)
	start := exportedAt().Add(-72 * time.Hour)

	p := populated{gone: uuid.NewV7()}
	p.ada = f.user(t, adaEmail, "Ada Lovelace", start)
	p.admin = f.user(t, adminEmail, "Root Admin", start)
	p.bob = f.user(t, bobEmail, "Bob Builder", start)

	for _, id := range []uuid.UUID{p.ada, p.bob} {
		err := queries.UpsertPasswordCredential(ctx, dbq.UpsertPasswordCredentialParams{
			UserID: id, Hash: passwordHash, UpdatedAt: start,
		})
		if err != nil {
			t.Fatalf("UpsertPasswordCredential: %v", err)
		}
	}

	// A session from three days ago has expired; it is not one of Ada's sessions any more.
	f.clock.Set(start)
	_, expiredToken := f.session(t, p.ada, "Old Browser", "192.0.2.1")

	f.clock.Set(exportedAt().Add(-time.Hour))
	p.other, _ = f.session(t, p.ada, "Phone Browser", "192.0.2.20")

	f.clock.Set(exportedAt().Add(-30 * time.Minute))
	p.signInAt = f.clock.Now()

	var currentToken, bobToken string

	p.current, currentToken = f.session(t, p.ada, "Desktop Browser", "192.0.2.10")
	_, bobToken = f.session(t, p.bob, "Bob Browser", "198.51.100.50")
	p.tokens = []string{expiredToken, currentToken, bobToken, resetToken}

	_, err := queries.SetUserLastSignIn(ctx, dbq.SetUserLastSignInParams{ID: p.ada, LastSignInAt: p.signInAt})
	if err != nil {
		t.Fatalf("SetUserLastSignIn: %v", err)
	}

	err = queries.CreateOneTimeLink(ctx, dbq.CreateOneTimeLinkParams{
		ID: uuid.NewV7(), Purpose: "reset", TokenHash: tokenHash(resetToken), UserID: &p.ada, IssuedBy: &p.admin,
		CreatedAt: f.clock.Now(), ExpiresAt: exportedAt().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateOneTimeLink: %v", err)
	}

	p.settingsAt = f.clock.Now()
	f.putSetting(t, p.ada, "ui.theme", `"dark"`)
	f.putSetting(t, p.ada, "ui.token", `"`+secretValue+`"`)
	f.putSetting(t, p.bob, "ui.token", `"`+bobSecretValue+`"`)
	f.putOwnedByTheService(t, p)
	p.passkeyID = f.populatePasskeys(t, p)
	p.identityID = f.populateIdentities(t, p)
	f.populateEvents(t, p)
	f.clock.Set(exportedAt())

	return p
}

// Made-up values of a sign-in in progress at the provider, which no export may hold.
const (
	flowNonce    = "made-up-nonce-of-a-flow-0123456789abcdefghij"
	flowVerifier = "made-up-pkce-verifier-of-a-flow-0123456789abcdefghij"
)

// populateIdentities links an identity to Ada and one to Bob and starts a link from Ada's session, and returns the ID
// of Ada's identity.
func (f *fixture) populateIdentities(t *testing.T, p populated) uuid.UUID {
	t.Helper()

	provider, ada := uuid.NewV7(), uuid.NewV7()
	f.exec(t, `INSERT INTO identity_providers
		(id, slug, display_name, issuer, client_id, scopes, enabled, created_at, updated_at)
		VALUES ($1, 'corp', 'Corp ID', $2, 'made-up-client', '{openid}', true, $3, $3)`,
		provider, corpIssuer, exportedAt().Add(-48*time.Hour))

	query := `INSERT INTO external_identities
		(id, user_id, provider_id, issuer, subject, email_hint, linked_at, last_used_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	f.exec(t, query, ada, p.ada, provider, corpIssuer, "ada-subject-1234", "ada@corp.example.com",
		exportedAt().Add(-24*time.Hour), exportedAt().Add(-2*time.Hour))
	f.exec(t, query, uuid.NewV7(), p.bob, provider, corpIssuer, "bob-subject-5678", "bob@corp.example.com",
		exportedAt().Add(-24*time.Hour), nil)

	f.exec(t, `INSERT INTO oidc_flows (id, provider_id, intent, session_id, nonce, pkce_verifier, expires_at, source)
		VALUES ($1, $2, 'link', $3, $4, $5, $6, '192.0.2.10')`,
		uuid.NewV7(), provider, p.current, flowNonce, flowVerifier, exportedAt().Add(10*time.Minute))

	return ada
}

// The archive lists the user's own identities as their provider knows them, and nothing of anybody else's or of a
// sign-in in progress.
func TestTheArchiveListsTheUsersIdentities(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	p := f.populate(t)
	files, _ := unzip(t, f.build(t, p).Content)

	requireEqualJSON(t, "identities.json", files["identities.json"], []map[string]any{{
		"id": p.identityID, "provider_slug": "corp", "provider_name": "Corp ID", "issuer": corpIssuer,
		"subject": "ada-subject-1234", "email_hint": "ada@corp.example.com",
		"linked_at": ts(exportedAt().Add(-24 * time.Hour)), "last_used_at": ts(exportedAt().Add(-2 * time.Hour)),
	}})

	for name, content := range files {
		for _, hidden := range []string{
			"bob-subject-5678", "bob@corp.example.com", "made-up-client", flowNonce, flowVerifier,
		} {
			if strings.Contains(string(content), hidden) {
				t.Errorf("%s contains %q", name, hidden)
			}
		}
	}
}

// The made-up credential of Ada's passkey, which no export may hold.
const (
	credentialID     = "made-up-credential-id-of-ada"
	credentialRecord = `{"publicKey":"made-up-public-key-of-ada"}`
)

// populatePasskeys gives Ada a passkey that has signed in once and Bob one that Ada's export must leave out, and
// returns the ID of Ada's.
func (f *fixture) populatePasskeys(t *testing.T, p populated) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	query := `INSERT INTO passkeys (id, user_id, credential_id, credential, name, created_at, last_used_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`

	f.exec(t, query, id, p.ada, []byte(credentialID), credentialRecord, "Laptop",
		exportedAt().Add(-12*time.Hour), exportedAt().Add(-6*time.Hour))
	f.exec(t, query, uuid.NewV7(), p.bob, []byte("made-up-credential-id-of-bob"), `{}`, "Bob Phone",
		exportedAt().Add(-12*time.Hour), nil)

	return id
}

// The archive lists the user's own passkeys by name and dates, and nothing of their credentials.
func TestTheArchiveListsTheUsersPasskeys(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	p := f.populate(t)
	files, _ := unzip(t, f.build(t, p).Content)

	requireEqualJSON(t, "passkeys.json", files["passkeys.json"], []map[string]any{{
		"id": p.passkeyID, "name": "Laptop", "created_at": ts(exportedAt().Add(-12 * time.Hour)),
		"last_used_at": ts(exportedAt().Add(-6 * time.Hour)),
	}})

	for name, content := range files {
		for _, hidden := range []string{
			credentialID, base64.StdEncoding.EncodeToString([]byte(credentialID)), "made-up-public-key", "Bob Phone",
		} {
			if strings.Contains(string(content), hidden) {
				t.Errorf("%s contains %q", name, hidden)
			}
		}
	}
}

// putOwnedByTheService stores the settings no user's export holds: an internal one of Ada's and one of the instance.
func (f *fixture) putOwnedByTheService(t *testing.T, p populated) {
	t.Helper()

	ctx := context.Background()

	err := store.NewDB(f.pool).InTx(ctx, func(tx store.Tx) error {
		err := f.settings.PutInternalIn(ctx, tx, p.ada, "ui.vault", json.RawMessage(`"`+vaultValue+`"`))
		if err != nil {
			return fmt.Errorf("PutInternalIn: %w", err)
		}

		admin := settings.Actor{UserID: p.admin, Admin: true}

		_, err = f.settings.PutIn(ctx, tx, admin, settings.ScopeInstance, "ui.bot", json.RawMessage(`"`+botValue+`"`))
		if err != nil {
			return fmt.Errorf("PutIn: %w", err)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("storing the settings of the service: %v", err)
	}
}

// populateEvents records events by and about Ada, and by and about others, one minute apart from twenty minutes before
// the export.
func (f *fixture) populateEvents(t *testing.T, p populated) {
	t.Helper()

	// The settings above recorded an event of the instance setting; it is the administrator's, not Ada's.
	f.clock.Set(exportedAt().Add(-20 * time.Minute))

	adaIP, adminIP := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("198.51.100.99")

	for _, event := range []securitylog.Event{
		// Before Ada had an account, she was invited, and a sign-in with her address failed.
		{Kind: securitylog.InviteIssued, ActorUserID: p.admin, TargetEmail: adaEmail, IP: adminIP},
		{Kind: securitylog.SignInFailed, TargetEmail: adaEmail, IP: netip.MustParseAddr("203.0.113.6")},
		{
			Kind: securitylog.SignInSucceeded, ActorUserID: p.ada, TargetUserID: p.ada, IP: adaIP,
			Detail: map[string]string{"method": "password"},
		},
		{Kind: securitylog.SignInFailed, TargetUserID: p.ada, IP: netip.MustParseAddr("203.0.113.7")},
		{Kind: securitylog.UserDisabled, ActorUserID: p.admin, TargetUserID: p.ada, IP: adminIP},
		// The address of an administrator who was deleted since is still theirs.
		{Kind: securitylog.UserEnabled, ActorUserID: p.gone, TargetUserID: p.ada, IP: adminIP},
		{Kind: securitylog.ResetLinkIssued, ActorUserID: p.ada, TargetUserID: p.bob, IP: adaIP},
		{Kind: securitylog.InviteIssued, ActorUserID: p.ada, TargetEmail: carolEmail, IP: adaIP},
		{Kind: securitylog.UserDeleted, ActorUserID: p.ada, TargetUserID: p.gone, IP: adaIP},
		{Kind: securitylog.AccountDeleted, ActorUserID: p.ada, TargetUserID: p.ada, IP: adaIP},
		// Nothing of these is Ada's.
		{Kind: securitylog.InviteIssued, ActorUserID: p.admin, TargetEmail: carolEmail, IP: adminIP},
		{
			Kind: securitylog.SignInSucceeded, ActorUserID: p.bob, TargetUserID: p.bob,
			IP: netip.MustParseAddr("198.51.100.50"),
		},
	} {
		f.record(t, event)
	}
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))

	return sum[:]
}

func (f *fixture) build(t *testing.T, p populated) export.Archive {
	t.Helper()

	archive, err := f.builder.Build(context.Background(), export.Request{
		UserID: p.ada, SessionID: p.current,
		Client: auth.ClientInfo{UserAgent: "Desktop Browser", IP: netip.MustParseAddr("192.0.2.44")},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	return archive
}

// unzip returns the files of an archive by name, and their names in archive order.
func unzip(t *testing.T, archive []byte) (map[string][]byte, []string) {
	t.Helper()

	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatalf("reading the archive: %v", err)
	}

	files := map[string][]byte{}
	names := make([]string, 0, len(reader.File))

	for _, file := range reader.File {
		opened, err := file.Open()
		if err != nil {
			t.Fatalf("opening %s: %v", file.Name, err)
		}

		content, err := io.ReadAll(opened)
		_ = opened.Close()

		if err != nil {
			t.Fatalf("reading %s: %v", file.Name, err)
		}

		files[file.Name] = content
		names = append(names, file.Name)
	}

	return files, names
}

func requireEqualJSON(t *testing.T, name string, content []byte, want any) {
	t.Helper()

	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("encoding the expected %s: %v", name, err)
	}

	// Both sides are decoded, so that they hold the same JSON types.
	var got, expected any
	if err = json.Unmarshal(content, &got); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", name, err, content)
	}

	if err = json.Unmarshal(encoded, &expected); err != nil {
		t.Fatalf("decoding the expected %s: %v", name, err)
	}

	if !reflect.DeepEqual(got, expected) {
		t.Errorf("%s =\n%s\nwant\n%s", name, content, encoded)
	}
}

func ts(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func TestTheArchiveHoldsTheUsersDataInTheDocumentedFormat(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	p := f.populate(t)
	archive := f.build(t, p)

	if archive.FileName != "tonesmith-export-20261209.zip" {
		t.Errorf("FileName = %q, want tonesmith-export-20261209.zip", archive.FileName)
	}

	files, names := unzip(t, archive.Content)
	dataFiles := []string{
		"account.json", "sessions.json", "identities.json", "passkeys.json", "settings.json", "library.json",
		"songs.json", "security-events.json",
	}

	if want := append([]string{"manifest.json"}, dataFiles...); !slices.Equal(names, want) {
		t.Fatalf("archive files = %v, want %v", names, want)
	}

	requireEqualJSON(t, "manifest.json", files["manifest.json"], map[string]any{
		"format": "tonesmith-export", "version": 1, "exported_at": ts(exportedAt()), "files": dataFiles,
	})

	requireEqualJSON(t, "account.json", files["account.json"], map[string]any{
		"id": p.ada, "email": adaEmail, "display_name": "Ada Lovelace", "status": "active",
		"created_at": ts(exportedAt().Add(-72 * time.Hour)), "last_sign_in_at": ts(p.signInAt), "has_password": true,
		"has_authenticator": false,
	})

	otherAt := exportedAt().Add(-time.Hour)

	requireEqualJSON(t, "sessions.json", files["sessions.json"], []map[string]any{
		{
			"id": p.current, "current": true, "created_at": ts(p.signInAt), "authenticated_at": ts(p.signInAt),
			"last_used_at": ts(p.signInAt), "idle_expires_at": ts(p.signInAt.Add(idleTimeout)),
			"absolute_expires_at": ts(p.signInAt.Add(absoluteTimeout)), "device": "Desktop Browser", "ip": "192.0.2.10",
		},
		{
			"id": p.other, "current": false, "created_at": ts(otherAt), "authenticated_at": ts(otherAt),
			"last_used_at": ts(otherAt), "idle_expires_at": ts(otherAt.Add(idleTimeout)),
			"absolute_expires_at": ts(otherAt.Add(absoluteTimeout)), "device": "Phone Browser", "ip": "192.0.2.20",
		},
	})

	requireEqualJSON(t, "settings.json", files["settings.json"], []map[string]any{
		{"key": "ui.hook", "type": "secret", "secret": true, "set": false, "value": nil, "updated_at": nil},
		{
			"key": "ui.theme", "type": "string", "secret": false, "set": true, "value": "dark",
			"updated_at": ts(p.settingsAt),
		},
		{
			"key": "ui.token", "type": "secret", "secret": true, "set": true, "value": nil,
			"updated_at": ts(p.settingsAt),
		},
		{"key": "ui.verbose", "type": "boolean", "secret": false, "set": false, "value": false, "updated_at": nil},
	})
}

func TestSecurityEventsAreThoseByOrAboutTheUserWithoutOtherPeoplesData(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	p := f.populate(t)
	files, _ := unzip(t, f.build(t, p).Content)

	var events []map[string]any
	if err := json.Unmarshal(files["security-events.json"], &events); err != nil {
		t.Fatalf("security-events.json: %v", err)
	}

	// Event IDs are generated by the recorder; check their form, then compare the rest.
	for _, event := range events {
		id, ok := event["id"].(string)
		if _, err := uuid.Parse(id); !ok || err != nil {
			t.Errorf("event id = %v, want a UUID", event["id"])
		}

		delete(event, "id")
	}

	event := func(minute int, kind string, actor, target, ip any, detail map[string]any) map[string]any {
		return map[string]any{
			"occurred_at": ts(exportedAt().Add(time.Duration(minute-20) * time.Minute)), "kind": kind,
			"actor": actor, "target": target, "ip": ip, "correlation_id": "", "detail": detail,
		}
	}
	none := map[string]any{}

	encoded, err := json.Marshal(events)
	if err != nil {
		t.Fatalf("encoding the events: %v", err)
	}

	requireEqualJSON(t, "security-events.json", encoded, []map[string]any{
		event(0, "invite_issued", "other", "self", nil, none),
		event(1, "sign_in_failed", nil, "self", "203.0.113.6", none),
		event(2, "sign_in_succeeded", "self", "self", "192.0.2.10", map[string]any{"method": "password"}),
		event(3, "sign_in_failed", nil, "self", "203.0.113.7", none),
		event(4, "user_disabled", "other", "self", nil, none),
		event(5, "user_enabled", "other", "self", nil, none),
		event(6, "reset_link_issued", "self", "other", "192.0.2.10", none),
		event(7, "invite_issued", "self", "other", "192.0.2.10", none),
		event(8, "user_deleted", "self", "other", "192.0.2.10", none),
		event(9, "account_deleted", "self", "self", "192.0.2.10", none),
	})
}

func TestTheArchiveHoldsNoSecretsTokensHashesOrOtherPeoplesData(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	p := f.populate(t)
	archive := f.build(t, p)

	var ciphertext []byte

	err := f.pool.QueryRow(context.Background(),
		"SELECT ciphertext FROM settings WHERE user_id = $1 AND key = 'ui.token'", p.ada).Scan(&ciphertext)
	if err != nil || len(ciphertext) == 0 {
		t.Fatalf("reading the stored ciphertext: %v", err)
	}

	forbidden := make([]string, 0, 64)
	forbidden = append(forbidden,
		passwordHash, secretValue, bobSecretValue, vaultValue, "ui.vault", botValue, "ui.bot", keyID,
		base64.StdEncoding.EncodeToString(ciphertext), hex.EncodeToString(ciphertext),
		adminEmail, bobEmail, carolEmail, "Root Admin", "Bob Builder", "Bob Browser", "Old Browser",
		"198.51.100.50", "198.51.100.99", p.admin.String(), p.bob.String(), p.gone.String(),
	)

	for _, token := range p.tokens {
		hash := tokenHash(token)
		forbidden = append(forbidden, token, hex.EncodeToString(hash), base64.StdEncoding.EncodeToString(hash),
			base64.RawURLEncoding.EncodeToString(hash))
	}

	files, _ := unzip(t, archive.Content)

	for name, content := range files {
		for _, value := range forbidden {
			if strings.Contains(string(content), value) {
				t.Errorf("%s contains %q", name, value)
			}
		}
	}
}

func TestAnExportIsRecordedAsASecurityEvent(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	p := f.populate(t)
	f.build(t, p)

	var got string

	err := f.pool.QueryRow(context.Background(), `SELECT concat_ws(' ', kind, actor_user_id, target_user_id, host(ip))
		FROM security_events WHERE occurred_at = $1`, exportedAt()).Scan(&got)
	if err != nil {
		t.Fatalf("reading the event: %v", err)
	}

	if want := fmt.Sprintf("data_exported %s %s 192.0.2.44", p.ada, p.ada); got != want {
		t.Errorf("event = %s, want %s", got, want)
	}
}

// The archive says whether an authenticator app is set up, and nothing of its key or its recovery codes. A setup that
// waits for its first code is none.
func TestTheArchiveSaysWhetherAnAuthenticatorIsSetUp(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	p := f.populate(t)
	codeHash := sha256.Sum256([]byte("made-up recovery code"))

	f.exec(t, "INSERT INTO authenticators (user_id, created_at) VALUES ($1, $2)", p.ada, exportedAt())

	has := func() (bool, map[string][]byte) {
		t.Helper()

		files, _ := unzip(t, f.build(t, p).Content)

		var account struct {
			HasAuthenticator bool `json:"has_authenticator"`
		}
		if err := json.Unmarshal(files["account.json"], &account); err != nil {
			t.Fatalf("account.json: %v", err)
		}

		return account.HasAuthenticator, files
	}

	if got, _ := has(); got {
		t.Error("has_authenticator of a waiting setup = true, want false")
	}

	f.exec(t, "UPDATE authenticators SET confirmed_at = $2 WHERE user_id = $1", p.ada, exportedAt())
	f.exec(t, "INSERT INTO recovery_codes (user_id, code_hash) VALUES ($1, $2)", p.ada, codeHash[:])

	got, files := has()
	if !got {
		t.Error("has_authenticator of a confirmed one = false, want true")
	}

	for name, content := range files {
		for _, hidden := range []string{
			hex.EncodeToString(codeHash[:]), base64.StdEncoding.EncodeToString(codeHash[:]), "recovery_code",
		} {
			if strings.Contains(string(content), hidden) {
				t.Errorf("%s contains %q", name, hidden)
			}
		}
	}
}

// The files of one archive agree with each other: what is committed while it is built is not in it.
func TestTheArchiveIsReadFromOneSnapshot(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx := context.Background()
	ada := f.user(t, adaEmail, "Ada Lovelace", exportedAt())

	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	// The export waits for the settings, which it reads before the library and the security events.
	if _, err = tx.Exec(ctx, "LOCK TABLE settings IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatalf("locking the settings: %v", err)
	}

	var archive export.Archive

	done := make(chan error, 1)

	go func() {
		var buildErr error

		archive, buildErr = f.builder.Build(ctx, export.Request{UserID: ada})
		done <- buildErr
	}()

	testutil.AwaitLockWaiters(t, f.pool, 1)

	err = securitylog.NewRecorder(tx, f.clock).Record(ctx, securitylog.Event{
		Kind: securitylog.SignInFailed, TargetUserID: ada,
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	_, err = tx.Exec(ctx, `INSERT INTO entries (id, owner_id, kind, title, guessed, by_hand)
		VALUES ($1, $2, 'book', 'Added Meanwhile', false, true)`, uuid.NewV7(), ada)
	if err != nil {
		t.Fatalf("adding a book: %v", err)
	}

	if err = tx.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	if err = <-done; err != nil {
		t.Fatalf("Build: %v", err)
	}

	files, _ := unzip(t, archive.Content)
	requireEqualJSON(t, "security-events.json", files["security-events.json"], []any{})
	requireEqualJSON(t, "library.json", files["library.json"], emptyLibrary())
}

// emptySongs is songs.json of a user without songs and with the search sites of the start.
func emptySongs() map[string]any {
	return map[string]any{"songs": []any{}, "search_sites": nil}
}

// emptyLibrary is library.json of a user who has nothing in the Library.
func emptyLibrary() map[string]any {
	return map[string]any{"libraries": []any{}, "entries": []any{}, "placements": []any{}}
}

func TestAUserWithLittleDataGetsEmptyListsAndNoPassword(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	dora := f.user(t, "dora@example.com", "Dora", exportedAt())

	archive, err := f.builder.Build(context.Background(), export.Request{UserID: dora})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	files, _ := unzip(t, archive.Content)

	requireEqualJSON(t, "account.json", files["account.json"], map[string]any{
		"id": dora, "email": "dora@example.com", "display_name": "Dora", "status": "active",
		"created_at": ts(exportedAt()), "last_sign_in_at": nil, "has_password": false, "has_authenticator": false,
	})

	// The data_exported event is recorded after the events are read, so the first export lists none.
	for _, name := range []string{
		"sessions.json", "identities.json", "passkeys.json", "security-events.json",
	} {
		requireEqualJSON(t, name, files[name], []any{})
	}

	requireEqualJSON(t, "library.json", files["library.json"], emptyLibrary())
	requireEqualJSON(t, "songs.json", files["songs.json"], emptySongs())
}

func TestAnUnknownUserHasNoExportAndNothingIsRecorded(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	_, err := f.builder.Build(context.Background(), export.Request{UserID: uuid.NewV7()})
	if !errors.Is(err, accounts.ErrUserNotFound) {
		t.Fatalf("Build for an unknown user = %v, want ErrUserNotFound", err)
	}

	var events int
	if err = f.pool.QueryRow(context.Background(), "SELECT count(*) FROM security_events").Scan(&events); err != nil {
		t.Fatalf("counting events: %v", err)
	}

	if events != 0 {
		t.Errorf("security events = %d, want none", events)
	}
}

// kindsNotExported are the kinds that no export holds yet: account_deleted, as whoever it is about has no account. A
// kind leaves this list for the document when an export can hold it.
func kindsNotExported() []securitylog.Kind {
	return []securitylog.Kind{
		securitylog.AccountDeleted,
	}
}

// The document lists the kinds of event a reader meets, so a new kind has to be added there.
func TestTheDocumentListsTheKindsOfEvent(t *testing.T) {
	t.Parallel()

	document, err := os.ReadFile("../../docs/DATA-EXPORT.md")
	if err != nil {
		t.Fatalf("reading the document: %v", err)
	}

	_, table, found := strings.Cut(string(document), "| `kind` |")
	if !found {
		t.Fatal("the document has no table of kinds")
	}

	table, _, _ = strings.Cut(table, "\n\n")

	rows := regexp.MustCompile("(?m)^\\| `([a-z_]+)`").FindAllStringSubmatch(table, -1)
	listed := make([]securitylog.Kind, 0, len(rows))

	for _, row := range rows {
		listed = append(listed, securitylog.Kind(row[1]))
	}

	want := slices.DeleteFunc(securitylog.Kinds(), func(kind securitylog.Kind) bool {
		return slices.Contains(kindsNotExported(), kind)
	})

	slices.Sort(listed)
	slices.Sort(want)

	if !slices.Equal(listed, want) {
		t.Errorf("kinds in the document = %v, want %v", listed, want)
	}
}

// The export lists the settings that have a key of their own. A user setting of a named object would be stored and
// left out, so declaring one has to bring it into the export.
func TestNoUserSettingIsOutsideWhatTheExportLists(t *testing.T) {
	t.Parallel()

	if patterns := settings.Default().Patterns(settings.ScopeUser); len(patterns) != 0 {
		t.Errorf("user settings of named objects = %+v, want none until the export lists their stored keys", patterns)
	}
}
