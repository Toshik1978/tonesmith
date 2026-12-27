package httpapi_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/descope/virtualwebauthn"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the operations of passkeys and of the removal of the password: 001/FR-012, 001/FR-014,
// 001/FR-015, 001/FR-022, 001/FR-023, 001/FR-024, 001/FR-025, 001/FR-039, 001/FR-058.

const (
	passkeysPath     = "/api/v1/me/passkeys"
	passkeyStartPath = "/api/v1/me/passkeys/start"
	signInStartPath  = "/api/v1/auth/passkey/start"
	signInFinishPath = "/api/v1/auth/passkey/finish"
	optionsPath      = "/api/v1/auth/options"
	clientTextMarker = "Text-Of-The-Client-7d41"
	laptopName       = "Laptop"

	refusedSignInMessage   = "passkey sign-in refused"
	refusedAdditionMessage = "passkey addition refused"
)

// device is an authenticator with one credential, which answers at origin and for the host of the instance.
type device struct {
	rp         virtualwebauthn.RelyingParty
	credential virtualwebauthn.Credential
}

func newDevice() device {
	return device{
		rp:         virtualwebauthn.RelyingParty{ID: publicHost, Origin: publicOrigin},
		credential: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2),
	}
}

// create answers the options of an addition, as the browser's toJSON gives it.
func (d device) create(t *testing.T, options json.RawMessage) json.RawMessage {
	t.Helper()

	parsed, err := virtualwebauthn.ParseAttestationOptions(string(options))
	if err != nil {
		t.Fatalf("ParseAttestationOptions: %v", err)
	}

	return json.RawMessage(virtualwebauthn.CreateAttestationResponse(
		d.rp, virtualwebauthn.NewAuthenticator(), d.credential, *parsed,
	))
}

// get answers the options of a sign-in for the account userID.
func (d device) get(t *testing.T, options json.RawMessage, userID uuid.UUID) json.RawMessage {
	t.Helper()

	parsed, err := virtualwebauthn.ParseAssertionOptions(string(options))
	if err != nil {
		t.Fatalf("ParseAssertionOptions: %v", err)
	}

	return json.RawMessage(virtualwebauthn.CreateAssertionResponse(
		d.rp, virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{UserHandle: userID[:]}),
		d.credential, *parsed,
	))
}

type ceremony struct {
	ID      uuid.UUID       `json:"ceremony_id"`
	Options json.RawMessage `json:"options"`
}

// challenge returns the challenge of the ceremony, as the options of the browser hold it.
func (c ceremony) challenge(t *testing.T) string {
	t.Helper()

	var options struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(c.Options, &options); err != nil || options.Challenge == "" {
		t.Fatalf("options %s have no challenge: %v", c.Options, err)
	}

	return options.Challenge
}

type passkeyView struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// startCeremony posts to path and returns the ceremony of a 200 answer.
func startCeremony(t *testing.T, c *testutil.Contract, path string) ceremony {
	t.Helper()

	resp := c.JSON(http.MethodPost, path, nil)
	wantStatus(t, resp, http.StatusOK)

	var started ceremony
	decodeBody(t, resp, &started)

	return started
}

// addPasskey adds the passkey of d to the account of c and returns it.
func addPasskey(t *testing.T, c *testutil.Contract, d device, name string) passkeyView {
	t.Helper()

	started := startCeremony(t, c, passkeyStartPath)

	resp := finishAddition(c, started.ID, d.create(t, started.Options), name)
	wantStatus(t, resp, http.StatusCreated)

	var added passkeyView
	decodeBody(t, resp, &added)

	return added
}

func finishAddition(c *testutil.Contract, id uuid.UUID, credential any, name string) *http.Response {
	return c.JSON(http.MethodPost, passkeysPath,
		map[string]any{"ceremony_id": id, "credential": credential, "name": name})
}

func finishSignIn(c *testutil.Contract, id uuid.UUID, credential any) *http.Response {
	return c.JSON(http.MethodPost, signInFinishPath, map[string]any{"ceremony_id": id, "credential": credential})
}

