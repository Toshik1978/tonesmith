package jobs_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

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

// The tests of the move of secrets to a new first key (001/FR-050).

// The secret values the tests store. They are made up and protect nothing.
const (
	hookValue  = "https://hooks.example.com/abc123"
	tokenValue = "not a real token"
)

func reencryptNow() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) }

// keyringOf returns a keyring with one made-up key per ID, the first primary. A key's bytes follow from its ID, so
// keyrings that name the same ID hold the same key.
func keyringOf(t *testing.T, ids ...string) *secrets.Keyring {
	t.Helper()

	keys := make([]config.EncryptionKey, 0, len(ids))
	for _, id := range ids {
		key := sha256.Sum256([]byte(id))
		keys = append(keys, config.EncryptionKey{ID: id, Key: key[:]})
	}

	testutil.RegisterEncryptionKeys(t, keys...)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	return keyring
}

// reencryptFixture is a migrated database with settings services over it that write under different keyrings, and
// the logs of the worker under test.
type reencryptFixture struct {
	pool    *pgxpool.Pool
	capture *testutil.LogCapture
	clock   *clock.FakeClock
	owner   settings.Actor
	admin   settings.Actor
}

func newReencryptFixture(t *testing.T) *reencryptFixture {
	t.Helper()

	f := &reencryptFixture{
		pool:    testutil.MigratedPool(t),
		capture: testutil.NewLogCapture(t, observability.WithCorrelation),
		clock:   clock.NewFakeClock(reencryptNow()),
	}
	f.admin = settings.Actor{UserID: f.user(t, "admin@example.com"), Admin: true}
	f.owner = settings.Actor{UserID: f.user(t, "ada@example.com")}

	return f
}

