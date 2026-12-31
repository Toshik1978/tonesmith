// Package app wires ToneSmith together and runs it.
//
// [App.Run] starts the service in an order that keeps it from serving before it can: it opens the database, applies the
// migrations, checks that the encryption keys are those of the stored data, starts the background jobs and the metrics
// listener and opens the public listener last, so the readiness check can never pass before the schema is current. When
// its context is cancelled it stops everything within the configured shutdown timeout.
package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/cfaccess"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/export"
	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/jobs"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// Timeouts of the public listener. They bound slow or idle clients. No operation is expected to come near them but
// those that send or take a file or a part of one, for which each read or write has the whole timeout.
const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = time.Minute
	idleTimeout       = 120 * time.Second
)

// Deps are the dependencies of an [App] that are not configuration.
type Deps struct {
	// Logger receives every log entry. It should use observability.WithCorrelation, so entries logged with a request
	// or job context carry its correlation ID.
	Logger *slog.Logger
	// Clock tells the time, for example to measure request durations.
	Clock clock.Clock
	// Random generates correlation IDs and encryption nonces.
	Random clock.Random
	// Build is the build of the running binary, reported by the version endpoint.
	Build buildinfo.Info
	// Assets is the built web app, served for every path the API does not handle. Nil serves no web app.
	Assets fs.FS
	// Jobs holds background workers and periodic jobs that Run starts besides those of the service, which it adds to
	// it. Nil means an empty registry.
	Jobs *jobs.Registry
	// AccessTransport reaches Cloudflare for the keys of Access, when it is the login of the instance. Nil means the
	// default transport.
	AccessTransport http.RoundTripper
}

// App is the ToneSmith service: the public HTTP listener, the metrics listener and the background jobs on one
// database.
type App struct {
	cfg       config.Config
	deps      Deps
	listening chan struct{}
	// addr and metricsAddr are set before listening is closed.
	addr        string
	metricsAddr string
}

// New returns an App for cfg, a validated configuration. It checks the dependencies and connects to nothing.
func New(cfg config.Config, deps Deps) (*App, error) {
	switch {
	case deps.Logger == nil:
		return nil, errors.New("creating the application: no logger")
	case deps.Clock == nil:
		return nil, errors.New("creating the application: no clock")
	case deps.Random == nil:
		return nil, errors.New("creating the application: no random source")
	}

	if deps.Jobs == nil {
		deps.Jobs = jobs.NewRegistry()
	}

	return &App{cfg: cfg, deps: deps, listening: make(chan struct{})}, nil
}

// Listening returns a channel that is closed once the public listener accepts connections.
func (a *App) Listening() <-chan struct{} {
	return a.listening
}

// Addr returns the address of the public listener once [App.Listening] is closed. It differs from the configured
// one when port 0 was asked for.
func (a *App) Addr() string {
	return a.addr
}

// MetricsAddr returns the address of the metrics listener once [App.Listening] is closed, or an empty string when
// metrics are disabled.
func (a *App) MetricsAddr() string {
	return a.metricsAddr
}

// Run starts the service and serves until ctx is cancelled or a listener fails, then stops gracefully within the
// shutdown timeout. It returns nil after a clean stop; otherwise the error says why the service did not start,
// why it stopped, or what had to be stopped by force. Run may be called once.
func (a *App) Run(ctx context.Context) error {
	logger := a.deps.Logger
	logger.InfoContext(ctx, "starting tonesmith",
		slog.String("version", a.deps.Build.Version), slog.String("commit", a.deps.Build.Commit))
	a.warnAboutLibraryRoots(ctx)

	pool, err := store.Open(ctx, a.cfg.DatabaseURL.Reveal(), a.cfg.DBMaxConns)
	if err != nil {
		return fmt.Errorf("opening the database: %w", err)
	}

	keyring, err := a.prepare(ctx, pool)
	if err != nil {
		pool.Close()

		return err
	}

	svc, err := a.start(ctx, pool, keyring)
	if err != nil {
		return err
	}

	svc.wait(ctx)

	return svc.stop(ctx)
}

// warnAboutLibraryRoots logs the library roots that are not folders the service can reach, such as a share that is not
// mounted. That does not stop the service. A root is named by its position in the setting: logs hold no path of a
// library.
func (a *App) warnAboutLibraryRoots(ctx context.Context) {
	for i, root := range a.cfg.LibraryRoots {
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			a.deps.Logger.WarnContext(ctx, "library root is not a folder the service can reach",
				slog.Int("position", i+1))
		}
	}
}

