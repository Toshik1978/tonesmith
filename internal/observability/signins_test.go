package observability_test

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Toshik1978/tonesmith/internal/observability"
)

// signInSeries returns the auth_sign_in_total values of registry by "method/outcome".
func signInSeries(t *testing.T, registry *prometheus.Registry) map[string]float64 {
	t.Helper()

	series := map[string]float64{}

	for _, metric := range family(t, registry, "auth_sign_in_total").GetMetric() {
		labels := map[string]string{}
		for _, label := range metric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}

		series[labels["method"]+"/"+labels["outcome"]] = metric.GetCounter().GetValue()
	}

	return series
}

// The sign-ins are counted by method and outcome, without a label that names a person (001/FR-058).
func TestSignInMetricsCountSignInsByMethodAndOutcome(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()

	signIns, err := observability.NewSignInMetrics(registry)
	if err != nil {
		t.Fatalf("NewSignInMetrics: %v", err)
	}

	signIns.Count(observability.SignInMethodPassword, observability.SignInThrottled)
	signIns.Count(observability.SignInMethodPassword, observability.SignInThrottled)
	signIns.Count(observability.SignInMethodPassword, observability.SignInSucceeded)
	signIns.Count(observability.SignInMethodPassword, observability.SignInCodeRequired)
	signIns.Count(observability.SignInMethodCode, observability.SignInInvalidCredentials)
	signIns.Count(observability.SignInMethodPasskey, observability.SignInSucceeded)

	// Every outcome is exported from the start, so a rate over it never starts from a missing series.
	want := map[string]float64{
		"password/success":             1,
		"password/invalid_credentials": 0,
		"password/throttled":           2,
		"password/busy":                0,
		"password/error":               0,
		"password/code_required":       1,
		"password/refused":             0,
		"code/success":                 0,
		"code/invalid_credentials":     1,
		"code/throttled":               0,
		"code/error":                   0,
		"code/refused":                 0,
		"passkey/success":              1,
		"passkey/invalid_credentials":  0,
		"passkey/throttled":            0,
		"passkey/error":                0,
		"oidc/success":                 0,
		"oidc/invalid_credentials":     0,
		"oidc/throttled":               0,
		"oidc/refused":                 0,
		"oidc/provider_unavailable":    0,
		"oidc/error":                   0,
	}

	got := signInSeries(t, registry)
	if len(got) != len(want) {
		t.Fatalf("series = %v, want %v", got, want)
	}

	for key, value := range want {
		if got[key] != value {
			t.Errorf("auth_sign_in_total{%s} = %v, want %v", key, got[key], value)
		}
	}
}

func TestSignInMetricsCanBeRegisteredOncePerRegistry(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()

	if _, err := observability.NewSignInMetrics(registry); err != nil {
		t.Fatalf("NewSignInMetrics: %v", err)
	}

	if _, err := observability.NewSignInMetrics(registry); err == nil {
		t.Error("NewSignInMetrics registered the counter twice on one registry")
	}
}