// signInWithPasskey signs the browser of c in with d, a passkey of the account userID.
func signInWithPasskey(t *testing.T, c *testutil.Contract, d device, userID uuid.UUID) *http.Response {
	t.Helper()

	started := startCeremony(t, c, signInStartPath)

	return finishSignIn(c, started.ID, d.get(t, started.Options, userID))
}

func removePassword(c *testutil.Contract) *http.Response {
	return c.JSON(http.MethodDelete, passwordPath, nil)
}

func renamePasskey(c *testutil.Contract, id uuid.UUID, name string) *http.Response {
	return c.JSON(http.MethodPatch, passkeysPath+"/"+id.String(), map[string]string{"name": name})
}

func removePasskey(c *testutil.Contract, id uuid.UUID) *http.Response {
	return c.JSON(http.MethodDelete, passkeysPath+"/"+id.String(), nil)
}

// passkeySignIns returns how often auth_sign_in_total counted a passkey sign-in with outcome.
func passkeySignIns(t *testing.T, g prometheus.Gatherer, outcome string) float64 {
	t.Helper()

	families, err := g.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}

	for _, family := range families {
		if family.GetName() != "auth_sign_in_total" {
			continue
		}

		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}

			if labels["method"] == "passkey" && labels["outcome"] == outcome {
				return metric.GetCounter().GetValue()
			}
		}
	}

	t.Fatalf("no series auth_sign_in_total{method=%q,outcome=%q}", "passkey", outcome)

	return 0
}

// The passkeys are listed with their dates, a name can change, and a passkey can go while the password remains.
func TestPasskeysAreAddedRenamedAndRemoved(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	wantNoPasskeys(t, a.admin)

	if !securityOf(t, a.admin).PasskeysAvailable {
		t.Error("passkeys_available = false")
	}

	if getMe(t, a.admin).HasPasskey {
		t.Error("has_passkey without one = true")
	}

	added := addPasskey(t, a.admin, newDevice(), "  "+laptopName+" ")
	if added.Name != laptopName || added.LastUsedAt != nil || !added.CreatedAt.Equal(a.f.clock.Now()) {
		t.Errorf("added = %+v, want the trimmed name, now, and never used", added)
	}

	if !getMe(t, a.admin).HasPasskey {
		t.Error("has_passkey with one = false")
	}

	wantRenamed(t, a.admin, added.ID, "Phone")

	wantStatus(t, removePasskey(a.admin, added.ID), http.StatusNoContent)
	wantNoPasskeys(t, a.admin)
}

// wantRenamed renames the only passkey of c, id, to name.
func wantRenamed(t *testing.T, c *testutil.Contract, id uuid.UUID, name string) {
	t.Helper()

	resp := renamePasskey(c, id, name)
	wantStatus(t, resp, http.StatusOK)

	var renamed passkeyView
	decodeBody(t, resp, &renamed)

	got := securityOf(t, c).Passkeys
	if len(got) != 1 || got[0].ID != id || got[0].Name != name || renamed.Name != name {
		t.Errorf("passkeys after the rename = %+v, answer %+v, want the one, named %s", got, renamed, name)
	}
}

func wantNoPasskeys(t *testing.T, c *testutil.Contract) {
	t.Helper()

	if got := securityOf(t, c).Passkeys; got == nil || len(got) != 0 {
		t.Errorf("passkeys = %+v, want an empty list", got)
	}
}

func TestThePasskeyOperationsRefuse(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	d := newDevice()
	added := addPasskey(t, a.admin, d, laptopName)

	// The same device again is a passkey in use.
	again := startCeremony(t, a.admin, passkeyStartPath)
	wantProblem(t, finishAddition(a.admin, again.ID, d.create(t, again.Options), "Twin"),
		http.StatusConflict, "passkey_exists")

	// A blank name is no name.
	other := startCeremony(t, a.admin, passkeyStartPath)
	wantFields(t, wantProblem(t, finishAddition(a.admin, other.ID, newDevice().create(t, other.Options), "   "),
		http.StatusBadRequest, "invalid_request"), "name")
	wantFields(t, wantProblem(t, renamePasskey(a.admin, added.ID, "  "), http.StatusBadRequest, "invalid_request"),
		"name")

	wantProblem(t, renamePasskey(a.admin, uuid.New(), "X"), http.StatusNotFound, "not_found")
	wantProblem(t, removePasskey(a.admin, uuid.New()), http.StatusNotFound, "not_found")

	// A sign-in that ages while the device is asked adds nothing. The ceremony is still open then.
	a.f.clock.Advance(auth.ReconfirmationWindow - time.Minute)
	open := startCeremony(t, a.admin, passkeyStartPath)
	a.f.clock.Advance(2 * time.Minute)

	wantProblem(t, finishAddition(a.admin, open.ID, newDevice().create(t, open.Options), "Late"),
		http.StatusForbidden, "reconfirmation_required")
	wantProblem(t, a.admin.JSON(http.MethodPost, passkeyStartPath, nil),
		http.StatusForbidden, "reconfirmation_required")
	wantProblem(t, removePasskey(a.admin, added.ID), http.StatusForbidden, "reconfirmation_required")
	wantProblem(t, removePassword(a.admin), http.StatusForbidden, "reconfirmation_required")
}

