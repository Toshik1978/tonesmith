package auth_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// passwordChecks is how many passwords a hasher of these tests may work on at once.
const passwordChecks = 4

// fastParams keeps the unit tests quick; the production parameters are exercised once, in
// TestDefaultParamsHashAndVerify.
func fastParams() auth.HashParams {
	return auth.HashParams{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}
}

func TestDefaultParamsMatchResearch(t *testing.T) {
	t.Parallel()

	want := auth.HashParams{Memory: 64 * 1024, Iterations: 3, Parallelism: 2, SaltLength: 16, KeyLength: 32}
	if got := auth.DefaultHashParams(); got != want {
		t.Errorf("DefaultHashParams() = %+v, want %+v", got, want)
	}
}

func TestDefaultParamsHashAndVerify(t *testing.T) {
	t.Parallel()

	hasher := auth.NewHasher(clock.RealRandom{}, auth.DefaultHashParams(), passwordChecks)

	encoded, err := hasher.Hash(t.Context(), "correct horse battery staple")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Errorf("encoded = %q, want the argon2id PHC prefix with the production parameters", encoded)
	}

	ok, err := hasher.Verify(t.Context(), "correct horse battery staple", encoded)
	if err != nil || !ok {
		t.Errorf("Verify(right password) = %v, %v; want true, nil", ok, err)
	}

	rehash, err := hasher.NeedsRehash(encoded)
	if err != nil || rehash {
		t.Errorf("NeedsRehash(fresh hash) = %v, %v; want false, nil", rehash, err)
	}
}

func TestHashIsDeterministicPHCWithInjectedRandom(t *testing.T) {
	t.Parallel()

	encoded, err := auth.NewHasher(clock.NewFakeRandom(), fastParams(), passwordChecks).
		Hash(t.Context(), "a long enough password")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	// The fake random source yields bytes 0..15 for the salt: AAECAwQFBgcICQoLDA0ODw in unpadded base64.
	const prefix = "$argon2id$v=19$m=64,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$"
	if !strings.HasPrefix(encoded, prefix) {
		t.Fatalf("encoded = %q, want prefix %q", encoded, prefix)
	}

	key := strings.TrimPrefix(encoded, prefix)
	if len(key) != 43 || strings.ContainsAny(key, "=$") {
		t.Errorf("key part = %q, want 32 bytes as 43 unpadded base64 characters", key)
	}

	again, err := auth.NewHasher(clock.NewFakeRandom(), fastParams(), passwordChecks).
		Hash(t.Context(), "a long enough password")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	if again != encoded {
		t.Errorf("same salt and password gave %q then %q", encoded, again)
	}
}

func TestHashUsesFreshSaltEachTime(t *testing.T) {
	t.Parallel()

	hasher := auth.NewHasher(clock.NewFakeRandom(), fastParams(), passwordChecks)

	first, err := hasher.Hash(t.Context(), "a long enough password")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	second, err := hasher.Hash(t.Context(), "a long enough password")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	if first == second {
		t.Errorf("two hashes of the same password are identical: %q", first)
	}
}

func TestVerify(t *testing.T) {
	t.Parallel()

	hasher := auth.NewHasher(clock.NewFakeRandom(), fastParams(), passwordChecks)

	encoded, err := hasher.Hash(t.Context(), "a long enough password")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	for _, tc := range []struct {
		password string
		want     bool
	}{
		{"a long enough password", true},
		{"a long enough passworD", false},
		{"a long enough password ", false},
		{"", false},
	} {
		got, err := hasher.Verify(t.Context(), tc.password, encoded)
		if err != nil {
			t.Errorf("Verify(%q): %v", tc.password, err)
		}

		if got != tc.want {
			t.Errorf("Verify(%q) = %v, want %v", tc.password, got, tc.want)
		}
	}
}

func TestVerifyReferenceVector(t *testing.T) {
	t.Parallel()

	// From the test suite of the argon2 reference implementation (argon2id, version 0x13), so hashes written
	// here interoperate with other argon2id implementations. Verification uses the parameters stored in the
	// hash, not the hasher's own.
	const reference = "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$CTFhFdXPJO1aFaMaO6Mm5c8y7cJHAph8ArZWb2GRPPc"

	hasher := auth.NewHasher(clock.NewFakeRandom(), fastParams(), passwordChecks)

	ok, err := hasher.Verify(t.Context(), "password", reference)
	if err != nil || !ok {
		t.Errorf("Verify(reference) = %v, %v; want true, nil", ok, err)
	}

	ok, err = hasher.Verify(t.Context(), "passwort", reference)
	if err != nil || ok {
		t.Errorf("Verify(wrong password, reference) = %v, %v; want false, nil", ok, err)
	}
}

