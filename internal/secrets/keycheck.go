package secrets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

const (
	// canaryPlaintext is the fixed value every key check encrypts.
	canaryPlaintext = "tonesmith key check"
	// canaryPurpose is the first part of what a key check authenticates.
	canaryPurpose = "key check"
)

var (
	// ErrWrongKey is returned by [Keyring.Verify] when a configured key does not decrypt the check stored for its ID:
	// the ID is the same, but the key is not the one the data was encrypted with.
	ErrWrongKey = errors.New("secrets: wrong encryption key")
	// ErrMissingKey is returned by [Keyring.Verify] when stored ciphertext uses a key ID that is not configured.
	ErrMissingKey = errors.New("secrets: missing encryption key")
)

// KeyCheck is the stored proof of one key: a fixed value encrypted under it.
type KeyCheck struct {
	// KeyID identifies the key.
	KeyID string
	// Canary is the fixed value encrypted under the key, bound to the key ID.
	Canary []byte
	// CreatedAt is when the check was stored.
	CreatedAt time.Time
}

// KeyCheckStore keeps the key checks.
type KeyCheckStore interface {
	// List returns every stored key check.
	List(ctx context.Context) ([]KeyCheck, error)
	// Add stores check unless a check for its key ID exists already, in which case the stored one is kept.
	Add(ctx context.Context, check KeyCheck) error
}

// KeyReferences is a store of ciphertext that reports which keys its data is encrypted under.
type KeyReferences interface {
	// KeyIDsInUse returns the IDs of the keys that stored ciphertext is encrypted under.
	KeyIDsInUse(ctx context.Context) ([]string, error)
}

// Verify checks that the configured keys are the keys the stored data was encrypted with. It returns an error, and the
// service must not start, when
//
//   - a configured key does not decrypt the check stored for its ID ([ErrWrongKey]), or
//   - one of references reports a key ID in use that is not configured ([ErrMissingKey]).
//
// Every problem is reported at once, naming key IDs only. Only when there is none does it store a check, dated by clk,
// for each configured key without one: a new key that was mistyped must not leave a check behind that would refuse the
// corrected key after a start that failed for another reason.
//
// The check of a key that is no longer configured stays stored and does not keep the key required: after a rotation,
// only the stores of ciphertext decide whether it is still needed.
func (k *Keyring) Verify(
	ctx context.Context,
	checks KeyCheckStore,
	clk clock.Clock,
	references ...KeyReferences,
) error {
	stored, err := listKeyChecks(ctx, checks)
	if err != nil {
		return err
	}

	missing, err := k.missingKeys(ctx, references)
	if err != nil {
		return err
	}

	if problems := append(k.wrongKeys(stored), missing...); len(problems) > 0 {
		return errors.Join(problems...)
	}

	added, err := k.addKeyChecks(ctx, checks, clk, stored)
	if err != nil || !added {
		return err
	}

	// Another instance starting at the same time may have stored its check first; verify whichever was kept.
	if stored, err = listKeyChecks(ctx, checks); err != nil {
		return err
	}

	return errors.Join(k.wrongKeys(stored)...)
}

// addKeyChecks stores a check for each configured key that is not in stored and reports whether there was one.
func (k *Keyring) addKeyChecks(
	ctx context.Context,
	checks KeyCheckStore,
	clk clock.Clock,
	stored map[string][]byte,
) (bool, error) {
	added := false

	for _, keyID := range k.ids {
		if _, ok := stored[keyID]; ok {
			continue
		}

		canary, err := k.seal(keyID, []byte(canaryPlaintext), checkAssociatedData(keyID))
		if err != nil {
			return false, fmt.Errorf("creating the key check of key %q: %w", keyID, err)
		}

		check := KeyCheck{KeyID: keyID, Canary: canary, CreatedAt: clk.Now()}
		if err = checks.Add(ctx, check); err != nil {
			return false, fmt.Errorf("storing the key check of key %q: %w", keyID, err)
		}

		added = true
	}

	return added, nil
}

// wrongKeys returns an [ErrWrongKey] error for each configured key that does not decrypt its check in stored.
func (k *Keyring) wrongKeys(stored map[string][]byte) []error {
	var problems []error

	for _, keyID := range k.ids {
		canary, ok := stored[keyID]
		if !ok {
			continue
		}

		plaintext, err := k.open(keyID, canary, checkAssociatedData(keyID))
		if err != nil || !bytes.Equal(plaintext, []byte(canaryPlaintext)) {
			problems = append(problems, fmt.Errorf(
				"%w: key %q in ENCRYPTION_KEYS does not decrypt its stored key check, so it is not the key "+
					"the stored data was encrypted with", ErrWrongKey, keyID,
			))
		}
	}

	return problems
}

// missingKeys returns an [ErrMissingKey] error for each key ID in use by references that is not configured, in
// key ID order.
func (k *Keyring) missingKeys(ctx context.Context, references []KeyReferences) ([]error, error) {
	var missing []string

	for _, reference := range references {
		ids, err := reference.KeyIDsInUse(ctx)
		if err != nil {
			return nil, fmt.Errorf("reading the encryption keys in use: %w", err)
		}

		for _, keyID := range ids {
			if k.aeads[keyID] == nil {
				missing = append(missing, keyID)
			}
		}
	}

	slices.Sort(missing)

	var problems []error

	for _, keyID := range slices.Compact(missing) {
		problems = append(problems, fmt.Errorf(
			"%w: key %q is used by stored secrets but is not in ENCRYPTION_KEYS", ErrMissingKey, keyID,
		))
	}

	return problems, nil
}

// listKeyChecks returns the stored key checks by key ID.
func listKeyChecks(ctx context.Context, checks KeyCheckStore) (map[string][]byte, error) {
	list, err := checks.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the key checks: %w", err)
	}

	stored := make(map[string][]byte, len(list))
	for _, check := range list {
		stored[check.KeyID] = check.Canary
	}

	return stored, nil
}

// checkAssociatedData binds a key check to its key ID. It has two parts where the associated data of a [Binding] has
// three, so that no setting can ever share it.
func checkAssociatedData(keyID string) []byte {
	return encodeParts(canaryPurpose, keyID)
}