// A refused addition says so without the cause, which is in the log with nothing that the client sent.
func TestARefusedAdditionIsLoggedWithItsCause(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	started := startCeremony(t, a.admin, passkeyStartPath)
	p := wantProblem(t, finishAddition(a.admin, started.ID, map[string]any{
		"id": clientTextMarker, "response": map[string]any{"clientDataJSON": clientTextMarker},
	}, "Broken"), http.StatusUnprocessableEntity, "passkey_refused")

	other := startCeremony(t, a.admin, passkeyStartPath)
	foreign := newDevice()
	foreign.rp.Origin = "https://" + clientTextMarker + ".example.com"
	wantProblem(t, finishAddition(a.admin, other.ID, foreign.create(t, other.Options), "Broken"),
		http.StatusUnprocessableEntity, "passkey_refused")

	wantRefusalsLogged(t, a.h, refusedAdditionMessage, 2, clientTextMarker, adminEmail,
		started.challenge(t), other.challenge(t), string(foreign.credential.ID))

	if strings.Contains(p.Detail, clientTextMarker) {
		t.Errorf("detail %q holds the text of the client", p.Detail)
	}
}

// The errors of the passkey library quote parts of an answer: neither the log nor the answer holds them, for an
// addition and for a sign-in.
func TestNothingThatAnAnswerHoldsReachesTheLog(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	d := newDevice()
	addPasskey(t, a.admin, d, laptopName)

	for _, spoil := range []func(testing.TB, json.RawMessage) json.RawMessage{
		testutil.WithBrokenCertificate, testutil.WithBrokenClientData,
	} {
		started := startCeremony(t, a.admin, passkeyStartPath)
		answer := spoil(t, newDevice().create(t, started.Options))
		wantProblem(t, finishAddition(a.admin, started.ID, answer, "Broken"),
			http.StatusUnprocessableEntity, "passkey_refused")
	}

	c := browser(t, a.h)
	started := startCeremony(t, c, signInStartPath)
	refusedAnswer(
		t,
		finishSignIn(c, started.ID, testutil.WithBrokenClientData(t, d.get(t, started.Options, a.adminID))),
	)

	wantRefusalsLogged(t, a.h, refusedAdditionMessage, 2, testutil.PasskeyAnswerMarker)
	wantRefusalsLogged(t, a.h, refusedSignInMessage, 1, testutil.PasskeyAnswerMarker)
}

