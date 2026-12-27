// Package secrets encrypts secret values at rest with the keys from the configuration (ENCRYPTION_KEYS).
//
// A [Keyring] uses AES-256-GCM. The first configured key encrypts everything new; all of them decrypt, so that values
// written before a new first key was added stay readable. The caller stores the key ID that [Keyring.Encrypt] returns
// next to the ciphertext. A [Binding] names the setting a value belongs to and is authenticated with it, so that a
// ciphertext copied elsewhere does not open there.
//
// [Keyring.Verify] is the check at start that the configured keys are the ones the stored data was encrypted with. It
// keeps one [KeyCheck] per key, a fixed value encrypted under it, which no [Binding] opens.
//
// Errors, String and log forms show key IDs only, never a key or a plaintext.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
)

var (
	// ErrNoKeys is returned by [NewKeyring] when no key is given.
	ErrNoKeys = errors.New("secrets: no encryption keys configured")
	// ErrInvalidKey is returned by [NewKeyring] for a key without an ID, with a repeated ID or of the wrong length.
	ErrInvalidKey = errors.New("secrets: invalid encryption key")
	// ErrUnknownKey is returned by [Keyring.Decrypt] when the key ID of the value is not configured.
	ErrUnknownKey = errors.New("secrets: unknown encryption key")
	// ErrDecrypt is returned by [Keyring.Decrypt] when the value does not authenticate: it was altered, it belongs to
	// another binding, or the key under its ID is not the one that encrypted it.
	ErrDecrypt = errors.New("secrets: ciphertext does not authenticate")
)

// Binding names the setting that an encrypted value belongs to. The value opens only with the same three parts.
type Binding struct {
	// Scope is the kind of the setting, such as that of the instance or of a user.
	Scope string
	// Owner identifies whose setting it is; it is empty when the scope has no owner.
	Owner string
	// Name is the name of the setting.
	Name string
}

// associatedData encodes the binding for authentication. Different bindings never give the same bytes.
func (b Binding) associatedData() []byte {
	return encodeParts(b.Scope, b.Owner, b.Name)
}

// encodeParts encodes parts as associated data. Each part follows its length, so that no character has to be reserved
// as a separator, and the bytes can be read back as one list of parts only: two lists that differ, in a part or in how
// many there are, never give the same bytes.
func encodeParts(parts ...string) []byte {
	var data []byte

	for _, part := range parts {
		data = binary.AppendUvarint(data, uint64(len(part)))
		data = append(data, part...)
	}

	return data
}

// Keyring encrypts and decrypts with the configured keys. It keeps the ciphers and not the key bytes, and is safe
// for concurrent use when its source of randomness is.
type Keyring struct {
	// ids lists the key IDs in configured order; the first one encrypts.
	ids    []string
	aeads  map[string]cipher.AEAD
	random clock.Random
}

// NewKeyring builds a keyring from the configured keys, the first of which encrypts. Nonces come from random.
func NewKeyring(keys []config.EncryptionKey, random clock.Random) (*Keyring, error) {
	if len(keys) == 0 {
		return nil, ErrNoKeys
	}

	keyring := &Keyring{
		ids:    make([]string, 0, len(keys)),
		aeads:  make(map[string]cipher.AEAD, len(keys)),
		random: random,
	}

	for i, key := range keys {
		aead, err := newAEAD(key)
		if err == nil && keyring.aeads[key.ID] != nil {
			err = fmt.Errorf("%w: key ID %q is configured twice", ErrInvalidKey, key.ID)
		}

		if err != nil {
			return nil, fmt.Errorf("encryption key %d: %w", i+1, err)
		}

		keyring.ids = append(keyring.ids, key.ID)
		keyring.aeads[key.ID] = aead
	}

	return keyring, nil
}

// newAEAD returns the AES-256-GCM cipher of key.
func newAEAD(key config.EncryptionKey) (cipher.AEAD, error) {
	if key.ID == "" {
		return nil, fmt.Errorf("%w: the key ID is empty", ErrInvalidKey)
	}

	// AES would also take a shorter key and silently be the weaker variant.
	if len(key.Key) != config.EncryptionKeyLength {
		return nil, fmt.Errorf("%w: key %q is not %d bytes long", ErrInvalidKey, key.ID, config.EncryptionKeyLength)
	}

	block, err := aes.NewCipher(key.Key)
	if err != nil {
		return nil, fmt.Errorf("creating the cipher of key %q: %w", key.ID, err)
	}

	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("creating the GCM mode of key %q: %w", key.ID, err)
	}

	return aead, nil
}

// Primary returns the ID of the first key, the one [Keyring.Encrypt] uses.
func (k *Keyring) Primary() string {
	return k.ids[0]
}

// Encrypt encrypts plaintext for binding under the first key, with a fresh random nonce. It returns the ID of that
// key, to be stored with the ciphertext, which is the nonce followed by the sealed text and its tag.
func (k *Keyring) Encrypt(plaintext []byte, binding Binding) (keyID string, ciphertext []byte, err error) {
	keyID = k.Primary()

	ciphertext, err = k.seal(keyID, plaintext, binding.associatedData())
	if err != nil {
		return "", nil, err
	}

	return keyID, ciphertext, nil
}

// Decrypt opens a ciphertext that [Keyring.Encrypt] made under keyID for binding. It returns [ErrUnknownKey] when
// keyID is not configured and [ErrDecrypt] when the ciphertext does not authenticate.
func (k *Keyring) Decrypt(keyID string, ciphertext []byte, binding Binding) ([]byte, error) {
	return k.open(keyID, ciphertext, binding.associatedData())
}

// String shows the key IDs, the encrypting one first.
func (k *Keyring) String() string {
	return "secrets.Keyring{keys: " + strings.Join(k.ids, ",") + "}"
}

// GoString shows what [Keyring.String] shows.
func (k *Keyring) GoString() string {
	return k.String()
}

// LogValue shows the key IDs, the encrypting one first.
func (k *Keyring) LogValue() slog.Value {
	return slog.GroupValue(slog.Any("key_ids", slices.Clone(k.ids)))
}

// seal encrypts under the configured key keyID with a fresh random nonce, which starts the result.
func (k *Keyring) seal(keyID string, plaintext, associatedData []byte) ([]byte, error) {
	aead := k.aeads[keyID]

	nonce, err := k.random.Bytes(aead.NonceSize())
	if err != nil {
		return nil, fmt.Errorf("reading a nonce: %w", err)
	}

	return aead.Seal(nonce, nonce, plaintext, associatedData), nil
}

// open reverses [Keyring.seal].
func (k *Keyring) open(keyID string, ciphertext, associatedData []byte) ([]byte, error) {
	aead := k.aeads[keyID]
	if aead == nil {
		return nil, fmt.Errorf("%w: key %q is not configured", ErrUnknownKey, keyID)
	}

	nonceSize := aead.NonceSize()
	if len(ciphertext) < nonceSize+aead.Overhead() {
		return nil, fmt.Errorf("%w: ciphertext under key %q is too short", ErrDecrypt, keyID)
	}

	plaintext, err := aead.Open(nil, ciphertext[:nonceSize], ciphertext[nonceSize:], associatedData)
	if err != nil {
		return nil, fmt.Errorf("%w: ciphertext under key %q", ErrDecrypt, keyID)
	}

	return plaintext, nil
}
