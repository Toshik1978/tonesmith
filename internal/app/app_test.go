package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/app"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/jobs"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	// waitTimeout bounds every wait for something that happens; it is a limit, not a measure, so a test that
	// meets its condition earlier does not wait for it. It is long because the first migration of a database
	// took 13 s while the whole suite loaded the machine.
	waitTimeout     = 60 * time.Second
	shutdownTimeout = 2 * time.Second
	// stopSlack is how much longer than the shutdown timeout a test allows Run to take after cancellation, for the
	// scheduling of a busy test machine.
	stopSlack = 500 * time.Millisecond
)

// publicHost is the host of the public URL of testConfig. The public listener answers only requests for it, which a
// reverse proxy passes on, so the requests of the tests name it.
const publicHost = "tonesmith.example.com"

// testConfig is a valid configuration for databaseURL with both listeners on free loopback ports.
func testConfig(databaseURL string) config.Config {
	return config.Config{
		DatabaseURL: config.Secret(databaseURL),
		PublicURL:   "https://" + publicHost,
		EncryptionKeys: []config.EncryptionKey{
			{ID: "k1", Key: bytes.Repeat([]byte{1}, config.EncryptionKeyLength)},
		},
		AdminEmails:            []string{"admin@example.com"},
		ListenAddr:             "127.0.0.1:0",
		MetricsAddr:            "127.0.0.1:0",
		SessionIdleTimeout:     336 * time.Hour,
		SessionAbsoluteTimeout: 720 * time.Hour,
		InviteTTL:              168 * time.Hour,
		ResetLinkTTL:           24 * time.Hour,
		ShutdownTimeout:        shutdownTimeout,
		DBMaxConns:             5,
		PasswordChecks:         4,
	}
}

// running is an App whose Run is in progress in the background.
type running struct {
	app    *app.App
	cancel context.CancelFunc
	done   chan error
	logs   *testutil.LogCapture
}

// start creates the App and runs it in the background. The test ends it with stop; if it does not, the App is
// stopped when the test ends.
func start(t *testing.T, cfg config.Config) *running {
	t.Helper()

	return startWithJobs(t, cfg, nil)
}

