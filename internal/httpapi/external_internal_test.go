package httpapi

import (
	"regexp"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// Whatever is about the built-in login is refused while another login replaces it: an operation that is added under one
// of these paths must be refused as well, and no other operation may be.
func TestBuiltInSignInHoldsEveryOperationOfTheBuiltInLogin(t *testing.T) {
	t.Parallel()

	builtIn := regexp.MustCompile(`^(/api/v1/auth/|/auth/|/api/v1/links/|` +
		`/api/v1/me/(password|passkeys|security|authenticator|sessions|identities)(/|$)|` +
		`/api/v1/admin/(invites|identity-providers|password-sign-in|` +
		`users/\{id\}/(reset-link|sessions|authenticator))(/|$))`)

	known := map[string]bool{}

	for _, operation := range testutil.ContractOperations(t) {
		name := generatedName(operation.ID)
		known[name] = true

		if want := builtIn.MatchString(operation.Path); builtInSignIn[name] != want {
			t.Errorf("%s (%s %s): refused with an external login = %t, want %t",
				name, operation.Method, operation.Path, builtInSignIn[name], want)
		}
	}

	for name := range builtInSignIn {
		if !known[name] {
			t.Errorf("builtInSignIn holds %s, which is no operation of api/openapi.yaml", name)
		}
	}
}