// prepare brings the schema up to date and returns the encryption keys once they are checked against what it holds.
func (a *App) prepare(ctx context.Context, pool *pgxpool.Pool) (*secrets.Keyring, error) {
	if err := store.Migrate(ctx, pool, a.deps.Logger); err != nil {
		return nil, fmt.Errorf("migrating the database: %w", err)
	}

	keyring, err := secrets.NewKeyring(a.cfg.EncryptionKeys, a.deps.Random)
	if err != nil {
		return nil, fmt.Errorf("loading the encryption keys: %w", err)
	}

	err = keyring.Verify(ctx, store.NewKeyChecks(pool), a.deps.Clock, store.NewSettingKeys(pool))
	if err != nil {
		return nil, fmt.Errorf("verifying the encryption keys: %w", err)
	}

	a.deps.Logger.InfoContext(ctx, "encryption keys verified", slog.Any("keyring", keyring))

	return keyring, nil
}

// start starts the background jobs, the metrics listener and then the public listener. If one fails, what was started
// is stopped and the pool is closed.
func (a *App) start(ctx context.Context, pool *pgxpool.Pool, keyring *secrets.Keyring) (*services, error) {
	svc := &services{
		logger: a.deps.Logger, pool: pool, shutdownTimeout: a.cfg.ShutdownTimeout,
		registry: observability.NewMetrics(a.deps.Clock),
	}

	// One for the readings and the covers, as it reads one book at a time.
	readers := facts.NewReaders()

	err := a.startJobs(ctx, svc, keyring, readers)
	if err == nil {
		err = a.startMetrics(ctx, svc)
	}

	if err == nil {
		err = a.startPublic(ctx, svc, keyring, readers)
	}

	if err != nil {
		return nil, errors.Join(err, svc.stop(ctx))
	}

	close(a.listening)

	return svc, nil
}

// startJobs registers the jobs of the service, starts working them, and enqueues the re-encryption when stored secrets
// are not under the primary key.
func (a *App) startJobs(
	ctx context.Context, svc *services, keyring *secrets.Keyring, readers *facts.Readers,
) error {
	err := jobs.RegisterCleanup(a.deps.Jobs, store.NewDB(svc.pool), a.deps.Clock, a.deps.Logger)
	if err != nil {
		return fmt.Errorf("setting up the background jobs: %w", err)
	}

	err = jobs.RegisterReencryption(a.deps.Jobs, jobs.ReencryptConfig{
		DB: svc.pool, Keyring: keyring, Clock: a.deps.Clock, Logger: a.deps.Logger,
	})
	if err != nil {
		return fmt.Errorf("setting up the background jobs: %w", err)
	}

	db := store.NewDB(svc.pool)

	err = jobs.RegisterLibraries(a.deps.Jobs, db, library.NewReadings(library.ReadingsConfig{
		DB: db, Roots: a.cfg.LibraryRoots, Clock: a.deps.Clock, Facts: readers, Logger: a.deps.Logger,
	}))
	if err != nil {
		return fmt.Errorf("setting up the background jobs: %w", err)
	}

	client, err := jobs.New(jobs.Config{
		Pool: svc.pool, Logger: a.deps.Logger, Random: a.deps.Random, Registry: a.deps.Jobs,
	})
	if err != nil {
		return fmt.Errorf("setting up the background jobs: %w", err)
	}

	if err = client.Start(ctx); err != nil {
		return fmt.Errorf("starting the background jobs: %w", err)
	}

	svc.jobs = client
	a.deps.Logger.InfoContext(ctx, "background jobs started")

	needed, err := jobs.EnqueueReencryption(ctx, client, keyring, store.NewSettingKeys(svc.pool))
	if err != nil {
		return fmt.Errorf("starting the re-encryption of secrets: %w", err)
	}

	if needed {
		a.deps.Logger.InfoContext(ctx, "reencryption enqueued", slog.String("primary_key_id", keyring.Primary()))
	}

	return nil
}

// startMetrics registers the metrics of the jobs and starts the internal metrics listener, unless metrics are
// disabled.
func (a *App) startMetrics(ctx context.Context, svc *services) error {
	err := jobs.RegisterMetrics(svc.registry.Registry(), jobs.MetricsConfig{
		DB: svc.pool, Kinds: a.deps.Jobs.Kinds(), Logger: a.deps.Logger,
	})
	if err != nil {
		return fmt.Errorf("setting up the metrics: %w", err)
	}

	srv, listener, err := observability.NewMetricsServer(ctx, a.cfg.MetricsAddr, svc.registry.Registry(), a.deps.Logger)
	if err != nil {
		return fmt.Errorf("starting the metrics listener: %w", err)
	}

	if srv == nil {
		return nil
	}

	a.metricsAddr = listener.Addr().String()
	svc.metrics = serve("metrics", srv, listener)

	a.deps.Logger.InfoContext(ctx, "metrics listener started", slog.String("addr", a.metricsAddr))

	return nil
}