func (f *reencryptFixture) user(t *testing.T, email string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()

	err := dbq.New(f.pool).CreateUser(context.Background(), dbq.CreateUserParams{
		ID: id, Email: email, DisplayName: "Test", CreatedAt: reencryptNow(),
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	return id
}

func reencryptRegistry(t *testing.T) *settings.Registry {
	t.Helper()

	registry, err := settings.NewRegistry(
		settings.Declaration{Key: "ui.hook", Scope: settings.ScopeInstance, Type: settings.TypeSecret},
		settings.Declaration{Key: "ui.token", Scope: settings.ScopeUser, Type: settings.TypeSecret},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return registry
}

// service returns a settings service that encrypts with keyring.
func (f *reencryptFixture) service(t *testing.T, keyring *secrets.Keyring) *settings.Service {
	t.Helper()

	return settings.NewService(settings.Config{
		DB: store.NewDB(f.pool), Registry: reencryptRegistry(t), Keyring: keyring, Clock: f.clock,
	})
}

// put stores a string value, as the actor, through service. The value of a secret is registered with the leak audit.
func (f *reencryptFixture) put(
	t *testing.T, service *settings.Service, actor settings.Actor, scope settings.Scope, key, value string,
) {
	t.Helper()

	if declaration, ok := reencryptRegistry(t).Lookup(scope, key); ok && declaration.Type == settings.TypeSecret {
		testutil.RegisterSecret(t, value)
	}

	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = service.Put(context.Background(), actor, scope, key, raw); err != nil {
		t.Fatalf("Put %s: %v", key, err)
	}
}

// worker returns a worker that re-encrypts under the primary key of keyring.
func (f *reencryptFixture) worker(keyring *secrets.Keyring, batchSize int32) *jobs.ReencryptWorker {
	return jobs.NewReencryptWorker(jobs.ReencryptConfig{
		DB: f.pool, Keyring: keyring, Clock: f.clock, Logger: f.capture.Logger(), BatchSize: batchSize,
	})
}

func runReencrypt(t *testing.T, worker *jobs.ReencryptWorker) error {
	t.Helper()

	if err := worker.Work(context.Background(), jobs.ReencryptJobFor(worker)); err != nil {
		return fmt.Errorf("working the job: %w", err)
	}

	return nil
}

// stored is the part of a settings row that re-encryption may change or must keep.
type stored struct {
	ciphertext []byte
	keyID      string
	updatedAt  time.Time
	updatedBy  *uuid.UUID
}

func (f *reencryptFixture) row(t *testing.T, scope settings.Scope, owner uuid.UUID, key string) stored {
	t.Helper()

	row, err := dbq.New(f.pool).GetSetting(context.Background(),
		dbq.GetSettingParams{Scope: string(scope), Owner: owner, Key: key})
	if err != nil {
		t.Fatalf("GetSetting %s: %v", key, err)
	}

	if row.KeyID == nil {
		t.Fatalf("setting %s has no key ID", key)
	}

	return stored{ciphertext: row.Ciphertext, keyID: *row.KeyID, updatedAt: row.UpdatedAt, updatedBy: row.UpdatedBy}
}

// secretOf decrypts a stored secret through service.
func (f *reencryptFixture) secretOf(
	t *testing.T, service *settings.Service, scope settings.Scope, owner uuid.UUID, key string,
) string {
	t.Helper()

	value, found, err := service.Secret(context.Background(), scope, owner, key)
	if err != nil || !found {
		t.Fatalf("Secret %s = (found %v, err %v)", key, found, err)
	}

	return value
}

// completion returns the "reencryption complete" log entry.
func (f *reencryptFixture) completion(t *testing.T) map[string]any {
	t.Helper()

	for _, entry := range f.capture.Entries() {
		if entry["msg"] == "reencryption complete" {
			return entry
		}
	}

	t.Fatalf("no reencryption complete entry in the logs: %s", f.capture.String())

	return nil
}

func TestReencryptMovesSecretsFromOldKeysToThePrimaryKey(t *testing.T) {
	t.Parallel()

	f := newReencryptFixture(t)
	old := f.service(t, keyringOf(t, "k1"))
	f.put(t, old, f.admin, settings.ScopeInstance, "ui.hook", hookValue)
	f.put(t, old, f.owner, settings.ScopeUser, "ui.token", tokenValue)

	before := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook")
	rotated := keyringOf(t, "k2", "k1")

	if err := runReencrypt(t, f.worker(rotated, 0)); err != nil {
		t.Fatalf("Work: %v", err)
	}

	after := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook")
	if after.keyID != "k2" || bytes.Equal(after.ciphertext, before.ciphertext) {
		t.Errorf("instance secret: key %q, ciphertext changed %v; want key k2 and a new ciphertext",
			after.keyID, !bytes.Equal(after.ciphertext, before.ciphertext))
	}

	if got := f.row(t, settings.ScopeUser, f.owner.UserID, "ui.token").keyID; got != "k2" {
		t.Errorf("user secret key = %q, want k2", got)
	}

	// With the old key gone the secrets still decrypt, to what was stored, in the row they belong to.
	current := f.service(t, keyringOf(t, "k2"))

	if got := f.secretOf(t, current, settings.ScopeInstance, uuid.Nil(), "ui.hook"); got != hookValue {
		t.Errorf("instance secret = %q, want %q", got, hookValue)
	}

	if got := f.secretOf(t, current, settings.ScopeUser, f.owner.UserID, "ui.token"); got != tokenValue {
		t.Errorf("user secret = %q, want %q", got, tokenValue)
	}
}

// Re-encrypting is nothing a person did, and its outcome is logged without any value.
func TestReencryptKeepsWhoChangedASecretAndLogsTheOutcome(t *testing.T) {
	t.Parallel()

	f := newReencryptFixture(t)
	f.put(t, f.service(t, keyringOf(t, "k1")), f.admin, settings.ScopeInstance, "ui.hook", hookValue)

	before := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook")
	f.clock.Advance(time.Hour)

	if err := runReencrypt(t, f.worker(keyringOf(t, "k2", "k1"), 0)); err != nil {
		t.Fatalf("Work: %v", err)
	}

	after := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook")
	if !after.updatedAt.Equal(before.updatedAt) || after.updatedBy == nil || *after.updatedBy != f.admin.UserID {
		t.Errorf("updated_at, updated_by = %v, %v; want unchanged %v, %v",
			after.updatedAt, after.updatedBy, before.updatedAt, f.admin.UserID)
	}

	entry := f.completion(t)
	if entry["level"] != "INFO" || entry["remaining"] != float64(0) || entry["reencrypted"] != float64(1) {
		t.Errorf("complete entry = %v, want INFO with remaining 0 and reencrypted 1", entry)
	}

	if f.capture.Contains(hookValue) {
		t.Error("the logs contain a secret value")
	}
}

func TestReencryptWorksInBatches(t *testing.T) {
	t.Parallel()

	f := newReencryptFixture(t)
	old := f.service(t, keyringOf(t, "k1"))
	owners := make([]settings.Actor, 5)

	for i := range owners {
		owners[i] = settings.Actor{UserID: f.user(t, fmt.Sprintf("user%d@example.com", i))}
		f.put(t, old, owners[i], settings.ScopeUser, "ui.token", fmt.Sprintf("made-up token %d", i))
	}

	f.put(t, old, f.admin, settings.ScopeInstance, "ui.hook", hookValue)

	if err := runReencrypt(t, f.worker(keyringOf(t, "k2", "k1"), 2)); err != nil {
		t.Fatalf("Work: %v", err)
	}

	current := f.service(t, keyringOf(t, "k2"))

	for i, owner := range owners {
		want := fmt.Sprintf("made-up token %d", i)
		if got := f.secretOf(t, current, settings.ScopeUser, owner.UserID, "ui.token"); got != want {
			t.Errorf("secret of user %d = %q, want %q", i, got, want)
		}
	}

	if got := f.secretOf(t, current, settings.ScopeInstance, uuid.Nil(), "ui.hook"); got != hookValue {
		t.Errorf("instance secret = %q", got)
	}

	if remaining := f.completion(t)["remaining"]; remaining != float64(0) {
		t.Errorf("remaining = %v, want 0", remaining)
	}
}

func TestReencryptDoesNotOverwriteAConcurrentChange(t *testing.T) {
	t.Parallel()

	f := newReencryptFixture(t)
	rotated := keyringOf(t, "k2", "k1")
	f.put(t, f.service(t, keyringOf(t, "k1")), f.admin, settings.ScopeInstance, "ui.hook", hookValue)

	worker := f.worker(rotated, 0)
	// The administrator saves a new value after the worker has read the row and before it writes.
	jobs.AfterReadForTest(worker, func() {
		f.put(t, f.service(t, rotated), f.admin, settings.ScopeInstance, "ui.hook", "changed meanwhile")
	})

	if err := runReencrypt(t, worker); err != nil {
		t.Fatalf("Work: %v", err)
	}

	current := f.service(t, keyringOf(t, "k2"))
	if got := f.secretOf(t, current, settings.ScopeInstance, uuid.Nil(), "ui.hook"); got != "changed meanwhile" {
		t.Errorf("secret = %q, want the concurrent change to survive", got)
	}

	// The concurrent change was written under the primary key, so nothing is left behind.
	if remaining := f.completion(t)["remaining"]; remaining != float64(0) {
		t.Errorf("remaining = %v, want 0", remaining)
	}
}

func TestReencryptReportsWhatItCouldNotMoveAndKeepsGoing(t *testing.T) {
	t.Parallel()

	f := newReencryptFixture(t)
	f.put(t, f.service(t, keyringOf(t, "k1")), f.owner, settings.ScopeUser, "ui.token", tokenValue)
	// A secret under a key that is not configured cannot be decrypted, so it stays where it is.
	f.put(t, f.service(t, keyringOf(t, "lost")), f.admin, settings.ScopeInstance, "ui.hook", hookValue)

	before := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook")

	if err := runReencrypt(t, f.worker(keyringOf(t, "k2", "k1"), 1)); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := f.row(t, settings.ScopeUser, f.owner.UserID, "ui.token").keyID; got != "k2" {
		t.Errorf("the secret that could be moved is under %q, want k2", got)
	}

	if after := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook"); after.keyID != "lost" ||
		!bytes.Equal(after.ciphertext, before.ciphertext) {
		t.Error("the secret that could not be decrypted was changed")
	}

	entry := f.completion(t)
	if entry["remaining"] != float64(1) || entry["reencrypted"] != float64(1) {
		t.Errorf("complete entry = %v, want remaining 1 and reencrypted 1", entry)
	}

	if entry["level"] != "WARN" {
		t.Errorf("level = %v, want WARN while secrets remain", entry["level"])
	}

	if !f.capture.Contains("ui.hook") {
		t.Error("the setting that could not be moved is not named in the logs")
	}
}

// reencryptJob is a job for the primary key keyID that was enqueued at createdAt.
func reencryptJob(keyID string, createdAt time.Time) *river.Job[jobs.ReencryptArgs] {
	return &river.Job[jobs.ReencryptArgs]{
		JobRow: &rivertype.JobRow{CreatedAt: createdAt},
		Args:   jobs.ReencryptArgs{PrimaryKeyID: keyID},
	}
}

// mismatchFixture is a rotation in progress: a secret under k1 and an instance that still has k1 as its primary key.
type mismatchFixture struct {
	*reencryptFixture

	worker *jobs.ReencryptWorker
	before stored
}

func newMismatchFixture(t *testing.T) *mismatchFixture {
	t.Helper()

	f := newReencryptFixture(t)
	f.put(t, f.service(t, keyringOf(t, "k2", "k1")), f.admin, settings.ScopeInstance, "ui.hook", hookValue)

	return &mismatchFixture{
		reencryptFixture: f,
		// This instance has not been rolled to k2 yet: k1 is its primary key, and it knows k2 as the next.
		worker: f.worker(keyringOf(t, "k1", "k2"), 0),
		before: f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook"),
	}
}

// requireUntouched fails the test when the secret moved or the logs claim the work was done.
func (f *mismatchFixture) requireUntouched(t *testing.T) {
	t.Helper()

	if after := f.row(t, settings.ScopeInstance, uuid.Nil(), "ui.hook"); after.keyID != f.before.keyID ||
		!bytes.Equal(after.ciphertext, f.before.ciphertext) {
		t.Errorf("the secret was moved from %q to %q by a worker for another primary key",
			f.before.keyID, after.keyID)
	}

	if f.capture.Contains("reencryption complete") {
		t.Error("a worker that did nothing logged reencryption complete")
	}
}

// During a rotation an instance that is already on the new key enqueues the job, and one that is not may pick it
// up first. It must leave the secrets alone, since moving them back to the old key would only make more rounds and
// logging completion would tell the operator the old key can go while it still holds the secrets, and it must not
// drop the job, since an instance on the new key may be about to take it.
func TestReencryptSnoozesAYoungJobForAnotherPrimaryKeyWithoutTouchingSecrets(t *testing.T) {
	t.Parallel()

	f := newMismatchFixture(t)

	err := f.worker.Work(context.Background(), reencryptJob("k2", f.clock.Now().Add(-time.Minute)))

	snooze, snoozed := errors.AsType[*river.JobSnoozeError](err)
	if !snoozed {
		t.Fatalf("Work error = %v, want a River snooze, so that an instance on k2 can take the job", err)
	}

	if snooze.Duration <= 0 || snooze.Duration > 5*time.Minute {
		t.Errorf("snooze = %v, want a short wait", snooze.Duration)
	}

	f.requireUntouched(t)

	if !f.capture.Contains("reencryption deferred") {
		t.Errorf("the deferred job left no trace in the logs: %s", f.capture.String())
	}
}

func TestReencryptCancelsAJobForAnotherPrimaryKeyThatHasWaitedTooLong(t *testing.T) {
	t.Parallel()

	f := newMismatchFixture(t)
	job := reencryptJob("k2", f.clock.Now())

	if _, snoozed := errors.AsType[*river.JobSnoozeError](f.worker.Work(context.Background(), job)); !snoozed {
		t.Fatal("a job that was just enqueued was not snoozed")
	}

	// No instance on k2 took it in the whole rolling deployment: nothing is going to, so stop trying.
	f.clock.Advance(time.Hour)

	err := f.worker.Work(context.Background(), job)
	if _, cancelled := errors.AsType[*river.JobCancelError](err); !cancelled {
		t.Fatalf("Work error = %v, want a River cancellation of a job that has waited for an hour", err)
	}

	f.requireUntouched(t)

	if !f.capture.Contains("reencryption cancelled") || !f.capture.Contains("no instance") {
		t.Errorf("the cancellation does not say why in the logs: %s", f.capture.String())
	}
}

func TestReencryptReturnsAnErrorWhenTheDatabaseFails(t *testing.T) {
	t.Parallel()

	f := newReencryptFixture(t)
	f.put(t, f.service(t, keyringOf(t, "k1")), f.admin, settings.ScopeInstance, "ui.hook", hookValue)

	failing := testutil.MigratedPool(t)
	failing.Close()

	worker := jobs.NewReencryptWorker(jobs.ReencryptConfig{
		DB: failing, Keyring: keyringOf(t, "k2", "k1"), Clock: f.clock, Logger: f.capture.Logger(),
	})

	if err := runReencrypt(t, worker); err == nil {
		t.Error("Work succeeded with an unusable database, so River would not retry")
	}

	if f.capture.Contains("reencryption complete") {
		t.Error("a failed run logged reencryption complete")
	}
}

// enqueueFixture is a job client that has not been started, so what it enqueues stays in the queue to count.
type enqueueFixture struct {
	*reencryptFixture

	client *jobs.Client
}

func newEnqueueFixture(t *testing.T) *enqueueFixture {
	t.Helper()

	f := newReencryptFixture(t)
	registry := jobs.NewRegistry()

	err := jobs.RegisterReencryption(registry, jobs.ReencryptConfig{
		DB: f.pool, Keyring: keyringOf(t, "k2", "k1"), Clock: f.clock, Logger: f.capture.Logger(),
	})
	if err != nil {
		t.Fatalf("RegisterReencryption: %v", err)
	}

	client, err := jobs.New(jobs.Config{
		Pool: f.pool, Logger: f.capture.Logger(), Random: clock.NewFakeRandom(), Registry: registry,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return &enqueueFixture{reencryptFixture: f, client: client}
}

func (f *enqueueFixture) queued(t *testing.T) int {
	t.Helper()

	var count int
	err := f.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM river_job WHERE kind = $1`, jobs.ReencryptKind).Scan(&count)
	if err != nil {
		t.Fatalf("counting the queued jobs: %v", err)
	}

	return count
}

func (f *enqueueFixture) enqueue(t *testing.T, keyring *secrets.Keyring) bool {
	t.Helper()

	needed, err := jobs.EnqueueReencryption(context.Background(), f.client, keyring, store.NewSettingKeys(f.pool))
	if err != nil {
		t.Fatalf("EnqueueReencryption: %v", err)
	}

	return needed
}

func TestEnqueueReencryptionOnlyWhenASecretUsesANonPrimaryKey(t *testing.T) {
	t.Parallel()

	f := newEnqueueFixture(t)
	rotated := keyringOf(t, "k2", "k1")

	if f.enqueue(t, rotated) || f.queued(t) != 0 {
		t.Fatal("a job was enqueued with no secret stored")
	}

	f.put(t, f.service(t, rotated), f.admin, settings.ScopeInstance, "ui.hook", hookValue)

	if f.enqueue(t, rotated) || f.queued(t) != 0 {
		t.Fatal("a job was enqueued with every secret on the primary key")
	}

	f.put(t, f.service(t, keyringOf(t, "k1")), f.owner, settings.ScopeUser, "ui.token", tokenValue)

	if !f.enqueue(t, rotated) || f.queued(t) != 1 {
		t.Fatalf("enqueued = false or %d jobs queued, want one job with a secret on an old key", f.queued(t))
	}
}

// Two instances that are on different primary keys during a rotation each enqueue a job for their own key; a job
// for the old key waiting in the queue must not keep the one for the new key from being enqueued, or the
// rotation would wait for a restart.
func TestEnqueueReencryptionKeepsOneJobPerPrimaryKey(t *testing.T) {
	t.Parallel()

	f := newEnqueueFixture(t)
	f.put(t, f.service(t, keyringOf(t, "k0")), f.admin, settings.ScopeInstance, "ui.hook", hookValue)

	k1 := keyringOf(t, "k1", "k0")
	k2 := keyringOf(t, "k2", "k1", "k0")

	for _, keyring := range []*secrets.Keyring{k1, k2, k1, k2} {
		if !f.enqueue(t, keyring) {
			t.Fatal("an instance with secrets on an old key found no work to do")
		}
	}

	if got := f.queued(t); got != 2 {
		t.Errorf("%d jobs queued, want one for k1 and one for k2", got)
	}

	var primaries []string

	rows, err := f.pool.Query(context.Background(),
		`SELECT args->>'primary_key_id' FROM river_job WHERE kind = $1 ORDER BY 1`, jobs.ReencryptKind)
	if err != nil {
		t.Fatalf("reading the queued jobs: %v", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			t.Fatal(err)
		}

		primaries = append(primaries, id)
	}

	if !slices.Equal(primaries, []string{"k1", "k2"}) {
		t.Errorf("primary keys of the queued jobs = %v, want [k1 k2]", primaries)
	}
}
