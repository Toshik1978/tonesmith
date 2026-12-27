package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/riverqueue/river"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// ReencryptKind is the kind of the job that moves stored secrets to the primary encryption key.
	ReencryptKind = "reencrypt_secrets"

	// reencryptBatchSize is how many secrets are read at a time when ReencryptConfig.BatchSize is zero.
	reencryptBatchSize int32 = 100

	// reencryptSnooze is how long a worker whose primary key is not the job's leaves the job for another instance.
	reencryptSnooze = time.Minute

	// reencryptMaxWait is how long a job for a primary key other than a worker's is kept waiting for an instance
	// with that key, counted from when it was enqueued: longer than a rolling deployment takes.
	reencryptMaxWait = 30 * time.Minute
)

// ReencryptArgs are the arguments of the re-encryption job.
type ReencryptArgs struct {
	// PrimaryKeyID is the ID of the primary encryption key of the instance that enqueued the job: the key the
	// secrets are to be moved to.
	PrimaryKeyID string `json:"primary_key_id" river:"unique"`
}

// Kind returns [ReencryptKind].
func (ReencryptArgs) Kind() string { return ReencryptKind }

// ReencryptConfig holds what the re-encryption needs.
type ReencryptConfig struct {
	// DB is the database the secret settings are stored in.
	DB dbq.DBTX
	// Keyring decrypts a secret under the key it was stored with and encrypts it under its primary key.
	Keyring *secrets.Keyring
	// Clock tells the time, to see how long a job for another primary key has been waiting.
	Clock clock.Clock
	// Logger receives the outcome. It never receives a secret value.
	Logger *slog.Logger
	// BatchSize bounds how many secrets are read and rewritten at a time. Zero means 100.
	BatchSize int32
}

// ReencryptWorker re-encrypts every stored secret setting that is encrypted under a key other than the primary one,
// so that after a key rotation the old key can be removed.
//
// It pages through the secrets by identity, in batches. A secret is written back only if its ciphertext and key ID are
// still what was read: one that somebody changed meanwhile is left as they saved it. updated_at and updated_by stay,
// as re-encrypting changes nothing a person did.
//
// A secret that cannot be decrypted is logged by setting and key ID, never by value, left as it is and counted among
// those remaining; the rest go on. A failing database or random source ends the run with an error, so River retries,
// and only the rest is left to do.
type ReencryptWorker struct {
	river.WorkerDefaults[ReencryptArgs]

	db        dbq.DBTX
	keyring   *secrets.Keyring
	clock     clock.Clock
	logger    *slog.Logger
	batchSize int32

	// afterRead, when set, runs after each batch has been read and before its secrets are rewritten. It is a seam
	// for the tests of concurrent changes.
	afterRead func()
}

// NewReencryptWorker returns a worker for cfg.
func NewReencryptWorker(cfg ReencryptConfig) *ReencryptWorker {
	batchSize := cfg.BatchSize
	if batchSize <= 0 {
		batchSize = reencryptBatchSize
	}

	return &ReencryptWorker{
		db: cfg.DB, keyring: cfg.Keyring, clock: cfg.Clock, logger: cfg.Logger, batchSize: batchSize,
	}
}

// Work re-encrypts the secrets that are not under the primary key and logs "reencryption complete" with how many
// it moved and how many remain under another key.
//
// The job names the primary key of the instance that enqueued it. During a rotation instances differ on which key
// is primary and any of them may pick the job up; one whose primary key is another would move the secrets to its
// own key and report the work done. It leaves the job alone instead: it snoozes the job for a minute, which does not
// count as an attempt, so that an instance with the job's key takes it, and cancels it once it has waited
// [reencryptMaxWait], so that the job of an abandoned rotation does not wait for good.
func (w *ReencryptWorker) Work(ctx context.Context, job *river.Job[ReencryptArgs]) error {
	primary := w.keyring.Primary()

	if job.Args.PrimaryKeyID != primary {
		return w.leaveToOthers(ctx, job, primary)
	}

	queries := dbq.New(w.db)
	cursor := dbq.ListSettingsToReencryptParams{PrimaryKeyID: primary, BatchSize: w.batchSize}
	moved := 0

	for {
		rows, err := queries.ListSettingsToReencrypt(ctx, cursor)
		if err != nil {
			return fmt.Errorf("reading the secrets to re-encrypt: %w", err)
		}

		if len(rows) == 0 {
			break
		}

		if w.afterRead != nil {
			w.afterRead()
		}

		for i := range rows {
			updated, reencryptErr := w.reencrypt(ctx, queries, &rows[i])
			if reencryptErr != nil {
				return reencryptErr
			}

			moved += int(updated)
		}

		last := &rows[len(rows)-1]
		cursor.AfterScope, cursor.AfterOwner, cursor.AfterKey = last.Scope, owner(last), last.Key
	}

	remaining, err := queries.CountSettingsToReencrypt(ctx, primary)
	if err != nil {
		return fmt.Errorf("counting the secrets left under other keys: %w", err)
	}

	level := slog.LevelInfo
	if remaining > 0 {
		level = slog.LevelWarn
	}

	w.logger.Log(ctx, level, "reencryption complete",
		slog.String("primary_key_id", primary),
		slog.Int("reencrypted", moved),
		slog.Int64("remaining", remaining),
	)

	return nil
}