// A sign-in that the service cannot start or finish is a failure of the service, and counted as one.
func TestAPasskeySignInThatFailsIsCounted(t *testing.T) {
	t.Parallel()

	for name, request := range map[string]func(t *testing.T, a *administration, c *testutil.Contract) *http.Response{
		"start": func(t *testing.T, a *administration, c *testutil.Contract) *http.Response {
			t.Helper()

			a.f.exec(t, "ALTER TABLE passkey_ceremonies RENAME TO hidden_passkey_ceremonies")

			return c.JSON(http.MethodPost, signInStartPath, nil)
		},
		"finish": func(t *testing.T, a *administration, c *testutil.Contract) *http.Response {
			t.Helper()

			started := startCeremony(t, c, signInStartPath)
			a.f.exec(t, "ALTER TABLE passkey_ceremonies RENAME TO hidden_passkey_ceremonies")

			return finishSignIn(c, started.ID, map[string]any{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a := newAdministration(t)

			wantProblem(t, request(t, a, browser(t, a.h)), http.StatusInternalServerError, "internal_error")

			want := map[string]float64{"error": 1}
			if got := signInsBy(t, a.h.metrics.Registry(), "passkey"); !maps.Equal(got, want) {
				t.Errorf("passkey sign-ins counted = %v, want %v", got, want)
			}
		})
	}
}

// wantRefusalsLogged checks that the log of h has want entries with message, each with a cause, and nowhere any of
// hidden.
func wantRefusalsLogged[T ~string | ~[]byte](t *testing.T, h harness, message string, want int, hidden ...T) {
	t.Helper()

	got := 0

	for _, entry := range h.logs.Entries() {
		if entry["msg"] != message {
			continue
		}

		got++

		if cause, ok := entry["error"].(string); !ok || !strings.Contains(cause, "is refused: ") {
			t.Errorf("entry %v has no cause", entry)
		}

		if id, ok := entry["correlation_id"].(string); !ok || id == "" {
			t.Errorf("entry %v has no correlation_id", entry)
		}
	}

	if got != want {
		t.Errorf("%d entries %q, want %d:\n%s", got, message, want, h.logs.String())
	}

	for _, secret := range hidden {
		if h.logs.Contains(string(secret)) {
			t.Errorf("the log holds %q:\n%s", secret, h.logs.String())
		}
	}
}

// A body with the answer of a device is small; a larger one is refused before it is read as an answer.
func TestABodyWithACredentialIsLimited(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	huge := map[string]any{"id": strings.Repeat("A", httpapi.MaxCredentialBodyBytes)}

	wantProblem(t, finishAddition(a.admin, uuid.New(), huge, laptopName),
		http.StatusRequestEntityTooLarge, "request_too_large")
	wantProblem(t, finishSignIn(browser(t, a.h), uuid.New(), huge),
		http.StatusRequestEntityTooLarge, "request_too_large")

	// A body whose length is not announced is cut off where the limit is.
	body, err := json.Marshal(map[string]any{"ceremony_id": uuid.New(), "credential": huge})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	req := sameOriginJSON(t, http.MethodPost, signInFinishPath, string(body))
	req.ContentLength = -1
	decodeProblem(t, a.h.serve(req), http.StatusRequestEntityTooLarge, "request_too_large")
}

// Neither the only passkey of a user without a password nor the only password can be removed.
func TestAPasskeyThatIsTheLastWayInIsKept(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	wantProblem(t, removePassword(a.admin), http.StatusConflict, "last_sign_in_method")

	added := addPasskey(t, a.admin, newDevice(), laptopName)
	wantStatus(t, removePassword(a.admin), http.StatusNoContent)

	if got := getMe(t, a.admin); got.HasPassword || !got.HasPasskey || !got.CanSignInAgain {
		t.Errorf("me = %+v, want no password, a passkey, a way back", got)
	}

	wantProblem(t, removePasskey(a.admin, added.ID), http.StatusConflict, "last_sign_in_method")

	// Without a password there is nothing to remove, and nothing to refuse.
	wantStatus(t, removePassword(a.admin), http.StatusNoContent)
}

// What the page is told about the removal of the password and about signing in again follows the one rule of what a
// way to sign in is.
func TestTheWaysToSignInThatThePageIsTold(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	if securityOf(t, a.admin).PasswordRemovable {
		t.Error("password_removable with only a password = true, want false")
	}

	a.f.setPasswordSignIn(t, false)

	if getMe(t, a.admin).CanSignInAgain {
		t.Error("can_sign_in_again with a password while password sign-in is off = true")
	}

	addPasskey(t, a.admin, newDevice(), laptopName)

	if !securityOf(t, a.admin).PasswordRemovable {
		t.Error("password_removable with a passkey = false, want true")
	}

	if !getMe(t, a.admin).CanSignInAgain {
		t.Error("can_sign_in_again with a passkey = false")
	}
}

// setPasswordSignIn turns password sign-in on or off.
func (f *accountsFixture) setPasswordSignIn(t *testing.T, on bool) {
	t.Helper()

	f.exec(t, `INSERT INTO settings (scope, key, value, updated_at) VALUES ('instance', $1, to_jsonb($2::boolean), $3)`,
		settings.PasswordSignInKey, on, f.clock.Now())
}

// No email address is asked for, the session is the passkey's user's, and the sign-in is counted.
func TestAPasskeySignsItsUserIn(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	d := newDevice()
	added := addPasskey(t, a.admin, d, laptopName)
	wantStatus(t, signOut(a.admin), http.StatusNoContent)

	a.f.clock.Advance(time.Hour)

	resp := signInWithPasskey(t, a.admin, d, a.adminID)
	wantStatus(t, resp, http.StatusNoContent)
	wantSessionCookie(t, resp, a.f.clock.Now().Add(absoluteTimeout))

	if got := getMe(t, a.admin); got.Email != adminEmail {
		t.Errorf("signed in as %q, want %q", got.Email, adminEmail)
	}

	if got := securityOf(t, a.admin).Passkeys; len(got) != 1 || got[0].ID != added.ID || got[0].LastUsedAt == nil {
		t.Errorf("passkeys after the sign-in = %+v, want the passkey, used", got)
	}

	if got := passkeySignIns(t, a.h.metrics.Registry(), "success"); got != 1 {
		t.Errorf("passkey sign-ins counted = %v, want 1", got)
	}
}

// As with a password, a browser that is signed in gets the new session in place of its own, unless its page was loaded
// for somebody else.
func TestAPasskeySignInOfASignedInBrowserReplacesItsSession(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, memberID := a.join(t, memberEmail)
	d := newDevice()
	addPasskey(t, member, d, laptopName)

	started := startCeremony(t, a.admin, signInStartPath)
	answer := d.get(t, started.Options, memberID)

	for path, body := range map[string]any{
		signInStartPath:  nil,
		signInFinishPath: map[string]any{"ceremony_id": started.ID, "credential": answer},
	} {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}

		if body == nil {
			encoded = nil
		}

		req := a.admin.NewRequest(http.MethodPost, path, strings.NewReader(string(encoded)))
		req.Header.Set("Content-Type", "application/json")
		//nolint:canonicalheader // The contract's spelling; header names ignore case.
		req.Header.Set("ToneSmith-Expected-User", memberID.String())
		wantProblem(t, a.admin.Do(req), http.StatusConflict, "other_user_signed_in")
	}

	wantStatus(t, finishSignIn(a.admin, started.ID, answer), http.StatusNoContent)

	if got := getMe(t, a.admin); got.Email != memberEmail {
		t.Errorf("signed in as %q, want %q", got.Email, memberEmail)
	}

	if n := a.f.count(t, "SELECT count(*) FROM sessions WHERE user_id <> $1", memberID); n != 0 {
		t.Errorf("%d sessions of the user who was signed in before, want none", n)
	}
}