// startWithJobs is start with further background jobs.
func startWithJobs(t *testing.T, cfg config.Config, registry *jobs.Registry) *running {
	t.Helper()

	logs := testutil.NewLogCapture(t, observability.WithCorrelation)

	// Every test runs the App through here, so the secret of its configuration is registered by default.
	testutil.RegisterSecret(t, cfg.DatabaseURL.Reveal())
	testutil.RegisterEncryptionKeys(t, cfg.EncryptionKeys...)

	a, err := app.New(cfg, app.Deps{
		Logger: logs.Logger(),
		Clock:  clock.RealClock{},
		Random: clock.RealRandom{},
		Build:  buildinfo.Info{Version: "1.2.3", Commit: "abc123", BuildTime: "2026-12-01T08:30:00Z"},
		Jobs:   registry,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return runInBackground(t, a, logs)
}

// runInBackground runs a, which logs to logs, until the test ends it or ends.
func runInBackground(t *testing.T, a *app.App, logs *testutil.LogCapture) *running {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	r := &running{app: a, cancel: cancel, done: make(chan error, 1), logs: logs}

	go func() { r.done <- a.Run(ctx) }()

	t.Cleanup(func() {
		cancel()

		select {
		case <-r.done:
		case <-time.After(waitTimeout):
			t.Error("Run did not return after the test ended")
		}
	})

	return r
}

// waitListening waits until the public listener is serving, failing the test if Run returns first.
func (r *running) waitListening(t *testing.T) {
	t.Helper()

	select {
	case <-r.app.Listening():
	case err := <-r.done:
		r.done <- err // keep it for the cleanup
		t.Fatalf("Run returned before listening: %v\nlogs: %s", err, r.logs.String())
	case <-time.After(waitTimeout):
		t.Fatalf("the App did not start listening\nlogs: %s", r.logs.String())
	}
}

// stop cancels the context of Run and returns how long Run took to return, and its result.
func (r *running) stop(t *testing.T) (time.Duration, error) {
	t.Helper()

	begin := time.Now()
	r.cancel()

	select {
	case err := <-r.done:
		r.done <- err // keep it for the cleanup

		return time.Since(begin), err
	case <-time.After(waitTimeout):
		t.Fatalf("Run did not return after cancellation\nlogs: %s", r.logs.String())

		return 0, nil
	}
}

// hasEntry reports whether the captured logs hold an entry with message msg.
func hasEntry(logs *testutil.LogCapture, msg string) bool {
	for _, entry := range logs.Entries() {
		if entry["msg"] == msg {
			return true
		}
	}

	return false
}

func TestRunMigratesAnEmptyDatabaseServesAndStopsCleanly(t *testing.T) {
	t.Parallel()

	databaseURL := testutil.ScratchDatabase(t)
	r := start(t, testConfig(databaseURL))
	r.waitListening(t)

	checkPublicListener(t, "http://"+r.app.Addr())
	checkMetricsListener(t, "http://"+r.app.MetricsAddr())

	took, err := r.stop(t)
	if err != nil {
		t.Errorf("Run after cancellation = %v, want nil\nlogs: %s", err, r.logs.String())
	}

	if took > shutdownTimeout {
		t.Errorf("stopping took %v, want at most the shutdown timeout %v", took, shutdownTimeout)
	}

	if _, err := net.Dial("tcp", r.app.Addr()); err == nil { //nolint:noctx // a plain probe of a closed port
		t.Error("the public listener still accepts connections after Run returned")
	}
}

// checkPublicListener checks that base serves the health checks and the API, and no metrics.
func checkPublicListener(t *testing.T, base string) {
	t.Helper()

	if status, _ := testutil.Fetch(t, http.MethodGet, base+"/healthz/live"); status != http.StatusOK {
		t.Errorf("liveness status = %d, want 200", status)
	}

	if status, _ := testutil.Fetch(t, http.MethodGet, base+"/healthz/ready"); status != http.StatusOK {
		t.Errorf("readiness status = %d, want 200", status)
	}

	status, body := testutil.FetchAt(t, http.MethodGet, base+"/api/v1/version", publicHost)
	if status != http.StatusOK || !strings.Contains(body, "1.2.3") {
		t.Errorf("version = %d %q, want 200 with the build version", status, body)
	}

	status, _ = testutil.FetchAt(t, http.MethodGet, base+"/metrics", publicHost)
	if status == http.StatusOK {
		t.Error("the public listener serves /metrics")
	}
}

// checkMetricsListener checks that base serves metrics that count the requests of checkPublicListener.
func checkMetricsListener(t *testing.T, base string) {
	t.Helper()

	status, body := testutil.Fetch(t, http.MethodGet, base+"/metrics")
	if status != http.StatusOK || !strings.Contains(body, `http_requests_total{method="GET",route="/healthz/live"`) {
		t.Errorf("metrics = %d, want 200 counting the requests served:\n%s", status, body)
	}

	for _, kind := range []string{
		jobs.CleanupKind, jobs.ReencryptKind, jobs.ReadLibrariesKind, jobs.ReadLibraryKind,
	} {
		for _, state := range []string{"queued", "running", "failed"} {
			if series := `jobs{kind="` + kind + `",state="` + state + `"} `; !strings.Contains(body, series) {
				t.Errorf("metrics do not report %s:\n%s", series, body)
			}
		}
	}
}

// A library root that is not there, such as a share that is not mounted yet, does not stop the service. The log names
// it by its position in the list, never by its path (003/FR-027).
func TestRunStartsWithALibraryRootThatIsMissingAndLogsItsPosition(t *testing.T) {
	t.Parallel()

	present := t.TempDir()
	missing := filepath.Join(present, "unmounted-share")
	file := filepath.Join(present, "not-a-folder")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig(testutil.ScratchDatabase(t))
	cfg.LibraryRoots = []string{present, missing, file}

	r := start(t, cfg)
	r.waitListening(t)

	var positions []any

	for _, entry := range r.logs.Entries() {
		if entry["msg"] == "library root is not a folder the service can reach" {
			if entry["level"] != "WARN" {
				t.Errorf("level = %v, want WARN", entry["level"])
			}

			positions = append(positions, entry["position"])
		}
	}

	if !slices.Equal(positions, []any{2.0, 3.0}) {
		t.Errorf("positions = %v, want those of the missing folder and of the file, 2 and 3", positions)
	}

	for _, name := range []string{present, "unmounted-share", "not-a-folder"} {
		if r.logs.Contains(name) {
			t.Errorf("the logs show a path of the library roots:\n%s", r.logs.String())
		}
	}
}

// The HSTS setting reaches the public handler: on, an HTTPS public URL gets Strict-Transport-Security; off, it does
// not, for an operator whose edge sends it.
func TestRunSendsStrictTransportSecurityOnlyWhenHSTSIsOn(t *testing.T) {
	t.Parallel()

	for name, on := range map[string]bool{"on": true, "off": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := testConfig(testutil.MigratedDatabase(t))
			cfg.HSTS = on

			r := start(t, cfg)
			r.waitListening(t)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+r.app.Addr()+"/healthz/live",
				http.NoBody)
			if err != nil {
				t.Fatal(err)
			}

			resp := testutil.Send(t, req)

			want := ""
			if on {
				want = "max-age=31536000"
			}

			if got := resp.Header.Get("Strict-Transport-Security"); got != want {
				t.Errorf("HSTS=%v: Strict-Transport-Security = %q, want %q", on, got, want)
			}

			if _, err := r.stop(t); err != nil {
				t.Errorf("Run after cancellation = %v, want nil", err)
			}
		})
	}
}

