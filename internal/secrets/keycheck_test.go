package secrets_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/mock/gomock"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/secrets/secretsmock"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// verifiedAt is the fake clock time at which the verifications in these tests run.
func verifiedAt() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

// keysInUse returns a store of ciphertext that must be asked once for the key IDs in use, and answers ids or err.
func keysInUse(t *testing.T, ids []string, err error) *secretsmock.MockKeyReferences {
	t.Helper()

	references := secretsmock.NewMockKeyReferences(gomock.NewController(t))
	references.EXPECT().KeyIDsInUse(gomock.Any()).Return(ids, err)

	return references
}

// verify runs the start-up verification of a keyring made of keys against the key checks in pool.
func verify(
	t *testing.T,
	pool *pgxpool.Pool,
	keys []config.EncryptionKey,
	references ...secrets.KeyReferences,
) error {
	t.Helper()

	keyring := newKeyring(t, keys...)

	err := keyring.Verify(
		context.Background(),
		store.NewKeyChecks(pool),
		clock.NewFakeClock(verifiedAt()),
		references...,
	)
	if err != nil {
		return fmt.Errorf("verifying %s: %w", keyring, err)
	}

	return nil
}

// storedKeyChecks returns the key checks in the database.
func storedKeyChecks(t *testing.T, pool *pgxpool.Pool) []secrets.KeyCheck {
	t.Helper()

	checks, err := store.NewKeyChecks(pool).List(context.Background())
	if err != nil {
		t.Fatalf("reading the key checks: %v", err)
	}

	return checks
}

func storedKeyIDs(checks []secrets.KeyCheck) []string {
	ids := make([]string, 0, len(checks))
	for _, check := range checks {
		ids = append(ids, check.KeyID)
	}

	slices.Sort(ids)

	return ids
}

// 001/FR-049: the stored proof of each key is what a later start holds the key to.
func TestVerifyCreatesAKeyCheckForEveryConfiguredKey(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	if err := verify(t, pool, []config.EncryptionKey{key("k2", 2), key("k1", 1)}); err != nil {
		t.Fatalf("Verify on an empty database: %v", err)
	}

	checks := storedKeyChecks(t, pool)
	if got := storedKeyIDs(checks); !slices.Equal(got, []string{"k1", "k2"}) {
		t.Fatalf("key checks stored for %v, want [k1 k2]", got)
	}

	for _, check := range checks {
		if len(check.Canary) == 0 || strings.Contains(string(check.Canary), "key check") {
			t.Errorf("canary of %s = %x, want opaque ciphertext", check.KeyID, check.Canary)
		}

		if !check.CreatedAt.Equal(verifiedAt()) {
			t.Errorf("created_at of %s = %v, want the clock's %v", check.KeyID, check.CreatedAt, verifiedAt())
		}
	}
}

func TestVerifyKeepsTheStoredKeyChecksOnRestart(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	keys := []config.EncryptionKey{key("k2", 2), key("k1", 1)}

	if err := verify(t, pool, keys); err != nil {
		t.Fatalf("Verify on an empty database: %v", err)
	}

	checks := storedKeyChecks(t, pool)

	// A restart with the same keys verifies the stored canaries and adds nothing.
	if err := verify(t, pool, keys); err != nil {
		t.Fatalf("Verify after a restart with the same keys: %v", err)
	}

	again := storedKeyChecks(t, pool)
	if len(again) != len(checks) {
		t.Fatalf("restart changed the key checks from %d rows to %d", len(checks), len(again))
	}

	for i := range again {
		if !bytes.Equal(again[i].Canary, checks[i].Canary) {
			t.Errorf("restart rewrote the canary of %s", again[i].KeyID)
		}
	}
}