// accountOptions sets the services of accounts of opts, on db: the sessions, the users and their administration,
// signing in with a password and with a passkey and the counter of both on the metrics of opts, the one-time links, and
// what users do with their own account: its security, its deletion, its settings, whose secrets keyring encrypts, and
// the export of its data. opts.External must be set before, when there is a login in front of the service.
// They share one password hasher, so that PASSWORD_CHECKS bounds the passwords the whole process checks and hashes at
// once.
func (a *App) accountOptions(
	ctx context.Context,
	opts *httpapi.Options,
	db *store.DB,
	keyring *secrets.Keyring,
) error {
	policy, err := auth.NewPasswordPolicy()
	if err != nil {
		return fmt.Errorf("setting up the accounts: %w", err)
	}

	hasher := auth.NewHasher(a.deps.Random, auth.DefaultHashParams(), a.cfg.PasswordChecks)
	sessions := auth.NewSessions(auth.SessionsConfig{
		DB: db, Clock: a.deps.Clock, Random: a.deps.Random,
		IdleTimeout: a.cfg.SessionIdleTimeout, AbsoluteTimeout: a.cfg.SessionAbsoluteTimeout,
	})

	opts.Sessions, opts.KnownBrowsers = sessions, auth.NewKnownBrowsers(keyring)
	throttle := auth.NewThrottle(db, a.deps.Clock, opts.KnownBrowsers)

	opts.Users = accounts.NewUsers(db, a.deps.Clock)
	opts.Admins = accounts.NewAdmins(a.cfg.AdminEmails)
	opts.Links = accounts.NewLinks(accounts.LinksConfig{
		DB: db, Admins: opts.Admins, Hasher: hasher, Policy: policy, Sessions: sessions,
		PublicURL: a.cfg.PublicURL, InviteTTL: a.cfg.InviteTTL, ResetTTL: a.cfg.ResetLinkTTL,
		Clock: a.deps.Clock, Random: a.deps.Random,
	})

	opts.Account = auth.NewAccount(auth.AccountConfig{
		DB: db, Hasher: hasher, Policy: policy, Throttle: throttle, Clock: a.deps.Clock,
	})
	opts.AccountDeletion = accounts.NewAccountDeletion(accounts.AccountDeletionConfig{
		DB: db, Admins: opts.Admins, Account: opts.Account, Clock: a.deps.Clock,
		WithoutReconfirmation: opts.External != nil,
	})
	opts.Settings = settings.NewService(settings.Config{
		DB: db, Registry: settings.Default(), Keyring: keyring, Clock: a.deps.Clock,
		Guards: []settings.Guard{oidc.PasswordSignInGuard()},
	})
	authenticators := auth.NewAuthenticators(auth.AuthenticatorsConfig{
		DB: db, Settings: opts.Settings, Clock: a.deps.Clock, Random: a.deps.Random,
	})
	opts.Authenticators = authenticators
	opts.UserAdmin = accounts.NewUserAdmin(accounts.UserAdminConfig{
		DB: db, Admins: opts.Admins, Authenticators: authenticators, Settings: opts.Settings, Clock: a.deps.Clock,
	})
	opts.SecurityEvents = securitylog.NewReader(db)
	if otherErr := a.otherSignIns(opts, db, sessions); otherErr != nil {
		return otherErr
	}

	opts.PasswordSignIn, err = auth.NewPasswordSignIn(ctx, auth.PasswordSignInConfig{
		DB: db, Hasher: hasher, Throttle: throttle, Sessions: sessions, Clock: a.deps.Clock,
		Authenticators: authenticators,
	})
	if err != nil {
		return fmt.Errorf("setting up password sign-in: %w", err)
	}

	opts.SignInMetrics, err = observability.NewSignInMetrics(opts.Metrics.Registry())
	if err != nil {
		return fmt.Errorf("setting up password sign-in: %w", err)
	}

	return nil
}

// otherSignIns sets the services of the ways to sign in besides a password of opts, on db: passkeys, the
// administration of identity providers and the sign-ins at them. No provider is contacted until a sign-in starts, so
// one that is down never keeps the service from starting. opts.Settings and opts.Links must be set.
func (a *App) otherSignIns(opts *httpapi.Options, db *store.DB, sessions *auth.Sessions) error {
	var err error
	if opts.Passkeys, err = a.passkeys(db, sessions, opts.Settings); err != nil {
		return err
	}

	verifier, err := oidc.NewVerifier(oidc.Config{Logger: a.deps.Logger, Clock: a.deps.Clock})
	if err != nil {
		return fmt.Errorf("setting up sign-in through identity providers: %w", err)
	}

	opts.Providers = oidc.NewProviders(oidc.ProvidersConfig{
		DB: db, Settings: opts.Settings, PublicURL: a.cfg.PublicURL, Clock: a.deps.Clock,
	})
	opts.Flows = oidc.NewFlows(oidc.FlowsConfig{
		DB: db, Verifier: verifier, Providers: opts.Providers, Settings: opts.Settings, Sessions: sessions,
		Links: opts.Links, Clock: a.deps.Clock, Random: a.deps.Random,
	})

	return nil
}

