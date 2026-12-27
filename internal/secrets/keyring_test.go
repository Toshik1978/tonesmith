package secrets_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

const (
	nonceLength = 12
	tagLength   = 16
	plaintext   = "made-up client secret"
)

// binding is the setting the values of these tests belong to.
func binding() secrets.Binding {
	return secrets.Binding{Scope: "user", Owner: "0195f6a0-0000-7000-8000-000000000001", Name: "example.api_token"}
}

// key returns a configured encryption key whose bytes all hold fill.
func key(id string, fill byte) config.EncryptionKey {
	return config.EncryptionKey{ID: id, Key: bytes.Repeat([]byte{fill}, config.EncryptionKeyLength)}
}

func newKeyring(t *testing.T, keys ...config.EncryptionKey) *secrets.Keyring {
	t.Helper()

	testutil.RegisterEncryptionKeys(t, keys...)
	testutil.RegisterSecret(t, plaintext)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	return keyring
}

func encrypt(t *testing.T, keyring *secrets.Keyring, to secrets.Binding) (keyID string, ciphertext []byte) {
	t.Helper()

	keyID, ciphertext, err := keyring.Encrypt([]byte(plaintext), to)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	return keyID, ciphertext
}

// assertHidden fails when text shows the bytes of one of the keys, or the plaintext, in a usual encoding.
func assertHidden(t *testing.T, text string, keys ...config.EncryptionKey) {
	t.Helper()

	hidden := [][]byte{[]byte(plaintext)}
	for _, k := range keys {
		if len(k.Key) > 0 {
			hidden = append(hidden, k.Key)
		}
	}

	for _, value := range hidden {
		for _, form := range []string{
			string(value),
			base64.StdEncoding.EncodeToString(value),
			hex.EncodeToString(value),
			strings.Trim(fmt.Sprintf("%d", value), "[]"), // the way %v prints bytes
		} {
			if strings.Contains(text, form) {
				t.Errorf("%q reveals a key or the plaintext", text)
			}
		}
	}
}

// 001/FR-049: the operator's keys each have an ID of their own.
func TestNewKeyringRejectsInvalidKeys(t *testing.T) {
	t.Parallel()

	short := config.EncryptionKey{ID: "short", Key: bytes.Repeat([]byte{7}, 16)}

	tests := []struct {
		name string
		keys []config.EncryptionKey
		want error
	}{
		{name: "no keys", keys: nil, want: secrets.ErrNoKeys},
		{name: "key too short", keys: []config.EncryptionKey{key("k1", 1), short}, want: secrets.ErrInvalidKey},
		{name: "empty ID", keys: []config.EncryptionKey{key("", 1)}, want: secrets.ErrInvalidKey},
		{name: "duplicate ID", keys: []config.EncryptionKey{key("k1", 1), key("k1", 2)}, want: secrets.ErrInvalidKey},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := secrets.NewKeyring(tt.keys, clock.RealRandom{})
			if !errors.Is(err, tt.want) {
				t.Fatalf("NewKeyring error = %v, want %v", err, tt.want)
			}

			assertHidden(t, err.Error(), tt.keys...)
		})
	}
}

// 001/FR-047: a secret is stored encrypted and bound to its setting.
func TestEncryptAndDecryptRoundTrip(t *testing.T) {
	t.Parallel()

	keyring := newKeyring(t, key("k2", 2), key("k1", 1))

	keyID, ciphertext := encrypt(t, keyring, binding())

	if keyID != "k2" {
		t.Errorf("Encrypt key ID = %q, want the first key, k2", keyID)
	}

	if want := nonceLength + len(plaintext) + tagLength; len(ciphertext) != want {
		t.Errorf("ciphertext is %d bytes long, want nonce, text and tag: %d", len(ciphertext), want)
	}

	if bytes.Contains(ciphertext, []byte(plaintext)) {
		t.Errorf("ciphertext %x contains the plaintext", ciphertext)
	}

	got, err := keyring.Decrypt(keyID, ciphertext, binding())
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}

	if string(got) != plaintext {
		t.Errorf("Decrypt = %q, want %q", got, plaintext)
	}
}