func TestRunKeepsServingWithMetricsDisabled(t *testing.T) {
	t.Parallel()

	cfg := testConfig(testutil.MigratedDatabase(t))
	cfg.MetricsAddr = ""

	r := start(t, cfg)
	r.waitListening(t)

	status, _ := testutil.Fetch(t, http.MethodGet, "http://"+r.app.Addr()+"/healthz/ready")
	if status != http.StatusOK {
		t.Errorf("readiness status = %d, want 200", status)
	}

	if _, err := r.stop(t); err != nil {
		t.Errorf("Run after cancellation = %v, want nil", err)
	}

	if !hasEntry(r.logs, "shutdown requested") || hasEntry(r.logs, "metrics listener failed") {
		t.Errorf("the service did not run until it was cancelled:\n%s", r.logs.String())
	}
}

// A listener that stops on its own is a failure: the service stops with the rest rather than run without it, and the
// error says which listener it was.
func TestRunStopsWhenAListenerFailsOnItsOwn(t *testing.T) {
	t.Parallel()

	newListener := func(t *testing.T) net.Listener {
		t.Helper()

		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = l.Close() })

		return l
	}

	cases := map[string]struct{ failing, wantLog, wantErr string }{
		"metrics": {"metrics", "metrics listener failed", "serving the metrics listener"},
		"public":  {"public", "public listener failed", "serving the public listener"},
	}

	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			public, publicListener := &http.Server{ReadHeaderTimeout: time.Second}, newListener(t)
			metrics, metricsListener := &http.Server{ReadHeaderTimeout: time.Second}, newListener(t)

			// Serving on a closed listener fails at once.
			if tt.failing == "metrics" {
				_ = metricsListener.Close()
			} else {
				_ = publicListener.Close()
			}

			logs := testutil.NewLogCapture(t)

			ctx, cancel := context.WithTimeout(t.Context(), waitTimeout)
			defer cancel()

			err := app.WaitForListeners(
				ctx,
				logs.Logger(),
				time.Second,
				public,
				publicListener,
				metrics,
				metricsListener,
			)

			if ctx.Err() != nil {
				t.Fatal("the service did not notice that the listener stopped")
			}

			if !hasEntry(logs, tt.wantLog) {
				t.Errorf("no %q entry:\n%s", tt.wantLog, logs.String())
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("stopping after the failure = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// With metrics disabled there is no metrics listener to fail, and the service waits for the public one alone.
func TestRunWaitsForThePublicListenerAloneWithMetricsDisabled(t *testing.T) {
	t.Parallel()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer listener.Close()

	ctx, cancel := context.WithCancel(t.Context())
	logs := testutil.NewLogCapture(t)

	cancel() // the service is asked to stop at once

	public := &http.Server{ReadHeaderTimeout: time.Second}
	if err = app.WaitForListeners(ctx, logs.Logger(), time.Second, public, listener, nil, nil); err != nil {
		t.Errorf("stopping after a cancellation = %v, want nil", err)
	}

	if !hasEntry(logs, "shutdown requested") {
		t.Errorf("the service did not wait until it was cancelled:\n%s", logs.String())
	}
}

// encryptionKey is a configured key whose bytes all hold fill.
func encryptionKey(id string, fill byte) config.EncryptionKey {
	return config.EncryptionKey{ID: id, Key: bytes.Repeat([]byte{fill}, config.EncryptionKeyLength)}
}

// runOnce starts the service with cfg, waits until it serves and stops it.
func runOnce(t *testing.T, cfg config.Config) {
	t.Helper()

	r := start(t, cfg)
	r.waitListening(t)

	if _, err := r.stop(t); err != nil {
		t.Fatalf("Run after cancellation = %v, want nil", err)
	}
}

// waitRefused waits for a start that must fail and checks that it opened no listener and shows no key.
func (r *running) waitRefused(t *testing.T, keys ...config.EncryptionKey) error {
	t.Helper()

	var err error

	select {
	case err = <-r.done:
		r.done <- err // keep it for the cleanup
	case <-r.app.Listening():
		t.Fatalf("the App started listening\nlogs: %s", r.logs.String())
	case <-time.After(waitTimeout):
		t.Fatalf("Run did not return\nlogs: %s", r.logs.String())
	}

	if err == nil {
		t.Fatalf("Run = nil, want a refused start\nlogs: %s", r.logs.String())
	}

	for _, started := range []string{"background jobs started", "metrics listener started", "public listener started"} {
		if hasEntry(r.logs, started) {
			t.Errorf("%q before the start was refused:\n%s", started, r.logs.String())
		}
	}

	for _, key := range keys {
		for _, form := range []string{
			string(key.Key), base64.StdEncoding.EncodeToString(key.Key), hex.EncodeToString(key.Key),
		} {
			if strings.Contains(err.Error(), form) {
				t.Errorf("the error %q shows a key", err)
			}
		}
	}

	return err
}

// 001/FR-049: a key that is not the one of its ID stops the start before anything is served.
func TestRunRefusesToStartWithAWrongEncryptionKey(t *testing.T) {
	t.Parallel()

	cfg := testConfig(testutil.MigratedDatabase(t))
	runOnce(t, cfg)

	right, wrong := cfg.EncryptionKeys[0], encryptionKey("k1", 9)
	testutil.RegisterEncryptionKeys(t, right)
	cfg.EncryptionKeys = []config.EncryptionKey{wrong}

	err := start(t, cfg).waitRefused(t, right, wrong)
	if !errors.Is(err, secrets.ErrWrongKey) || !strings.Contains(err.Error(), `"k1"`) {
		t.Errorf("Run = %v, want an error wrapping secrets.ErrWrongKey that names k1", err)
	}
}

func TestRunRefusesToStartWithoutAKeyThatAStoredSecretUses(t *testing.T) {
	t.Parallel()

	cfg := testConfig(testutil.MigratedDatabase(t))
	storeSecretUnderKey(t, cfg.DatabaseURL.Reveal(), "retired")

	err := start(t, cfg).waitRefused(t, cfg.EncryptionKeys...)
	if !errors.Is(err, secrets.ErrMissingKey) || !strings.Contains(err.Error(), `"retired"`) {
		t.Errorf("Run = %v, want an error wrapping secrets.ErrMissingKey that names retired", err)
	}
}

// storeSecretUnderKey stores an instance secret setting as if it had been encrypted under the key keyID.
func storeSecretUnderKey(t *testing.T, databaseURL, keyID string) {
	t.Helper()

	conn := connect(t, databaseURL)

	_, err := conn.Exec(t.Context(), `
		INSERT INTO settings (scope, key, ciphertext, key_id, updated_at)
		VALUES ('instance', 'oidc.example.client_secret', '\x00'::bytea, $1, now())`, keyID)
	if err != nil {
		t.Fatalf("storing a secret setting: %v", err)
	}
}

// connect opens a connection to databaseURL that is closed when the test ends.
func connect(t *testing.T, databaseURL string) *pgx.Conn {
	t.Helper()

	conn, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	return conn
}

// A new key in front of the old one, then a restart: the first step of a rotation.
func TestRunStartsWithANewKeyInFrontAndStoresItsCheck(t *testing.T) {
	t.Parallel()

	cfg := testConfig(testutil.MigratedDatabase(t))
	runOnce(t, cfg)

	cfg.EncryptionKeys = append([]config.EncryptionKey{encryptionKey("k2", 2)}, cfg.EncryptionKeys...)
	runOnce(t, cfg)

	var ids []string

	err := connect(t, cfg.DatabaseURL.Reveal()).
		QueryRow(t.Context(), `SELECT array_agg(key_id ORDER BY key_id) FROM key_checks`).Scan(&ids)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(ids, []string{"k1", "k2"}) {
		t.Errorf("key checks stored for %v, want [k1 k2]", ids)
	}
}

// 001/SC-008: two restarts and no secret entered again.
func TestRunMovesStoredSecretsToANewKeySoThatTheOldOneCanBeRemoved(t *testing.T) {
	t.Parallel()

	const secret = "made-up client secret of a provider"

	cfg := testConfig(testutil.MigratedDatabase(t))
	runOnce(t, cfg)
	storeClientSecret(t, cfg, secret)

	old, next := cfg.EncryptionKeys[0], encryptionKey("k2", 2)
	cfg.EncryptionKeys = []config.EncryptionKey{next, old}
	r := start(t, cfg)
	r.waitListening(t)

	deadline := time.Now().Add(waitTimeout)
	for ; !hasEntry(r.logs, "reencryption complete"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the secrets were not re-encrypted\nlogs: %s", r.logs.String())
		}
	}

	if _, err := r.stop(t); err != nil {
		t.Fatalf("Run after cancellation = %v, want nil", err)
	}

	cfg.EncryptionKeys = []config.EncryptionKey{next}
	runOnce(t, cfg)

	service, _ := secretSettings(t, cfg)

	got, found, err := service.Secret(t.Context(), settings.ScopeInstance, uuid.Nil(), clientSecretKey)
	if err != nil || !found || got != secret {
		t.Errorf("Secret = %q, %v, %v; want the stored value under the new key alone", got, found, err)
	}
}

const clientSecretKey = "oidc.example.client_secret"

// secretSettings returns a settings service on the database of cfg with its keys, and that database.
func secretSettings(t *testing.T, cfg config.Config) (*settings.Service, *store.DB) {
	t.Helper()

	pool, err := store.Open(t.Context(), cfg.DatabaseURL.Reveal(), 2)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(pool.Close)

	keyring, err := secrets.NewKeyring(cfg.EncryptionKeys, clock.RealRandom{})
	if err != nil {
		t.Fatal(err)
	}

	db := store.NewDB(pool)

	return settings.NewService(settings.Config{
		DB: db, Registry: settings.Default(), Keyring: keyring, Clock: clock.RealClock{},
	}), db
}

// storeClientSecret stores the client secret of a provider, as an administrator does.
func storeClientSecret(t *testing.T, cfg config.Config, value string) {
	t.Helper()

	testutil.RegisterSecret(t, value)

	admin := uuid.NewV7()

	err := dbq.New(connect(t, cfg.DatabaseURL.Reveal())).CreateUser(t.Context(), dbq.CreateUserParams{
		ID: admin, Email: "admin@example.com", DisplayName: "Admin", CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}

	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	service, db := secretSettings(t, cfg)

	// A provider's client secret is stored in the transaction that changes the provider.
	err = db.InTx(t.Context(), func(tx store.Tx) error {
		_, putErr := service.PutIn(t.Context(), tx, settings.Actor{UserID: admin, Admin: true},
			settings.ScopeInstance, clientSecretKey, raw)

		return putErr //nolint:wrapcheck // reported below
	})
	if err != nil {
		t.Fatalf("storing the secret: %v", err)
	}
}

func TestRunStartsTwoInstancesAtOnce(t *testing.T) {
	t.Parallel()

	cfg := testConfig(testutil.ScratchDatabase(t))

	first, second := start(t, cfg), start(t, cfg)

	for _, r := range []*running{first, second} {
		r.waitListening(t)
	}
}

// A metrics listener that cannot bind stops the start, and what was started with it.
func TestRunFailsAndCleansUpWhenTheMetricsAddressIsTaken(t *testing.T) {
	t.Parallel()

	taken, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()

	cfg := testConfig(testutil.MigratedDatabase(t))
	cfg.MetricsAddr = taken.Addr().String()

	r := start(t, cfg)

	select {
	case err := <-r.done:
		r.done <- err // keep it for the cleanup

		if err == nil || !strings.Contains(err.Error(), cfg.MetricsAddr) {
			t.Errorf("Run = %v, want an error naming the metrics address", err)
		}
	case <-time.After(waitTimeout):
		t.Fatal("Run did not return")
	}

	if !hasEntry(r.logs, "background jobs started") || !hasEntry(r.logs, "background jobs stopped") {
		t.Errorf("the job runner was not started and stopped again:\n%s", r.logs.String())
	}

	if hasEntry(r.logs, "public listener started") || !hasEntry(r.logs, "stopped") {
		t.Errorf("the service did not stop before the public listener:\n%s", r.logs.String())
	}
}

func TestRunFailsAndCleansUpWhenTheListenAddressIsTaken(t *testing.T) {
	t.Parallel()

	taken, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()

	cfg := testConfig(testutil.MigratedDatabase(t))
	cfg.ListenAddr = taken.Addr().String()

	r := start(t, cfg)

	select {
	case err := <-r.done:
		r.done <- err // keep it for the cleanup

		if err == nil || !strings.Contains(err.Error(), cfg.ListenAddr) {
			t.Errorf("Run = %v, want an error naming the listen address", err)
		}
	case <-time.After(waitTimeout):
		t.Fatal("Run did not return")
	}

	if !hasEntry(r.logs, "metrics listener stopped") {
		t.Errorf("the metrics listener was not stopped:\n%s", r.logs.String())
	}

	if !hasEntry(r.logs, "background jobs stopped") {
		t.Errorf("the job runner was not stopped:\n%s", r.logs.String())
	}
}

func TestNewRejectsMissingDependencies(t *testing.T) {
	t.Parallel()

	full := app.Deps{
		Logger: testutil.NewLogCapture(t).Logger(),
		Clock:  clock.RealClock{},
		Random: clock.RealRandom{},
	}

	cases := map[string]func(*app.Deps){
		"logger": func(d *app.Deps) { d.Logger = nil },
		"clock":  func(d *app.Deps) { d.Clock = nil },
		"random": func(d *app.Deps) { d.Random = nil },
	}

	for name, drop := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			deps := full
			drop(&deps)

			if _, err := app.New(testConfig("postgres://example.invalid/db"), deps); err == nil {
				t.Errorf("New without a %s succeeded, want an error", name)
			}
		})
	}
}

