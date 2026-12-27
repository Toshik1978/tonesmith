// Package store is ToneSmith's PostgreSQL access: the connection pool, the database the services work on, and the
// schema migrations.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// migrationsDir is the directory, inside the embedded files, that holds the SQL migrations.
const migrationsDir = "migrations"

// Waiting for the schema lock: another instance may be migrating, so retry every second for five minutes.
const (
	lockRetryPeriodSeconds = 1
	lockRetryAttempts      = 300
)

// migrationFiles holds the SQL migrations in version order: 00001_baseline.sql and so on.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// fingerprintLength is how many hex digits of the migration hash MigrationsFingerprint returns.
const fingerprintLength = 12

// MigrationsFingerprint returns a short stable hash of the names and contents of the embedded migrations. It
// changes whenever the migration set does, so tests use it to name a migrated template database.
func MigrationsFingerprint() string {
	hash := sha256.New()

	// fs.WalkDir visits files in lexical order, so the hash does not depend on the platform.
	err := fs.WalkDir(migrationFiles, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		content, err := fs.ReadFile(migrationFiles, path)
		if err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}

		fmt.Fprintf(hash, "%s\x00%d\x00", path, len(content))
		hash.Write(content)

		return nil
	})
	if err != nil {
		// The files are compiled in, so walking them cannot fail.
		panic(fmt.Sprintf("reading the embedded migrations: %v", err))
	}

	return hex.EncodeToString(hash.Sum(nil))[:fingerprintLength]
}

// ErrDatabaseURL is returned by [Open] for a database URL that does not parse. It does not say why, as the URL holds
// the password.
var ErrDatabaseURL = errors.New("store: the database URL is not a valid PostgreSQL connection string")

// Open creates a pool of at most maxConns connections to the database at databaseURL and verifies that the
// database is reachable. The caller closes the pool. Errors never contain the password from the URL.
func Open(ctx context.Context, databaseURL string, maxConns int) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// The error of pgx is left out: it quotes the URL, and does not find the password in every form of it.
		return nil, ErrDatabaseURL
	}

	cfg.MaxConns = int32(maxConns) //nolint:gosec // config.DBMaxConns is validated to fit an int32.

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("creating the connection pool: %w", err)
	}

	if err = pool.Ping(ctx); err != nil {
		pool.Close()

		return nil, fmt.Errorf("connecting to the database: %w", err)
	}

	return pool, nil
}

// Migrate applies every pending embedded migration and returns once the schema is current. It is safe to call
// from several instances at once: they take turns under a PostgreSQL advisory lock, so each migration is applied
// exactly once and the others find nothing left to do.
//
// Migrate uses its own connections, at most two (one holds the lock, one runs the migration), made with the
// pool's connection settings, so it works with any pool size and leaves the pool's connections alone.
//
// It changes nothing and returns ErrServerTooOld when the server is older than the migrations need, or ErrSchemaTooNew
// when a newer version of the service has migrated the database.
func Migrate(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	db := stdlib.OpenDB(*pool.Config().ConnConfig.Copy())
	defer db.Close()

	db.SetMaxOpenConns(2)

	if err := requireServerVersion(ctx, db); err != nil {
		return err
	}

	provider, err := newProvider(db, logger)
	if err != nil {
		return err
	}

	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("applying migrations: %w", err)
	}

	// Asked only now, because a newer version may have migrated the database while this one waited for the lock. On a
	// schema that is ahead, the call above found nothing to apply.
	if err := requireKnownSchema(ctx, provider); err != nil {
		return err
	}

	for _, result := range results {
		logger.InfoContext(ctx, "migration applied",
			"migration", result.Source.Path, "duration", result.Duration.String())
	}

	if len(results) == 0 {
		logger.InfoContext(ctx, "database schema is up to date")
	}

	return nil
}

func newProvider(db *sql.DB, logger *slog.Logger) (*goose.Provider, error) {
	migrations, err := fs.Sub(migrationFiles, migrationsDir)
	if err != nil {
		return nil, fmt.Errorf("opening the embedded migrations: %w", err)
	}

	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(lockRetryPeriodSeconds, lockRetryAttempts))
	if err != nil {
		return nil, fmt.Errorf("creating the schema locker: %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations,
		goose.WithSessionLocker(locker), goose.WithSlog(logger))
	if err != nil {
		return nil, fmt.Errorf("creating the migration provider: %w", err)
	}

	return provider, nil
}