func TestEncryptTakesAFreshNonceFromTheRandomSource(t *testing.T) {
	t.Parallel()

	keyring, err := secrets.NewKeyring([]config.EncryptionKey{key("k1", 1)}, clock.NewFakeRandom())
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	_, first := encrypt(t, keyring, binding())
	_, second := encrypt(t, keyring, binding())

	// The fake source yields 0, 1, 2, ...: the first nonce is bytes 0 to 11, the second 12 to 23.
	if !bytes.HasPrefix(first, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}) ||
		!bytes.HasPrefix(second, []byte{12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23}) {
		t.Errorf("ciphertexts %x and %x do not start with the nonces of the random source", first, second)
	}

	if bytes.Equal(first[nonceLength:], second[nonceLength:]) {
		t.Error("the same plaintext was sealed the same way twice")
	}
}

func TestEncryptFailsWhenTheRandomSourceFails(t *testing.T) {
	t.Parallel()

	keyring, err := secrets.NewKeyring([]config.EncryptionKey{key("k1", 1)}, testutil.FailingRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	keyID, ciphertext, err := keyring.Encrypt([]byte(plaintext), binding())
	if !errors.Is(err, testutil.ErrNoEntropy) {
		t.Fatalf("Encrypt error = %v, want %v", err, testutil.ErrNoEntropy)
	}

	if keyID != "" || ciphertext != nil {
		t.Errorf("Encrypt = %q, %x beside the error", keyID, ciphertext)
	}

	assertHidden(t, err.Error(), key("k1", 1))
}

// refused checks that the value does not open, and that the error tells nothing about it.
func refused(t *testing.T, keyring *secrets.Keyring, keyID string, ciphertext []byte, as secrets.Binding) {
	t.Helper()

	got, err := keyring.Decrypt(keyID, ciphertext, as)
	if !errors.Is(err, secrets.ErrDecrypt) || got != nil {
		t.Fatalf("Decrypt(%x, %+v) = %q, %v; want error %v", ciphertext, as, got, err, secrets.ErrDecrypt)
	}

	assertHidden(t, err.Error(), key("k1", 1), key("k1", 9))
}

func TestDecryptRefusesEveryChangedByte(t *testing.T) {
	t.Parallel()

	keyring := newKeyring(t, key("k1", 1))
	keyID, ciphertext := encrypt(t, keyring, binding())

	// Every position of nonce, sealed text and tag, with its lowest and its highest bit.
	for i := range ciphertext {
		for _, bit := range []byte{0x01, 0x80} {
			changed := bytes.Clone(ciphertext)
			changed[i] ^= bit

			refused(t, keyring, keyID, changed, binding())
		}
	}
}

func TestDecryptRefusesAnotherLength(t *testing.T) {
	t.Parallel()

	keyring := newKeyring(t, key("k1", 1))
	keyID, ciphertext := encrypt(t, keyring, binding())

	for length := range ciphertext {
		refused(t, keyring, keyID, ciphertext[:length], binding())
	}

	refused(t, keyring, keyID, append(bytes.Clone(ciphertext), 0), binding())
}

func TestDecryptRefusesAnotherKeyUnderTheSameID(t *testing.T) {
	t.Parallel()

	keyID, ciphertext := encrypt(t, newKeyring(t, key("k1", 1)), binding())

	refused(t, newKeyring(t, key("k1", 9)), keyID, ciphertext, binding())
}

// A value must not be readable once it has been moved to another scope, owner or name.
func TestDecryptOpensOnlyWithTheSameBinding(t *testing.T) {
	t.Parallel()

	keyring := newKeyring(t, key("k1", 1))
	keyID, ciphertext := encrypt(t, keyring, binding())

	otherScope, otherOwner, noOwner, otherName := binding(), binding(), binding(), binding()
	otherScope.Scope = "instance"
	otherOwner.Owner = "0195f6a0-0000-7000-8000-000000000002"
	noOwner.Owner = ""
	otherName.Name = "example.other_token"

	for name, other := range map[string]secrets.Binding{
		"other scope": otherScope,
		"other owner": otherOwner,
		"no owner":    noOwner,
		"other name":  otherName,
		"nothing":     {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			refused(t, keyring, keyID, ciphertext, other)
		})
	}
}

