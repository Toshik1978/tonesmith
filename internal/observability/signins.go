package observability

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

// SignInMethod is the method label of auth_sign_in_total: how someone tried to sign in.
type SignInMethod string

// SignInOutcome is the outcome label of auth_sign_in_total: how a sign-in attempt ended.
type SignInOutcome string

const (
	// SignInMethodPassword is a sign-in with an email and a password.
	SignInMethodPassword SignInMethod = "password"
	// SignInMethodCode is the second step of a password sign-in: a code of the authenticator app or a recovery code.
	SignInMethodCode SignInMethod = "code"
	// SignInMethodPasskey is a sign-in with a passkey.
	SignInMethodPasskey SignInMethod = "passkey"
	// SignInMethodOIDC is a sign-in, or an invite completed, through an OpenID Connect provider.
	SignInMethodOIDC SignInMethod = "oidc"
)

const (
	// SignInSucceeded is a sign-in that created a session.
	SignInSucceeded SignInOutcome = "success"
	// SignInCodeRequired is a sign-in with the right password that waits for a code, so it made no session.
	SignInCodeRequired SignInOutcome = "code_required"
	// SignInInvalidCredentials is a sign-in refused because the credentials were checked and not accepted.
	SignInInvalidCredentials SignInOutcome = "invalid_credentials" //nolint:gosec // A label value, not a credential.
	// SignInThrottled is a sign-in refused unchecked because of earlier failures.
	SignInThrottled SignInOutcome = "throttled"
	// SignInBusy is a sign-in that was not checked, because so many passwords were being checked that it got no turn
	// in time.
	SignInBusy SignInOutcome = "busy"
	// SignInRefused is a sign-in that was not looked at, because no sign-in was waiting for its code or because
	// password sign-in is off.
	SignInRefused SignInOutcome = "refused"
	// SignInFailed is a sign-in that the service could not complete, such as when the database failed.
	SignInFailed SignInOutcome = "error"
	// SignInProviderUnavailable is a sign-in whose identity provider could not be reached or used.
	SignInProviderUnavailable SignInOutcome = "provider_unavailable"
)

// signInOutcomes are the outcomes each sign-in method can have, whose series start at zero.
//
//nolint:gochecknoglobals // A read-only lookup table.
var signInOutcomes = map[SignInMethod][]SignInOutcome{
	SignInMethodPassword: {
		SignInSucceeded, SignInCodeRequired, SignInInvalidCredentials, SignInThrottled, SignInBusy, SignInRefused,
		SignInFailed,
	},
	SignInMethodCode: {SignInSucceeded, SignInInvalidCredentials, SignInThrottled, SignInRefused, SignInFailed},
	// A throttled one is a start that was refused.
	SignInMethodPasskey: {SignInSucceeded, SignInInvalidCredentials, SignInThrottled, SignInFailed},
	// A throttled one is a start that was refused.
	SignInMethodOIDC: {
		SignInSucceeded, SignInInvalidCredentials, SignInThrottled, SignInRefused, SignInProviderUnavailable,
		SignInFailed,
	},
}

// SignInMetrics counts sign-in attempts by method and outcome (auth_sign_in_total). Its labels are fixed values,
// never personal data such as the email that was tried. It is safe for concurrent use.
type SignInMetrics struct {
	total *prometheus.CounterVec
}

// NewSignInMetrics registers auth_sign_in_total on registry and returns its counter. Every outcome of every method
// starts at zero, so the series exist before the first attempt. It fails when registry already holds the metric.
func NewSignInMetrics(registry prometheus.Registerer) (*SignInMetrics, error) {
	total := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "auth_sign_in_total",
		Help: "Sign-in attempts, by method and outcome.",
	}, []string{labelMethod, "outcome"})

	if err := registry.Register(total); err != nil {
		return nil, fmt.Errorf("registering the sign-in metrics: %w", err)
	}

	for method, possible := range signInOutcomes {
		for _, outcome := range possible {
			total.WithLabelValues(string(method), string(outcome))
		}
	}

	return &SignInMetrics{total: total}, nil
}

// Count counts one sign-in attempt by method that ended with outcome.
func (m *SignInMetrics) Count(method SignInMethod, outcome SignInOutcome) {
	m.total.WithLabelValues(string(method), string(outcome)).Inc()
}
