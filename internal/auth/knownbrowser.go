package auth

import (
	"encoding/base64"
	"fmt"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/secrets"
)

// knownBrowserScope is the scope of the binding under which the marks of known browsers are encrypted.
const knownBrowserScope = "known_browser"

// KnownBrowsers makes and reads the mark that a browser keeps in a cookie once somebody was signed in with it. An
// attempt on the password of that account from the browser is counted apart ([Throttle]), so that a stranger who keeps
// the account blocked does not keep its owner out. The mark gives nothing else: it is no proof of who the user is.
//
// A mark names the session it was made in, encrypted for the account, and the failures count by that session: however
// many marks one session is given, they share a count, so nobody who holds a session or a mark gets free guesses.
type KnownBrowsers struct {
	keyring *secrets.Keyring
}

// NewKnownBrowsers returns a KnownBrowsers that encrypts with keyring.
func NewKnownBrowsers(keyring *secrets.Keyring) *KnownBrowsers {
	return &KnownBrowsers{keyring: keyring}
}

// Mark returns the mark of a browser in which userID is signed in with session sessionID.
func (k *KnownBrowsers) Mark(userID, sessionID uuid.UUID) (string, error) {
	keyID, ciphertext, err := k.keyring.Encrypt([]byte(sessionID.String()), markBinding(userID))
	if err != nil {
		return "", fmt.Errorf("marking the browser: %w", err)
	}

	return keyID + ":" + base64.RawURLEncoding.EncodeToString(ciphertext), nil
}

// Knows reports whether mark is one of a browser in which userID was signed in.
func (k *KnownBrowsers) Knows(mark string, userID uuid.UUID) bool {
	_, known := k.bucket(mark, userID)

	return known
}

// bucket returns the bucket of the attempts on userID from the browser with mark, and whether mark is one for userID. A
// nil KnownBrowsers knows none.
func (k *KnownBrowsers) bucket(mark string, userID uuid.UUID) (string, bool) {
	keyID, encoded, found := strings.Cut(mark, ":")
	if k == nil || !found {
		return "", false
	}

	ciphertext, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", false
	}

	session, err := k.keyring.Decrypt(keyID, ciphertext, markBinding(userID))
	if err != nil {
		return "", false
	}

	return browserBucketPrefix + string(session), true
}

func markBinding(userID uuid.UUID) secrets.Binding {
	return secrets.Binding{Scope: knownBrowserScope, Owner: userID.String(), Name: "mark"}
}