// A request that is running when the service stops gets the shutdown timeout to finish: it is answered in full, and
// the stop ends cleanly. The metrics listener does not wait for it.
func TestARunningRequestFinishesWhenTheServiceStops(t *testing.T) {
	t.Parallel()

	newListener := func() net.Listener {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}

		return l
	}

	running, release := make(chan struct{}), make(chan struct{})
	public := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			close(running)
			<-release

			_, _ = io.WriteString(w, "finished")
		}),
	}
	metrics := &http.Server{ReadHeaderTimeout: time.Second}
	publicListener, metricsListener := newListener(), newListener()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	logs := testutil.NewLogCapture(t)
	stopped := make(chan error, 1)

	go func() {
		stopped <- app.WaitForListeners(
			ctx, logs.Logger(), waitTimeout, public, publicListener, metrics, metricsListener,
		)
	}()

	answer := make(chan string, 1)

	go func() {
		_, body := testutil.Fetch(t, http.MethodGet, "http://"+publicListener.Addr().String()+"/")
		answer <- body
	}()

	<-running
	cancel()
	waitRefusing(t, publicListener.Addr().String())
	waitRefusing(t, metricsListener.Addr().String())
	close(release)

	if got := <-answer; got != "finished" {
		t.Errorf("the request running at the stop got %q, want its whole answer", got)
	}

	if err := <-stopped; err != nil {
		t.Errorf("stopping = %v, want a clean stop", err)
	}
}