// Parts that hold separators, length bytes or pieces of each other must not run into one another.
func TestNoTwoBindingsShareTheirAssociatedData(t *testing.T) {
	t.Parallel()

	parts := []string{
		"", "a", "b", "ab", "|", "a|", "|b", ":", "/", "\x00", "\x01", "\x01a", "a\x01b", "\x02ab",
		// Lengths on both sides of the step from one length byte to two.
		strings.Repeat("a", 127), strings.Repeat("a", 128), strings.Repeat("a", 129),
	}
	seen := map[string]secrets.Binding{}

	for _, scope := range parts {
		for _, owner := range parts {
			for _, name := range parts {
				triple := secrets.Binding{Scope: scope, Owner: owner, Name: name}
				data := string(secrets.AssociatedData(triple))

				if earlier, ok := seen[data]; ok {
					t.Fatalf("%+q and %+q authenticate the same data %q", earlier, triple, data)
				}

				seen[data] = triple
			}
		}
	}
}

func TestDecryptRefusesAnUnknownKeyID(t *testing.T) {
	t.Parallel()

	keyID, ciphertext := encrypt(t, newKeyring(t, key("k1", 1)), binding())

	got, err := newKeyring(t, key("k2", 2)).Decrypt(keyID, ciphertext, binding())
	if !errors.Is(err, secrets.ErrUnknownKey) || errors.Is(err, secrets.ErrDecrypt) || got != nil {
		t.Fatalf("Decrypt = %q, %v; want only error %v", got, err, secrets.ErrUnknownKey)
	}

	if !strings.Contains(err.Error(), `"k1"`) {
		t.Errorf("error %q does not name the key ID k1", err)
	}

	assertHidden(t, err.Error(), key("k1", 1), key("k2", 2))
}

// 001/FR-049 and the rotation it allows: a new first key encrypts while the older one still reads.
func TestAnOlderKeyStillDecryptsAfterRotation(t *testing.T) {
	t.Parallel()

	oldID, old := encrypt(t, newKeyring(t, key("k1", 1)), binding())
	rotated := newKeyring(t, key("k2", 2), key("k1", 1))

	got, err := rotated.Decrypt(oldID, old, binding())
	if err != nil || string(got) != plaintext {
		t.Fatalf("Decrypt with the older key = %q, %v; want %q", got, err, plaintext)
	}

	newID, ciphertext := encrypt(t, rotated, binding())
	if newID != "k2" {
		t.Errorf("Encrypt key ID after rotation = %q, want k2", newID)
	}

	if _, err = newKeyring(t, key("k2", 2)).Decrypt(newID, ciphertext, binding()); err != nil {
		t.Errorf("the new value does not open with the new key alone: %v", err)
	}
}

func TestKeyringShowsKeyIDsAndNeverKeys(t *testing.T) {
	t.Parallel()

	k1, k2 := key("k1", 'A'), key("k2", 'B')
	keyring := newKeyring(t, k1, k2)

	var text, structured bytes.Buffer

	slog.New(slog.NewTextHandler(&text, nil)).Info("keyring", slog.Any("keyring", keyring))
	slog.New(slog.NewJSONHandler(&structured, nil)).Info("keyring", slog.Any("keyring", keyring))

	for _, form := range []string{
		keyring.String(),
		fmt.Sprintf("%+v", keyring),
		fmt.Sprintf("%#v", keyring),
		text.String(),
		structured.String(),
	} {
		assertHidden(t, form, k1, k2)

		if !strings.Contains(form, "k1") || !strings.Contains(form, "k2") {
			t.Errorf("%q does not show the key IDs", form)
		}
	}

	// A copy of the value has none of the methods above and prints its fields.
	assertHidden(t, fmt.Sprintf("%+v", *keyring), k1, k2)
}
