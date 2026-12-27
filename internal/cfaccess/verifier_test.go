package cfaccess_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/cfaccess"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeaccess"
)

const email = "user@example.com"

func now() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

type fixture struct {
	access   *fakeaccess.Access
	clock    *clock.FakeClock
	verifier *cfaccess.Verifier
}

func newFixture(t *testing.T) fixture {
	t.Helper()

	clk := clock.NewFakeClock(now())
	access := fakeaccess.New(t, clk)

	verifier, err := cfaccess.New(cfaccess.Config{
		Team: fakeaccess.Team, Audience: fakeaccess.Audience, Clock: clk, Logger: testutil.NewLogCapture(t).Logger(),
		Transport: access.Transport(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return fixture{access: access, clock: clk, verifier: verifier}
}

func (f fixture) want(t *testing.T, token string, want error) {
	t.Helper()

	if _, err := f.verifier.Verify(context.Background(), token); !errors.Is(err, want) {
		t.Errorf("Verify: error %v, want %v", err, want)
	}
}

func TestVerifyTellsWhoTheTokenIsOf(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	got, err := f.verifier.Verify(context.Background(), f.access.Token(email))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	if want := (cfaccess.Identity{Email: email, IssuedAt: now()}); got != want {
		t.Errorf("identity = %+v, want %+v", got, want)
	}
}

func TestVerifyRefusesATokenThatIsNotForUs(t *testing.T) {
	t.Parallel()

	set := func(name string, value any) func(map[string]any) {
		return func(claims map[string]any) { claims[name] = value }
	}

	tests := []struct {
		name string
		hook func(claims map[string]any)
	}{
		{"another application", set("aud", []string{"another"})},
		{"no audience", set("aud", nil)},
		{"another team", set("iss", "https://other-team.cloudflareaccess.com")},
		{"no issuer", set("iss", nil)},
		{"expired", set("exp", now().Add(-time.Second).Unix())},
		{"no expiry", set("exp", nil)},
		{"not valid yet", set("nbf", now().Add(time.Hour).Unix())},
		{"no time of issue", set("iat", nil)},
		{"the session of the whole team", set("type", "org")},
		{"no email", set("email", nil)},
		{"an empty email", set("email", "")},
		{"a service token", func(claims map[string]any) {
			claims["email"], claims["sub"], claims["common_name"] = nil, "", "e367826f93b8d71185e03fe518aff3b4.access"
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.want(t, f.access.Token(email, tc.hook), cfaccess.ErrInvalidToken)
		})
	}
}

// The error is logged, and what a token says is nothing for a log.
func TestVerifyKeepsTheClaimsOutOfItsErrors(t *testing.T) {
	t.Parallel()

	const claimed = "claimed-value"

	for _, claim := range []string{"aud", "iss", "iat", "exp", "type", "email"} {
		f := newFixture(t)

		_, err := f.verifier.Verify(context.Background(), f.access.Token(email, func(claims map[string]any) {
			claims["exp"] = now().Add(-time.Hour).Unix()
			claims[claim] = claimed
		}))
		if !errors.Is(err, cfaccess.ErrInvalidToken) || strings.Contains(err.Error(), claimed) ||
			strings.Contains(err.Error(), email) {
			t.Errorf("a token with another %s: error %v, want ErrInvalidToken without a claim", claim, err)
		}
	}
}

func TestVerifyRefusesATokenThatAccessDidNotSign(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	token := f.access.Token(email)
	header, rest, _ := strings.Cut(token, ".")
	payload, signature, _ := strings.Cut(rest, ".")

	unsigned := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","kid":"key-1"}`))
	symmetric := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","kid":"key-1"}`))
	forged := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"admin@example.com"}`))

	for name, token := range map[string]string{
		"empty":                 "",
		"no token":              "nonsense",
		"another key":           f.access.TokenOfUnknownKey(email),
		"no signature":          header + "." + payload + ".",
		"algorithm none":        unsigned + "." + payload + ".",
		"a symmetric algorithm": symmetric + "." + payload + "." + signature,
		"changed claims":        header + "." + forged + "." + signature,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f.want(t, token, cfaccess.ErrInvalidToken)
		})
	}
}

func TestVerifyKeepsTheKeysAndFindsNewOnes(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	f.want(t, f.access.Token(email), nil)
	f.want(t, f.access.Token(email), nil)

	if got := f.access.Fetches(); got != 1 {
		t.Errorf("the keys were fetched %d times for two tokens, want once", got)
	}

	f.clock.Advance(cfaccess.FetchPause)
	f.access.RotateKey()
	f.want(t, f.access.Token(email), nil)
}

// Anybody who reaches the service can send a token with a made-up key ID; that must not make the service send a
// request each time.
func TestVerifyAsksForAnUnknownKeyOnlyNowAndThen(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.want(t, f.access.Token(email), nil)

	other := fakeaccess.New(t, f.clock)
	other.RotateKey()
	unknown := other.Token(email)

	for range 5 {
		f.want(t, unknown, cfaccess.ErrInvalidToken)
	}

	if got := f.access.Fetches(); got != 1 {
		t.Errorf("%d fetches right after the first, want 1", got)
	}

	f.clock.Advance(cfaccess.FetchPause)
	f.want(t, unknown, cfaccess.ErrInvalidToken)
	f.want(t, unknown, cfaccess.ErrInvalidToken)

	if got := f.access.Fetches(); got != 2 {
		t.Errorf("%d fetches after the pause, want 2", got)
	}
}

func TestVerifyDropsAKeyThatAccessNoLongerPublishes(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	old := f.access.Token(email, func(claims map[string]any) { claims["exp"] = now().Add(72 * time.Hour).Unix() })
	f.want(t, old, nil)

	f.access.RotateKey()
	f.clock.Advance(cfaccess.KeysFreshFor)
	f.want(t, old, cfaccess.ErrInvalidToken)
}

func TestVerifyWorksOnWhileAccessDoesNotGiveItsKeys(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.want(t, f.access.Token(email), nil)
	f.access.AnswerKeysWith(http.StatusBadGateway)

	f.clock.Advance(cfaccess.KeysFreshFor)
	f.want(t, f.access.Token(email), nil)

	f.clock.Advance(cfaccess.KeysUsableFor)
	f.want(t, f.access.Token(email), cfaccess.ErrUnavailable)

	f.access.AnswerKeysWith(0)
	f.clock.Advance(cfaccess.FetchPause)
	f.want(t, f.access.Token(email), nil)
}

func TestVerifyWithoutAnyKeyIsUnavailable(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.access.AnswerKeysWith(http.StatusFound)
	f.want(t, f.access.Token(email), cfaccess.ErrUnavailable)
}

// The visitor whose request happens to fetch the keys may go away; the keys are for everybody.
func TestVerifyFetchesTheKeysForMoreThanOneRequest(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _ = f.verifier.Verify(ctx, f.access.Token(email))
	f.want(t, f.access.Token(email), nil)

	if got := f.access.Fetches(); got != 1 {
		t.Errorf("%d fetches, want 1", got)
	}
}

func TestNewNeedsItsDependencies(t *testing.T) {
	t.Parallel()

	if _, err := cfaccess.New(cfaccess.Config{Team: "a", Audience: "b"}); err == nil {
		t.Error("New without a clock and a logger succeeded")
	}
}