// passkeys returns the passkey service, whose passkeys belong to the host of the public URL.
func (a *App) passkeys(db *store.DB, sessions *auth.Sessions, instance *settings.Service) (*passkey.Passkeys, error) {
	passkeys, err := passkey.New(passkey.Config{
		DB: db, Sessions: sessions, Settings: instance, PublicURL: a.cfg.PublicURL,
		Clock: a.deps.Clock, Random: a.deps.Random,
	})
	if err != nil {
		return nil, fmt.Errorf("setting up passkeys: %w", err)
	}

	return passkeys, nil
}

// setExternalAuth sets the login in front of the service of opts, on db, when the configuration has one. Nothing of the
// built-in login is taken away here: the handler refuses it, and it is back as soon as the setting is gone.
func (a *App) setExternalAuth(opts *httpapi.Options, db *store.DB) error {
	if a.cfg.ExternalAuth != config.ExternalAuthCloudflareAccess {
		return nil
	}

	tokens, err := cfaccess.New(cfaccess.Config{
		Team: a.cfg.ExternalAuthTeam, Audience: a.cfg.ExternalAuthAudience, Clock: a.deps.Clock,
		Logger: a.deps.Logger, Transport: a.deps.AccessTransport,
	})
	if err != nil {
		return fmt.Errorf("setting up the external login: %w", err)
	}

	opts.External = &httpapi.ExternalAuth{
		Tokens: tokens, Users: a.cfg.ExternalAuthUsers,
		Accounts: accounts.NewExternalSignIn(accounts.ExternalSignInConfig{
			DB: db, Clock: a.deps.Clock, Method: "cloudflare_access",
		}),
	}

	return nil
}

// libraryOptions sets the services of the Library and of the songs of opts, on db, and the export, which needs the
// latter. svc ends the uploads. opts.Settings must be set.
func (a *App) libraryOptions(opts *httpapi.Options, db *store.DB, svc *services, readers *facts.Readers) {
	opts.Libraries = library.NewLibraries(library.Config{
		DB: db, Roots: a.cfg.LibraryRoots, Clock: a.deps.Clock, EnqueueReading: svc.jobs.EnqueueReading,
	})

	opts.Search = library.NewSearch(db)
	opts.Entries = library.NewEntries(db)
	opts.Placements = library.NewPlacements(db)
	opts.Files = library.NewFiles(db, a.cfg.LibraryRoots)
	opts.Covers = library.NewCovers(db, a.cfg.LibraryRoots, readers, a.deps.Logger)
	opts.Songs = songs.NewSongs(db, a.deps.Clock, library.NewAdditions(library.ReadingsConfig{
		DB: db, Roots: a.cfg.LibraryRoots, Clock: a.deps.Clock, Facts: readers, Logger: a.deps.Logger,
	}))
	opts.Uploads = songs.NewUploads(opts.Songs.AddFile, a.deps.Logger)
	svc.uploads = opts.Uploads
	opts.Export = export.NewBuilder(export.Config{
		DB: db, Settings: opts.Settings, Songs: opts.Songs, Clock: a.deps.Clock,
	})
}

// startPublic binds the public listener and serves the HTTP API and the web app on it.
func (a *App) startPublic(
	ctx context.Context, svc *services, keyring *secrets.Keyring, readers *facts.Readers,
) error {
	opts := httpapi.Options{
		PublicURL:      a.cfg.PublicURL,
		Dev:            a.cfg.Dev,
		HSTS:           a.cfg.HSTS,
		TrustedProxies: a.cfg.TrustedProxies,
		Logger:         a.deps.Logger,
		Random:         a.deps.Random,
		Metrics:        svc.registry,
		Readiness:      httpapi.NewDatabaseReadiness(svc.pool),
		Build:          a.deps.Build,
		Assets:         a.deps.Assets,
		Clock:          a.deps.Clock,
	}

	db := store.NewDB(svc.pool)

	if err := a.setExternalAuth(&opts, db); err != nil {
		return err
	}

	if err := a.accountOptions(ctx, &opts, db, keyring); err != nil {
		return err
	}

	a.libraryOptions(&opts, db, svc, readers)

	handler, err := httpapi.NewHandler(opts)
	if err != nil {
		return fmt.Errorf("setting up the public listener: %w", err)
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", a.cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", a.cfg.ListenAddr, err)
	}

	a.addr = listener.Addr().String()
	svc.public = serve("public", &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(a.deps.Logger.Handler(), slog.LevelError),
	}, listener)

	a.deps.Logger.InfoContext(ctx, "public listener started", slog.String("addr", a.addr))

	return nil
}
