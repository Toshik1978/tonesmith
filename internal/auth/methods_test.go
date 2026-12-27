package auth_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The tests in this file and in removepassword_test.go prove that a user can remove their password while another way
// to sign in remains (001/FR-024), and never their last one (001/FR-025).

// withPasskey gives userID a passkey and returns its ID.
func (f *signInFixture) withPasskey(t *testing.T, userID uuid.UUID) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	f.exec(t, `INSERT INTO passkeys (id, user_id, credential_id, credential, name, created_at)
		VALUES ($1, $2, $3, '{}', 'Laptop', $4)`, id, userID, id[:], attemptedAt())

	return id
}

// withIdentity links userID to a provider of its own, enabled or not.
func (f *signInFixture) withIdentity(t *testing.T, userID uuid.UUID, enabled bool) {
	t.Helper()

	provider := uuid.NewV7()
	issuer := "https://" + provider.String() + ".example.com"

	f.exec(
		t,
		`INSERT INTO identity_providers (id, slug, display_name, issuer, client_id, enabled, created_at, updated_at)
		VALUES ($1, $2, 'Corp ID', $3, 'tonesmith', $4, $5, $5)`,
		provider,
		provider.String(),
		issuer,
		enabled,
		attemptedAt(),
	)
	f.exec(t, `INSERT INTO external_identities (id, user_id, provider_id, issuer, subject, linked_at)
		VALUES ($1, $2, $3, $4, 'subject', $5)`, uuid.NewV7(), userID, provider, issuer, attemptedAt())
}

func TestAUserCanSignInWithAPasswordAPasskeyOrAnIdentityAtAnEnabledProvider(t *testing.T) {
	t.Parallel()

	f := newSignInFixture(t)
	user := func(name, password string) uuid.UUID {
		return f.createUser(t, name+"@example.com", password, f.hasher)
	}

	nothing := user("nothing", "")
	password := user("password", adaPassword)
	passkey := user("passkey", "")
	f.withPasskey(t, passkey)

	identity := user("identity", "")
	f.withIdentity(t, identity, true)

	disabledProvider := user("disabled-provider", "")
	f.withIdentity(t, disabledProvider, false)

	tests := []struct {
		name           string
		user           uuid.UUID
		passwordsCount bool
		want           bool
	}{
		{"nothing, though others have their ways", nothing, true, false},
		{"a password while password sign-in is on", password, true, true},
		{"a password while password sign-in is off", password, false, false},
		{"a passkey while password sign-in is on", passkey, true, true},
		{"a passkey while password sign-in is off", passkey, false, true},
		{"an identity at an enabled provider", identity, false, true},
		{"an identity at a disabled provider", disabledProvider, true, false},
	}

	for _, tt := range tests {
		got, err := auth.CanSignIn(context.Background(), dbq.New(f.pool), tt.user, tt.passwordsCount)
		if err != nil || got != tt.want {
			t.Errorf("CanSignIn with %s = %t, %v; want %t", tt.name, got, err, tt.want)
		}
	}
}
