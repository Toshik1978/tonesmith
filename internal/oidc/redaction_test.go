package oidc_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

func TestTheTypesThatHoldSecretsDoNotPrintThem(t *testing.T) {
	t.Parallel()

	provider := oidc.Provider{
		Issuer: "https://issuer.example.com", ClientID: "made-up-client", ClientSecret: "made-up-client-secret",
	}
	request := oidc.AuthRequest{State: "made-up-state", Nonce: "made-up-nonce", PKCEVerifier: "made-up-verifier"}
	secrets := []string{provider.ClientSecret, request.State, request.Nonce, request.PKCEVerifier}

	type holder struct {
		Provider oidc.Provider     `json:"provider"`
		Request  *oidc.AuthRequest `json:"request"`
	}

	logs := testutil.NewLogCapture(t)
	logs.Logger().Info("made up", slog.Any("provider", provider), slog.Any("request", request),
		slog.Any("pointer", &provider), slog.Any("holder", holder{provider, &request}))

	encoded, err := json.Marshal(holder{provider, &request})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	formats := []string{"%v", "%+v", "%#v", "%s"}
	printed := make([]string, 0, 2+5*len(formats))
	printed = append(printed, logs.String(), string(encoded))

	for _, format := range formats {
		printed = append(printed,
			fmt.Sprintf(format, provider), fmt.Sprintf(format, &provider),
			fmt.Sprintf(format, request), fmt.Sprintf(format, &request),
			fmt.Sprintf(format, holder{Provider: provider}))
	}

	for _, text := range printed {
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Errorf("%q is printed in %s", secret, text)
			}
		}
	}

	// What is not secret stays readable.
	got := provider.String()
	if !strings.Contains(got, provider.Issuer) || !strings.Contains(got, provider.ClientID) {
		t.Errorf("provider prints as %q, want its issuer and client ID", got)
	}
}