func TestVerifyRefusesAWrongKey(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	right, wrong := key("k1", 1), key("k1", 9)

	if err := verify(t, pool, []config.EncryptionKey{right}); err != nil {
		t.Fatalf("first Verify: %v", err)
	}

	err := verify(t, pool, []config.EncryptionKey{wrong})
	if !errors.Is(err, secrets.ErrWrongKey) {
		t.Fatalf("Verify with different bytes under the same key ID = %v, want %v", err, secrets.ErrWrongKey)
	}

	if !strings.Contains(err.Error(), `"k1"`) {
		t.Errorf("error %q does not name the key ID k1", err)
	}

	assertHidden(t, err.Error(), right, wrong)
}

func TestVerifyRefusesAKeyInUseThatIsNotConfigured(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	k1, k2 := key("k1", 1), key("k2", 2)

	if err := verify(t, pool, []config.EncryptionKey{k1}); err != nil {
		t.Fatalf("first Verify: %v", err)
	}

	err := verify(t, pool, []config.EncryptionKey{k2}, keysInUse(t, []string{"k1", "k2"}, nil))
	if !errors.Is(err, secrets.ErrMissingKey) {
		t.Fatalf("Verify without a key that stored secrets use = %v, want %v", err, secrets.ErrMissingKey)
	}

	if !strings.Contains(err.Error(), `"k1"`) || strings.Contains(err.Error(), `"k2"`) {
		t.Errorf("error %q should name the missing key k1 and only it", err)
	}

	assertHidden(t, err.Error(), k1, k2)
}

func TestVerifyReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	if err := verify(t, pool, []config.EncryptionKey{key("k1", 1), key("k2", 2)}); err != nil {
		t.Fatalf("first Verify: %v", err)
	}

	err := verify(t, pool,
		[]config.EncryptionKey{key("k1", 7), key("k2", 8)},
		keysInUse(t, []string{"k0"}, nil),
		keysInUse(t, []string{"k3"}, nil),
	)

	if !errors.Is(err, secrets.ErrWrongKey) || !errors.Is(err, secrets.ErrMissingKey) {
		t.Fatalf("Verify = %v, want both %v and %v", err, secrets.ErrWrongKey, secrets.ErrMissingKey)
	}

	for _, id := range []string{`"k0"`, `"k1"`, `"k2"`, `"k3"`} {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("error %q does not name key %s", err, id)
		}
	}
}

func TestVerifyFailsWhenAKeyReferenceSourceFails(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	sourceErr := errors.New("settings unavailable")

	err := verify(t, pool, []config.EncryptionKey{key("k1", 1)}, keysInUse(t, nil, sourceErr))
	if !errors.Is(err, sourceErr) {
		t.Fatalf("Verify = %v, want the reference source's error", err)
	}
}

// A rotation: a new key goes in front, and the old one is removed once no secret uses it. Its check stays behind and
// does not by itself keep the key required.
func TestVerifyAllowsAKeyRotation(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	k1, k2 := key("k1", 1), key("k2", 2)

	if err := verify(t, pool, []config.EncryptionKey{k1}, keysInUse(t, []string{"k1"}, nil)); err != nil {
		t.Fatalf("Verify before rotation: %v", err)
	}

	if err := verify(t, pool, []config.EncryptionKey{k2, k1}, keysInUse(t, []string{"k1"}, nil)); err != nil {
		t.Fatalf("Verify with the new key prepended: %v", err)
	}

	if got := storedKeyIDs(storedKeyChecks(t, pool)); !slices.Equal(got, []string{"k1", "k2"}) {
		t.Fatalf("key checks stored for %v after prepending k2, want [k1 k2]", got)
	}

	// Re-encryption has moved every secret to k2; the retired key's check alone does not block the start.
	if err := verify(t, pool, []config.EncryptionKey{k2}, keysInUse(t, []string{"k2"}, nil)); err != nil {
		t.Fatalf("Verify after removing the retired key: %v", err)
	}
}

// overtakenKeyChecks is a key check store in which another instance starts, and stores its checks, between the read
// of an instance and its own first write.
type overtakenKeyChecks struct {
	secrets.KeyCheckStore

	rival func(ctx context.Context, checks secrets.KeyCheckStore) error
}

