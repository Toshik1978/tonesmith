package auth_test

import (
	"bytes"
	"errors"
	"net/netip"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// Whoever holds a session can have any number of marks, and all of them share one count. A mark of another account
// counts
// for nothing: the attempt is one on the account from anywhere.
func TestTheMarksOfOneSessionShareACount(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	ada := f.createUser(t, adaEmail, adaPassword, f.hasher)

	key := config.EncryptionKey{ID: "k1", Key: bytes.Repeat([]byte{7}, 32)}
	testutil.RegisterEncryptionKeys(t, key)

	keyring, err := secrets.NewKeyring([]config.EncryptionKey{key}, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	browsers := auth.NewKnownBrowsers(keyring)

	signIn, err := auth.NewPasswordSignIn(t.Context(), auth.PasswordSignInConfig{
		DB: store.NewDB(f.pool), Hasher: f.hasher, Sessions: f.sessions, Clock: f.clock,
		Throttle: auth.NewThrottle(store.NewDB(f.pool), f.clock, browsers),
	})
	if err != nil {
		t.Fatalf("NewPasswordSignIn: %v", err)
	}

	session := uuid.NewV7()

	for _, marked := range []uuid.UUID{ada, ada, ada, uuid.NewV7()} {
		mark, err := browsers.Mark(marked, session)
		if err != nil {
			t.Fatalf("Mark: %v", err)
		}

		_, err = signIn.SignIn(t.Context(), auth.SignInInput{
			Email: adaEmail, Password: wrongPassword,
			Client: auth.ClientInfo{IP: netip.MustParseAddr("192.0.2.7"), BrowserMark: mark},
		})
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("SignIn = %v, want auth.ErrInvalidCredentials", err)
		}
	}

	own, account := f.failures(t, "browser:"+session.String()), f.failures(t, auth.AccountBucket(adaEmail))
	if own != 3 || account != 1 {
		t.Errorf("failures of the browser and the account = %d and %d, want 3 and 1", own, account)
	}
}