// refusedAnswer checks that resp is the 401 passkey_refused problem and returns it without its correlation ID.
func refusedAnswer(t *testing.T, resp *http.Response) problem {
	t.Helper()

	p := wantProblem(t, resp, http.StatusUnauthorized, "passkey_refused")
	p.CorrelationID = ""

	return p
}

// Whatever is wrong, the answer is the same. The cause is in the log, without anything that the client sent.
func TestEveryRefusedPasskeySignInGetsTheSameAnswerAndItsCauseIsLogged(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	d := newDevice()
	addPasskey(t, a.admin, d, laptopName)

	c := browser(t, a.h)
	first := startCeremony(t, c, signInStartPath)
	second := startCeremony(t, c, signInStartPath)
	third := startCeremony(t, c, signInStartPath)
	foreign := d
	foreign.rp.Origin = "https://" + clientTextMarker + ".example.com"

	refused := []*http.Response{
		finishSignIn(c, uuid.New(), d.get(t, first.Options, a.adminID)),
		finishSignIn(c, first.ID, newDevice().get(t, first.Options, a.adminID)),
		finishSignIn(c, second.ID, foreign.get(t, second.Options, a.adminID)),
		finishSignIn(c, third.ID, map[string]any{
			"id": clientTextMarker, "response": map[string]any{"clientDataJSON": clientTextMarker},
		}),
	}

	want := refusedAnswer(t, refused[0])
	for _, resp := range refused[1:] {
		if got := refusedAnswer(t, resp); got.Title != want.Title || got.Detail != want.Detail {
			t.Errorf("answers differ: %+v and %+v", got, want)
		}
	}

	wantRefusalsLogged(t, a.h, refusedSignInMessage, len(refused), clientTextMarker, adminEmail,
		first.challenge(t), second.challenge(t), third.challenge(t), string(d.credential.ID))

	if got := passkeySignIns(t, a.h.metrics.Registry(), "invalid_credentials"); got != float64(len(refused)) {
		t.Errorf("refused passkey sign-ins counted = %v, want %d", got, len(refused))
	}
}