func (s overtakenKeyChecks) Add(ctx context.Context, check secrets.KeyCheck) error {
	if err := s.rival(ctx, s.KeyCheckStore); err != nil {
		return fmt.Errorf("starting the other instance: %w", err)
	}

	if err := s.KeyCheckStore.Add(ctx, check); err != nil {
		return fmt.Errorf("adding the check: %w", err)
	}

	return nil
}

// Instances that start at once with different bytes under one new ID must not both serve: what one of them encrypts,
// the other could not read.
func TestVerifyRefusesAKeyThatLostTheRaceForItsID(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	first, second := key("k1", 1), key("k1", 9)
	other := newKeyring(t, first)
	checks := overtakenKeyChecks{
		KeyCheckStore: store.NewKeyChecks(pool),
		rival: func(ctx context.Context, checks secrets.KeyCheckStore) error {
			return other.Verify(ctx, checks, clock.NewFakeClock(verifiedAt()))
		},
	}

	err := newKeyring(t, second).Verify(context.Background(), checks, clock.NewFakeClock(verifiedAt()))
	if !errors.Is(err, secrets.ErrWrongKey) {
		t.Fatalf("Verify after another key took the ID = %v, want %v", err, secrets.ErrWrongKey)
	}

	if !strings.Contains(err.Error(), `"k1"`) {
		t.Errorf("error %q does not name the key ID k1", err)
	}

	assertHidden(t, err.Error(), first, second)

	// The check stored first is kept.
	if err = verify(t, pool, []config.EncryptionKey{first}); err != nil {
		t.Errorf("Verify with the key that came first: %v", err)
	}
}

func TestVerifyFromConcurrentInstancesAgreesOnOneCanaryPerKey(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	keys := []config.EncryptionKey{key("k1", 1)}

	const instances = 4

	errs := make([]error, instances)

	var wg sync.WaitGroup
	for i := range instances {
		wg.Go(func() { errs[i] = verify(t, pool, keys) })
	}

	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("instance %d: Verify: %v", i, err)
		}
	}

	if got := storedKeyIDs(storedKeyChecks(t, pool)); !slices.Equal(got, []string{"k1"}) {
		t.Errorf("key checks stored for %v, want [k1]", got)
	}
}

// A refused start must leave nothing behind: the check of a new key that was mistyped, stored by a start that failed
// over another key, would refuse the corrected key from then on.
func TestARefusedVerifyStoresNoKeyCheck(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	if err := verify(t, pool, []config.EncryptionKey{key("k1", 1)}); err != nil {
		t.Fatalf("first Verify: %v", err)
	}

	err := verify(t, pool, []config.EncryptionKey{key("k2", 7), key("k1", 9)})
	if !errors.Is(err, secrets.ErrWrongKey) {
		t.Fatalf("Verify with a wrong k1 = %v, want %v", err, secrets.ErrWrongKey)
	}

	err = verify(t, pool, []config.EncryptionKey{key("k3", 7)}, keysInUse(t, []string{"k1"}, nil))
	if !errors.Is(err, secrets.ErrMissingKey) {
		t.Fatalf("Verify without k1 = %v, want %v", err, secrets.ErrMissingKey)
	}

	if got := storedKeyIDs(storedKeyChecks(t, pool)); !slices.Equal(got, []string{"k1"}) {
		t.Errorf("key checks stored for %v after refused starts, want [k1]", got)
	}

	if err = verify(t, pool, []config.EncryptionKey{key("k2", 2), key("k1", 1)}); err != nil {
		t.Errorf("Verify with the corrected keys: %v", err)
	}
}