// waitRefusing waits until nothing accepts connections at addr any more, which is how a test sees that the stop of a
// listener has begun.
func waitRefusing(t *testing.T, addr string) {
	t.Helper()

	deadline := time.Now().Add(waitTimeout)

	for {
		conn, err := (&net.Dialer{Timeout: 100 * time.Millisecond}).DialContext(t.Context(), "tcp", addr)
		if err != nil {
			return
		}

		_ = conn.Close()

		if time.Now().After(deadline) {
			t.Fatalf("%s still accepts connections", addr)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// The configured trusted proxies reach the public listener: X-Forwarded-For from one of them is taken as it comes,
// from anybody else it is warned about.
func TestRunBelievesXForwardedForOnlyFromTheTrustedProxies(t *testing.T) {
	t.Parallel()

	const warning = "ignoring X-Forwarded-For from a peer that is not a trusted proxy; " +
		"if a reverse proxy is in front, list it in TRUSTED_PROXIES, or every client has its address " +
		"and failed sign-ins are limited for all of them together (logged once)"

	for name, tt := range map[string]struct {
		trusted []netip.Prefix
		warns   bool
	}{
		"peer listed":     {trusted: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}},
		"peer not listed": {warns: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := testConfig(testutil.MigratedDatabase(t))
			cfg.TrustedProxies = tt.trusted

			r := start(t, cfg)
			r.waitListening(t)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
				"http://"+r.app.Addr()+"/healthz/live", http.NoBody)
			if err != nil {
				t.Fatalf("building the request: %v", err)
			}

			req.Header.Set("X-Forwarded-For", "198.51.100.9")

			testutil.Send(t, req)

			if _, err := r.stop(t); err != nil {
				t.Errorf("Run after cancellation = %v, want nil", err)
			}

			if got := hasEntry(r.logs, warning); got != tt.warns {
				t.Errorf("warning logged = %v, want %v:\n%s", got, tt.warns, r.logs.String())
			}
		})
	}
}

