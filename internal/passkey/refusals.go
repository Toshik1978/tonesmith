package passkey

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"
)

// Why the answer of a device is refused, as far as it is told in the log. The texts of the library's errors are not
// passed on: they quote parts of the answer, which whoever sends it chooses.
const (
	causeUnreadable  = "the answer cannot be read"
	causeChallenge   = "the answer is to another challenge"
	causeOrigin      = "the answer was made on a page of another origin"
	causeHost        = "the answer was made for another host name"
	causeNotVerified = "the device did not verify the person"
	causeUnverified  = "the answer does not verify"
)

// refused returns the error that matches [ErrRefused] with cause, one of the service's own texts.
func refused(cause string) error {
	return fmt.Errorf("%w: %s", ErrRefused, cause)
}

// mismatch returns why the library refused an answer to challenge that holds client and authData: the first of the
// things an operator can act on that does not hold, or else only that it does not verify.
func (p *Passkeys) mismatch(
	challenge string,
	client protocol.CollectedClientData,
	authData protocol.AuthenticatorData,
) string {
	host := sha256.Sum256([]byte(p.webAuthn.Config.RPID))
	sameOrigin := func(origin string) bool { return strings.EqualFold(origin, client.Origin) }

	switch {
	case client.Challenge != challenge:
		return causeChallenge
	case !slices.ContainsFunc(p.webAuthn.Config.RPOrigins, sameOrigin):
		return causeOrigin
	case !slices.Equal(authData.RPIDHash, host[:]):
		return causeHost
	case !authData.Flags.UserVerified():
		return causeNotVerified
	default:
		return causeUnverified
	}
}