func TestVerifyAndNeedsRehashRejectMalformedHashes(t *testing.T) {
	t.Parallel()

	hasher := auth.NewHasher(clock.NewFakeRandom(), fastParams(), passwordChecks)

	for _, encoded := range []string{
		"",
		"plaintext",
		"$argon2i$v=19$m=64,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=16$m=64,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=0,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=1,p=0$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$t=1,m=64,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=x,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=1,p=1$not base64!$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=1,p=1$AAECAwQFBgcICQoLDA0ODw==$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$",
		"$argon2id$v=19$m=64,t=1,p=1$AAECAwQFBgcICQoLDA0ODw",
		"$argon2id$v=19$m=64,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8$extra",
		// Below the argon2 minimum of 8 KiB per lane.
		"$argon2id$v=19$m=15,t=1,p=2$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		// Over the bit width of the field.
		"$argon2id$v=19$m=64,t=1,p=256$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		// Over the cost and size ceilings: a stored hash must not make verification exhaust memory or time.
		"$argon2id$v=19$m=4294967295,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=1048577,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=4294967295,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=65,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=1024,t=1,p=17$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=1,p=1$" + strings.Repeat("A", 87) + "$AAECAwQFBgcICQoLDA0ODwABAgMEBQYHCAkKCwwNDg8",
		"$argon2id$v=19$m=64,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$" + strings.Repeat("A", 1367),
	} {
		ok, err := hasher.Verify(t.Context(), "a long enough password", encoded)
		if !errors.Is(err, auth.ErrMalformedHash) || ok {
			t.Errorf("Verify(%q) = %v, %v; want false, ErrMalformedHash", encoded, ok, err)
		}

		if _, err := hasher.NeedsRehash(encoded); !errors.Is(err, auth.ErrMalformedHash) {
			t.Errorf("NeedsRehash(%q) error = %v, want ErrMalformedHash", encoded, err)
		}
	}
}

func TestParserAcceptsHashesAtTheCeilings(t *testing.T) {
	t.Parallel()

	// 1 GiB, 64 passes, 16 lanes, a 64-byte salt and a 1024-byte key are the largest values a stored hash may
	// carry. NeedsRehash parses without running argon2, so this stays fast.
	ceiling := "$argon2id$v=19$m=1048576,t=64,p=16$" + strings.Repeat("A", 86) + "$" + strings.Repeat("A", 1366)

	rehash, err := auth.NewHasher(clock.NewFakeRandom(), fastParams(), passwordChecks).NeedsRehash(ceiling)
	if err != nil || !rehash {
		t.Errorf("NeedsRehash(hash at the ceilings) = %v, %v; want true, nil", rehash, err)
	}
}

func TestNeedsRehashWhenStoredParamsDiffer(t *testing.T) {
	t.Parallel()

	current := fastParams()

	encoded, err := auth.NewHasher(clock.NewFakeRandom(), current, passwordChecks).
		Hash(t.Context(), "a long enough password")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	for name, change := range map[string]func(*auth.HashParams){
		"memory":      func(p *auth.HashParams) { p.Memory *= 2 },
		"iterations":  func(p *auth.HashParams) { p.Iterations++ },
		"parallelism": func(p *auth.HashParams) { p.Parallelism++ },
		"salt length": func(p *auth.HashParams) { p.SaltLength = 32 },
		"key length":  func(p *auth.HashParams) { p.KeyLength = 64 },
	} {
		raised := current
		change(&raised)

		rehash, rehashErr := auth.NewHasher(clock.NewFakeRandom(), raised, passwordChecks).
			NeedsRehash(encoded)
		if rehashErr != nil || !rehash {
			t.Errorf("%s changed: NeedsRehash = %v, %v; want true, nil", name, rehash, rehashErr)
		}
	}

	rehash, err := auth.NewHasher(clock.NewFakeRandom(), current, passwordChecks).NeedsRehash(encoded)
	if err != nil || rehash {
		t.Errorf("same params: NeedsRehash = %v, %v; want false, nil", rehash, err)
	}
}

func TestHashReportsRandomFailure(t *testing.T) {
	t.Parallel()

	hasher := auth.NewHasher(testutil.FailingRandom{}, fastParams(), passwordChecks)
	if _, err := hasher.Hash(t.Context(), "a long enough password"); err == nil {
		t.Error("Hash with a failing random source succeeded, want an error")
	}
}

func TestPasswordPolicy(t *testing.T) {
	t.Parallel()

	policy, err := auth.NewPasswordPolicy()
	if err != nil {
		t.Fatalf("NewPasswordPolicy: %v", err)
	}

	for _, tc := range []struct {
		name     string
		password string
		want     error
	}{
		{"empty", "", auth.ErrPasswordTooShort},
		{"eleven characters", "abcdefghijk", auth.ErrPasswordTooShort},
		{"twelve characters", "a made-up pw", nil},
		// Twelve characters but 24 bytes: length counts characters, not bytes.
		{"twelve multibyte characters", strings.Repeat("ж", 12), nil},
		{"eleven multibyte characters", strings.Repeat("ж", 11), auth.ErrPasswordTooShort},
		{"256 characters", strings.Repeat("ж", 256), nil},
		{"257 characters", strings.Repeat("a", 257), auth.ErrPasswordTooLong},
		{"common password", "password1234", auth.ErrPasswordTooCommon},
		{"common password longer than the minimum", "qwertyuiop123", auth.ErrPasswordTooCommon},
		{"last common password of the list", "angelsangels", auth.ErrPasswordTooCommon},
		// The list is matched exactly; a changed letter case is a different password.
		{"common password in another case", "pAssword1234", nil},
		{"composition is not required", "all lowercase words here", nil},
	} {
		err := policy.Check(tc.password)
		if !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
			t.Errorf("%s: Check(%q) = %v, want %v", tc.name, tc.password, err, tc.want)
		}

		if tc.want != nil && !errors.Is(err, auth.ErrWeakPassword) {
			t.Errorf("%s: Check(%q) = %v, want it to match ErrWeakPassword", tc.name, tc.password, err)
		}
	}
}

func TestPasswordPolicyLoadsTheFullCommonList(t *testing.T) {
	t.Parallel()

	policy, err := auth.NewPasswordPolicy()
	if err != nil {
		t.Fatalf("NewPasswordPolicy: %v", err)
	}

	if got := auth.CommonPasswordCount(policy); got < 10_000 {
		t.Errorf("CommonPasswordCount = %d, want at least 10000", got)
	}
}