// The started service runs the cleanup at once, and it removes what has expired.
func TestRunRemovesExpiredData(t *testing.T) {
	t.Parallel()

	databaseURL := testutil.MigratedDatabase(t)
	conn := connect(t, databaseURL)

	_, err := conn.Exec(t.Context(), `
		INSERT INTO security_events (id, occurred_at, kind)
		VALUES ('0190d0f0-0000-7000-8000-000000000001', now() - interval '400 days', 'signed_out')`)
	if err != nil {
		t.Fatal(err)
	}

	r := start(t, testConfig(databaseURL))
	r.waitListening(t)

	deadline := time.Now().Add(waitTimeout)

	for left := 1; left > 0; time.Sleep(50 * time.Millisecond) {
		if err = conn.QueryRow(t.Context(), `SELECT count(*) FROM security_events`).Scan(&left); err != nil {
			t.Fatal(err)
		}

		if time.Now().After(deadline) {
			t.Fatalf("the cleanup never ran in the started service\nlogs: %s", r.logs.String())
		}
	}

	if _, err = r.stop(t); err != nil {
		t.Errorf("Run after cancellation = %v, want nil", err)
	}

	if !hasEntry(r.logs, "background jobs started") || !hasEntry(r.logs, "background jobs stopped") {
		t.Errorf("the job runner did not log its start and stop:\n%s", r.logs.String())
	}
}

// waitingArgs is a job that runs until it is released, or until its context is cancelled when the worker heeds that.
type waitingArgs struct{}

func (waitingArgs) Kind() string { return "test_waiting" }

type waitingWorker struct {
	river.WorkerDefaults[waitingArgs]

	ignoresCancel    bool
	started, release chan struct{}
}

func (w *waitingWorker) Work(ctx context.Context, _ *river.Job[waitingArgs]) error {
	w.started <- struct{}{}

	cancelled := ctx.Done()
	if w.ignoresCancel {
		cancelled = nil
	}

	select {
	case <-w.release:
		return nil
	case <-cancelled:
		return fmt.Errorf("waiting job: %w", ctx.Err())
	}
}