// leaveToOthers handles a job for another primary key than the worker's: snoozed while it is young, cancelled once it
// has waited too long.
func (w *ReencryptWorker) leaveToOthers(ctx context.Context, job *river.Job[ReencryptArgs], primary string) error {
	waited := w.clock.Now().Sub(job.CreatedAt)

	if waited < reencryptMaxWait {
		w.logger.InfoContext(ctx, "reencryption deferred: the job is for another primary key",
			slog.String("job_primary_key_id", job.Args.PrimaryKeyID),
			slog.String("primary_key_id", primary),
			slog.Duration("waited", waited),
		)

		return fmt.Errorf("deferring the job: %w", river.JobSnooze(reencryptSnooze))
	}

	w.logger.WarnContext(ctx, "reencryption cancelled: no instance with the job's primary key took it",
		slog.String("job_primary_key_id", job.Args.PrimaryKeyID),
		slog.String("primary_key_id", primary),
		slog.Duration("waited", waited),
	)

	reason := fmt.Errorf("no instance with primary key %q took the job in %s", job.Args.PrimaryKeyID, reencryptMaxWait)

	return fmt.Errorf("cancelling the job: %w", river.JobCancel(reason))
}

// reencrypt moves one secret to the primary key and reports how many rows it rewrote: none when the secret cannot be
// decrypted or was changed meanwhile. It returns an error only for a failure that a retry may cure.
func (w *ReencryptWorker) reencrypt(ctx context.Context, queries *dbq.Queries, row *dbq.Setting) (int64, error) {
	binding := settings.Binding(row.Scope, row.UserID, row.Key)

	plaintext, err := w.keyring.Decrypt(*row.KeyID, row.Ciphertext, binding)
	if err != nil {
		w.logger.WarnContext(ctx, "secret left under its key",
			slog.String("scope", row.Scope),
			slog.String("setting_key", row.Key),
			slog.Any("user_id", row.UserID),
			slog.String("key_id", *row.KeyID),
			slog.String("reason", err.Error()),
		)

		return 0, nil
	}

	keyID, ciphertext, err := w.keyring.Encrypt(plaintext, binding)
	if err != nil {
		return 0, fmt.Errorf("encrypting secret %s under the primary key: %w", row.Key, err)
	}

	updated, err := queries.ReencryptSetting(ctx, dbq.ReencryptSettingParams{
		NewCiphertext: ciphertext,
		NewKeyID:      &keyID,
		Scope:         row.Scope,
		Owner:         owner(row),
		Key:           row.Key,
		OldCiphertext: row.Ciphertext,
		OldKeyID:      row.KeyID,
	})
	if err != nil {
		return 0, fmt.Errorf("storing secret %s under the primary key: %w", row.Key, err)
	}

	return updated, nil
}

// owner returns the owner of a stored setting: the nil UUID for an instance setting.
func owner(row *dbq.Setting) uuid.UUID {
	if row.UserID == nil {
		return uuid.Nil()
	}

	return *row.UserID
}

// RegisterReencryption adds the re-encryption worker to r. It is registered whether or not a rotation is under
// way; [EnqueueReencryption] decides whether a job is needed.
func RegisterReencryption(r *Registry, cfg ReencryptConfig) error {
	if err := AddWorker(r, NewReencryptWorker(cfg)); err != nil {
		return fmt.Errorf("registering the re-encryption: %w", err)
	}

	return nil
}

// EnqueueReencryption enqueues the re-encryption job, at start, when any key ID in use by refs, the stored secrets,
// is not the primary key of keyring, and reports whether it was needed. The job is unique by the primary key it moves
// the secrets to while it is unfinished, so restarts do not pile jobs up, and the job of an instance that still has
// the old primary key does not keep the one for the new key from being enqueued.
func EnqueueReencryption(
	ctx context.Context, client *Client, keyring *secrets.Keyring, refs secrets.KeyReferences,
) (bool, error) {
	inUse, err := refs.KeyIDsInUse(ctx)
	if err != nil {
		return false, fmt.Errorf("deciding whether secrets need re-encrypting: %w", err)
	}

	primary := keyring.Primary()
	if !slices.ContainsFunc(inUse, func(keyID string) bool { return keyID != primary }) {
		return false, nil
	}

	_, err = client.Insert(ctx, ReencryptArgs{PrimaryKeyID: primary}, &river.InsertOpts{
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: unfinishedStates()},
	})
	if err != nil {
		return false, fmt.Errorf("enqueuing the re-encryption: %w", err)
	}

	return true, nil
}