func TestVerifyFailsWhenTheRandomSourceFails(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)
	k1 := key("k1", 1)
	testutil.RegisterEncryptionKeys(t, k1)

	keyring, err := secrets.NewKeyring([]config.EncryptionKey{k1}, testutil.FailingRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	err = keyring.Verify(context.Background(), store.NewKeyChecks(pool), clock.NewFakeClock(verifiedAt()))
	if !errors.Is(err, testutil.ErrNoEntropy) {
		t.Fatalf("Verify = %v, want %v", err, testutil.ErrNoEntropy)
	}

	if checks := storedKeyChecks(t, pool); len(checks) != 0 {
		t.Errorf("%d key checks stored without a nonce", len(checks))
	}
}

func TestVerifyFailsWhenTheKeyChecksCannotBeRead(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	keyring := newKeyring(t, key("k1", 1))

	err := keyring.Verify(ctx, store.NewKeyChecks(testutil.MigratedPool(t)), clock.NewFakeClock(verifiedAt()))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Verify = %v, want %v", err, context.Canceled)
	}
}

// A check is the same kind of ciphertext under the same keys as a secret setting. Whoever can write to the database
// must not be able to pass one off as the other.
func TestAKeyCheckDoesNotOpenAsASetting(t *testing.T) {
	t.Parallel()

	pool := testutil.MigratedPool(t)

	if err := verify(t, pool, []config.EncryptionKey{key("k1", 1)}); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	checks := storedKeyChecks(t, pool)
	if len(checks) != 1 {
		t.Fatalf("%d key checks stored, want 1", len(checks))
	}

	keyring := newKeyring(t, key("k1", 1))

	for _, as := range []secrets.Binding{
		{},
		{Scope: "key check", Owner: "k1"},
		{Scope: "key check", Name: "k1"},
		{Owner: "key check", Name: "k1"},
		{Scope: "instance", Name: "k1"},
	} {
		refused(t, keyring, "k1", checks[0].Canary, as)
	}
}

func TestASettingDoesNotPassAsAKeyCheck(t *testing.T) {
	t.Parallel()

	for _, as := range []secrets.Binding{
		{},
		{Scope: "key check", Owner: "k1"},
		{Scope: "key check", Name: "k1"},
		{Owner: "key check", Name: "k1"},
	} {
		t.Run(fmt.Sprintf("%+q", as), func(t *testing.T) {
			t.Parallel()

			pool := testutil.MigratedPool(t)
			keyring := newKeyring(t, key("k1", 1))

			// Even a setting that holds the very text of a check is not one.
			keyID, ciphertext, err := keyring.Encrypt([]byte("tonesmith key check"), as)
			if err != nil {
				t.Fatalf("Encrypt: %v", err)
			}

			check := secrets.KeyCheck{KeyID: keyID, Canary: ciphertext, CreatedAt: verifiedAt()}
			if err = store.NewKeyChecks(pool).Add(context.Background(), check); err != nil {
				t.Fatalf("Add: %v", err)
			}

			err = verify(t, pool, []config.EncryptionKey{key("k1", 1)})
			if !errors.Is(err, secrets.ErrWrongKey) {
				t.Errorf("Verify with a setting stored as the check = %v, want %v", err, secrets.ErrWrongKey)
			}
		})
	}
}

func TestNoBindingSharesTheAssociatedDataOfAKeyCheck(t *testing.T) {
	t.Parallel()

	// Parts that could imitate the encoding of a check, its length bytes included.
	parts := []string{
		"", "k", "k1", "key check", "\x00", "\x02k1", "\x09key check", "key check\x02k1", "ey check", "ey check\x02k1",
	}

	// Key IDs are 1 to 64 characters long.
	for _, keyID := range []string{"k", "k1", strings.Repeat("k", 64)} {
		check := secrets.CheckAssociatedData(keyID)

		for _, scope := range parts {
			for _, owner := range parts {
				for _, name := range append(parts, keyID) {
					binding := secrets.Binding{Scope: scope, Owner: owner, Name: name}
					if bytes.Equal(check, secrets.AssociatedData(binding)) {
						t.Fatalf("%+q authenticates the data of the check of %q", binding, keyID)
					}
				}
			}
		}
	}
}