// A job that still runs when the service stops is cancelled, and the stop ends within the shutdown timeout whether
// the job returns or not. The error names the jobs and nothing that only followed from them.
func TestRunStopsWithinTheShutdownTimeoutWithARunningJob(t *testing.T) {
	t.Parallel()

	for name, ignoresCancel := range map[string]bool{"cancelled": false, "ignoring cancellation": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			worker := &waitingWorker{
				ignoresCancel: ignoresCancel, started: make(chan struct{}, 1), release: make(chan struct{}),
			}
			registry := jobs.NewRegistry()

			if err := jobs.AddWorker(registry, worker); err != nil {
				t.Fatal(err)
			}

			registry.AddPeriodic(river.NewPeriodicJob(
				river.PeriodicInterval(time.Hour),
				func() (river.JobArgs, *river.InsertOpts) { return waitingArgs{}, nil },
				&river.PeriodicJobOpts{RunOnStart: true},
			))

			r := startWithJobs(t, testConfig(testutil.MigratedDatabase(t)), registry)
			r.waitListening(t)
			// Released before the cleanup of the App, which waits for Run.
			t.Cleanup(func() { close(worker.release) })

			select {
			case <-worker.started:
			case <-time.After(waitTimeout):
				t.Fatalf("the job never started\nlogs: %s", r.logs.String())
			}

			took, err := r.stop(t)
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "background jobs") {
				t.Errorf("Run = %v, want an error reporting the forced stop of the jobs", err)
			}

			if err != nil && strings.Contains(err.Error(), "database pool") {
				t.Errorf("Run = %v, want no error about the pool, which had nothing in use", err)
			}

			if took > shutdownTimeout+stopSlack {
				t.Errorf("stopping took %v, want it within the shutdown timeout %v", took, shutdownTimeout)
			}
		})
	}
}

// Once the deadline of a stop is used up, the pool is reported only when something still holds one of its connections.
func TestClosingThePoolReportsOnlyConnectionsInUse(t *testing.T) {
	t.Parallel()

	spent, cancel := context.WithCancel(t.Context())
	cancel()

	idle := testutil.MigratedPool(t)
	if err := app.ClosePool(spent, idle); err != nil {
		t.Errorf("closing an idle pool = %v, want nil", err)
	}

	busy := testutil.MigratedPool(t)

	conn, err := busy.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// Released before the cleanup of the pool, which waits for it.
	t.Cleanup(conn.Release)

	if err = app.ClosePool(spent, busy); !errors.Is(err, context.Canceled) {
		t.Errorf("closing a pool with a connection in use = %v, want the error of the deadline", err)
	}
}

// The documented setup with a separate migration step: the service runs as a role that only reads and writes data,
// and its background jobs start, work and stop.
func TestRunWorksUnderARoleThatOnlyReadsAndWritesData(t *testing.T) {
	t.Parallel()

	databaseURL := testutil.MigratedDatabase(t)
	conn := connect(t, databaseURL)

	_, err := conn.Exec(t.Context(), `
		INSERT INTO security_events (id, occurred_at, kind)
		VALUES ('0190d0f0-0000-7000-8000-000000000001', now() - interval '400 days', 'signed_out')`)
	if err != nil {
		t.Fatal(err)
	}

	r := start(t, testConfig(testutil.RestrictedRole(t, databaseURL)))
	r.waitListening(t)

	// The job is finished only when its row says so, which the role must be allowed to write.
	deadline := time.Now().Add(waitTimeout)

	for done := 0; done == 0; time.Sleep(50 * time.Millisecond) {
		err = conn.QueryRow(t.Context(),
			`SELECT count(*) FROM river_job WHERE kind = 'cleanup_expired' AND state = 'completed'`).Scan(&done)
		if err != nil {
			t.Fatal(err)
		}

		if time.Now().After(deadline) {
			t.Fatalf("the cleanup never completed\nlogs: %s", r.logs.String())
		}
	}

	if _, err = r.stop(t); err != nil {
		t.Errorf("Run after cancellation = %v, want nil", err)
	}

	for _, entry := range r.logs.Entries() {
		if entry["level"] != "INFO" {
			t.Errorf("logged under the restricted role: %v", entry)
		}
	}
}