// The start is limited by the address of the client.
func TestThePasskeySignInIsThrottledPerSource(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	c := browser(t, a.h)

	for range 100 {
		startCeremony(t, c, signInStartPath)
	}

	resp := c.JSON(http.MethodPost, signInStartPath, nil)
	wantProblem(t, resp, http.StatusTooManyRequests, "throttled")

	if got := resp.Header.Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want 60", got)
	}

	if got := passkeySignIns(t, a.h.metrics.Registry(), "throttled"); got != 1 {
		t.Errorf("throttled passkey sign-ins counted = %v, want 1", got)
	}
}

func signInOptions(t *testing.T, h harness) (passkeys bool) {
	t.Helper()

	resp := browser(t, h).Get(optionsPath)
	wantStatus(t, resp, http.StatusOK)

	var options struct {
		Passkeys bool `json:"passkeys"`
	}
	decodeBody(t, resp, &options)

	return options.Passkeys
}

func TestThereAreNoPasskeysAtAHostWithoutADomainName(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	if !signInOptions(t, a.h) {
		t.Error("the sign-in options of an instance with a domain name say it has no passkeys")
	}

	h := a.f.harnessWith(t, func(opts *httpapi.Options) {
		opts.Passkeys = a.f.passkeys(t, "https://192.0.2.1")
	}, adminEmail)
	admin := browser(t, h)
	wantStatus(t, signIn(admin, adminEmail, goodPassword), http.StatusNoContent)

	if got := securityOf(t, admin); got.PasskeysAvailable || len(got.Passkeys) != 0 {
		t.Errorf("security = %+v, want no passkeys and none possible", got)
	}

	if signInOptions(t, h) {
		t.Error("the sign-in options say the instance has passkeys")
	}

	wantProblem(t, admin.JSON(http.MethodPost, passkeyStartPath, nil), http.StatusConflict, "passkeys_unavailable")
	wantProblem(t, finishAddition(admin, uuid.New(), map[string]any{}, laptopName),
		http.StatusConflict, "passkeys_unavailable")

	anonymous := browser(t, h)
	wantProblem(t, anonymous.JSON(http.MethodPost, signInStartPath, nil), http.StatusConflict, "passkeys_unavailable")
	wantProblem(t, finishSignIn(anonymous, uuid.New(), map[string]any{}),
		http.StatusConflict, "passkeys_unavailable")
}

func TestAUserHasAtMostTwentyPasskeys(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	for range 20 {
		addPasskey(t, a.admin, newDevice(), laptopName)
	}

	wantProblem(t, a.admin.JSON(http.MethodPost, passkeyStartPath, nil), http.StatusConflict, "limit_reached")
}

// Another user neither sees nor changes a passkey, and a foreign ID is as unknown as any.
func TestPasskeysBelongToTheirOwner(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, _ := a.join(t, memberEmail)
	added := addPasskey(t, a.admin, newDevice(), laptopName)

	if got := securityOf(t, member).Passkeys; len(got) != 0 {
		t.Errorf("the member's passkeys = %+v, want none", got)
	}

	if getMe(t, member).HasPasskey {
		t.Error("the member has_passkey = true")
	}

	wantProblem(t, renamePasskey(member, added.ID, "Taken"), http.StatusNotFound, "not_found")
	wantProblem(t, removePasskey(member, added.ID), http.StatusNotFound, "not_found")

	if got := securityOf(t, a.admin).Passkeys; len(got) != 1 || got[0].Name != laptopName {
		t.Errorf("the administrator's passkeys = %+v, want the one, unchanged", got)
	}
}