// The service wires the account operations: a setup link signs its administrator in on the public listener, and the
// sign-ins are counted on the metrics listener.
func TestRunServesTheAccountOperations(t *testing.T) {
	t.Parallel()

	const password = "correct horse battery staple"

	databaseURL := testutil.MigratedDatabase(t)
	cfg := testConfig(databaseURL)

	r := start(t, cfg)
	r.waitListening(t)

	pool, err := pgxpool.New(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	t.Cleanup(pool.Close)

	links := accounts.NewLinks(accounts.LinksConfig{
		DB: store.NewDB(pool), Admins: accounts.NewAdmins(cfg.AdminEmails), PublicURL: cfg.PublicURL,
		Clock: clock.RealClock{}, Random: clock.RealRandom{},
	})

	_, link, err := links.IssueSetupLink(t.Context(), "admin@example.com")
	if err != nil {
		t.Fatalf("IssueSetupLink: %v", err)
	}

	_, token, _ := strings.Cut(link, "#")
	testutil.RegisterSecret(t, token, password)

	resp, body := sendJSON(t, r, http.MethodPost, "/api/v1/links/complete",
		map[string]string{"token": token, "display_name": "Ada Lovelace", "password": password}, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("completing the link = %d %s, want 204", resp.StatusCode, body)
	}

	resp, body = sendJSON(t, r, http.MethodGet, "/api/v1/me", nil, resp.Cookies())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"is_admin":true`) {
		t.Errorf("GET /me = %d %s, want the administrator", resp.StatusCode, body)
	}

	// The settings and the export of one's own account are wired too.
	checkOwnData(t, r, resp.Request.Cookies())

	// The configured administrators reach the check of who may call an operation for administrators.
	checkUserList(t, r, resp.Request.Cookies())

	resp, body = sendJSON(t, r, http.MethodPost, "/api/v1/auth/sign-in",
		map[string]string{"email": "admin@example.com", "password": password}, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("signing in = %d %s, want 204", resp.StatusCode, body)
	}

	checkPasskeys(t, r)
	checkProviders(t, r, cfg.PublicURL, resp.Cookies())

	_, body = testutil.Fetch(t, http.MethodGet, "http://"+r.app.MetricsAddr()+"/metrics")
	if !strings.Contains(body, `auth_sign_in_total{method="password",outcome="success"} 1`) {
		t.Error("the metrics do not count the sign-in")
	}

	if _, err := r.stop(t); err != nil {
		t.Errorf("Run after cancellation = %v, want nil", err)
	}
}

// checkPasskeys checks that passkeys are wired, for the host of the public URL.
func checkPasskeys(t *testing.T, r *running) {
	t.Helper()

	resp, body := sendJSON(t, r, http.MethodPost, "/api/v1/auth/passkey/start", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"rpId":"`+publicHost+`"`) {
		t.Errorf("starting a sign-in with a passkey = %d %s, want 200 for the host", resp.StatusCode, body)
	}
}

// checkProviders checks that signing in through identity providers is wired: an instance without a provider lists none,
// the start of a sign-in at an unknown one leads back to the sign-in page, and a provider that the administrator of
// cookies adds gets a redirect address at publicURL.
func checkProviders(t *testing.T, r *running, publicURL string, cookies []*http.Cookie) {
	t.Helper()

	resp, body := sendJSON(t, r, http.MethodGet, "/api/v1/auth/providers", nil, nil)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Errorf("GET /auth/providers = %d %s, want 200 with no provider", resp.StatusCode, body)
	}

	// The client follows the redirect to the sign-in page, which a test instance without the web app does not have.
	resp, _ = sendJSON(t, r, http.MethodGet, "/auth/oidc/unknown/start?intent=signin", nil, nil)
	if got := resp.Request.URL.RequestURI(); got != "/sign-in?error=provider_not_found" {
		t.Errorf("starting at an unknown provider led to %s", got)
	}

	resp, body = sendJSON(t, r, http.MethodPost, "/api/v1/admin/identity-providers", map[string]any{
		"slug": "corp", "display_name": "Corp ID", "issuer": "https://login.example.com", "client_id": "tonesmith",
		"enabled": false,
	}, cookies)

	want := `"redirect_uri":"` + publicURL + `/auth/oidc/corp/callback"`
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, want) {
		t.Errorf("adding a provider = %d %s, want 201 with %s", resp.StatusCode, body, want)
	}
}

// checkOwnData checks that the user of cookies gets their settings, of which none is declared yet, and their archive.
func checkOwnData(t *testing.T, r *running, cookies []*http.Cookie) {
	t.Helper()

	resp, body := sendJSON(t, r, http.MethodGet, "/api/v1/me/settings", nil, cookies)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Errorf("GET /me/settings = %d %s, want 200 with no setting", resp.StatusCode, body)
	}

	resp, body = sendJSON(t, r, http.MethodPost, "/api/v1/me/export", nil, cookies)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "PK") {
		t.Errorf("POST /me/export = %d, want 200 with a ZIP archive", resp.StatusCode)
	}
}

// checkUserList checks that the administrator of cookies may list the users.
func checkUserList(t *testing.T, r *running, cookies []*http.Cookie) {
	t.Helper()

	resp, body := sendJSON(t, r, http.MethodGet, "/api/v1/admin/users", nil, cookies)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"email":"admin@example.com"`) {
		t.Errorf("GET /admin/users = %d %s, want 200 with the administrator", resp.StatusCode, body)
	}
}

// sendJSON sends body as JSON, with cookies, to the public listener of r, and returns the response with its body.
func sendJSON(
	t *testing.T,
	r *running,
	method, path string,
	body any,
	cookies []*http.Cookie,
) (*http.Response, string) {
	t.Helper()

	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}

	req, err := http.NewRequestWithContext(t.Context(), method, "http://"+r.app.Addr()+path, bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}

	req.Host = publicHost
	req.Header.Set("Content-Type", "application/json")

	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	resp := testutil.Send(t, req)

	text, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the body: %v", err)
	}

	return resp, string(text)
}
