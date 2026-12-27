package testutil

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/config"
)

const (
	plantedSecret = "planted-secret-value-0001"
	otherSecret   = "another-secret-value-0002"
)

// response builds a response with the given headers (name, value pairs) and body.
func response(body string, headers ...string) *http.Response {
	resp := &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)),
		Request: &http.Request{Method: http.MethodGet, URL: mustURL("/api/v1/me")},
	}

	for i := 0; i+1 < len(headers); i += 2 {
		resp.Header.Add(headers[i], headers[i+1])
	}

	return resp
}

func mustURL(path string) *url.URL {
	u, err := url.Parse(path)
	if err != nil {
		panic(err)
	}

	return u
}

func mustRegister(t *testing.T, audit *leakAudit, values ...string) {
	t.Helper()

	if err := audit.register("TestRegistering", values); err != nil {
		t.Fatalf("register: %v", err)
	}
}

func mustRecord(t *testing.T, audit *leakAudit, resp *http.Response) {
	t.Helper()

	if err := audit.recordResponse("TestRecording", resp); err != nil {
		t.Fatalf("recordResponse: %v", err)
	}
}

func requireLeaks(t *testing.T, audit *leakAudit, want int) []leak {
	t.Helper()

	leaks := audit.leaks()
	if len(leaks) != want {
		t.Fatalf("leaks = %+v, want %d", leaks, want)
	}

	return leaks
}

func TestLeakAuditFindsASecretInACapturedLog(t *testing.T) {
	t.Parallel()

	audit := newLeakAudit()
	audit.recordOutput(
		"the log captured by TestLogging",
		func() string { return `{"msg":"event","detail":"` + plantedSecret + `"}` + "\n" },
	)
	mustRegister(t, audit, plantedSecret)

	leaks := requireLeaks(t, audit, 1)
	if leaks[0].registeredBy != "TestRegistering" || !strings.Contains(leaks[0].where, "TestLogging") {
		t.Errorf("leak = %+v, want it to name the registering and the logging test", leaks[0])
	}
}

func TestLeakAuditFindsASecretInAResponse(t *testing.T) {
	t.Parallel()

	audit := newLeakAudit()
	mustRecord(t, audit, response(`{"detail":"`+plantedSecret+`"}`))
	mustRecord(t, audit, response("", "Set-Cookie", "debug="+plantedSecret))
	mustRegister(t, audit, plantedSecret)

	requireLeaks(t, audit, 2)
}

func TestLeakAuditIgnoresUnregisteredValues(t *testing.T) {
	t.Parallel()

	audit := newLeakAudit()
	audit.recordOutput("the log captured by TestLogging", func() string { return "nothing to see " + otherSecret })
	mustRecord(t, audit, response(otherSecret))
	mustRegister(t, audit, plantedSecret)

	requireLeaks(t, audit, 0)
}

// A value a response legitimately returns is allowed in that part of that response, and nowhere else.
func TestLeakAuditAllowsAReturnedSecretOnlyWhereItWasReturned(t *testing.T) {
	t.Parallel()

	audit := newLeakAudit()
	issuing := response(`{"url":"https://tonesmith.example.com/link#` + plantedSecret + `"}`)
	mustRecord(t, audit, issuing)

	if err := audit.registerReturned("TestRegistering", issuing, responseBody, []string{plantedSecret}); err != nil {
		t.Fatalf("registerReturned: %v", err)
	}

	requireLeaks(t, audit, 0)

	// Another response returning it in its body or in a redirect, and a log line, all leak it.
	mustRecord(t, audit, response(`{"url":"https://tonesmith.example.com/link#`+plantedSecret+`"}`))
	mustRecord(t, audit, response("", "Location", "https://tonesmith.example.com/link#"+plantedSecret))
	audit.recordOutput("the log captured by TestLogging", func() string { return plantedSecret })

	requireLeaks(t, audit, 3)
}

// sessionToken is long enough to audit, unlike the short values the contract skips.
const sessionToken = "session-token-issued-by-the-handler"

// echoingHandler sets the session cookie on the sample operation and answers the version operation with echo, a value
// it
// should never send back.
func echoingHandler(echo *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/sample" {
			http.SetCookie(w, &http.Cookie{
				Name: "__Host-tonesmith_session", Value: sessionToken, Path: "/", Secure: true, HttpOnly: true,
			})
			w.WriteHeader(http.StatusNoContent)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"version":"`+*echo+`","commit":"abc123","built_at":"2026-12-01T08:30:00Z"}`)
	})
}

// auditedContract serves handler on a contract whose responses go to a fresh audit, so a planted leak fails
// nothing but the assertions on that audit.
func auditedContract(t *testing.T, handler http.Handler) (*Contract, *leakAudit) {
	t.Helper()

	c := NewSampleContract(t, handler, WithOrigin("https://tonesmith.example.com"))
	c.audit = newLeakAudit()

	return c, c.audit
}

func TestContractAllowsAReceivedCookieOnlyInTheResponseThatSetIt(t *testing.T) {
	t.Parallel()

	echo := "1.2.3"
	c, audit := auditedContract(t, echoingHandler(&echo))

	c.JSON(http.MethodPost, "/api/v1/sample", map[string]string{"name": "Ada", "password": "pw"})
	c.Get("/api/v1/version")

	requireLeaks(t, audit, 0)

	echo = sessionToken
	c.Get("/api/v1/version")

	leaks := requireLeaks(t, audit, 1)
	if !strings.Contains(leaks[0].where, "body of the response to GET /api/v1/version") {
		t.Errorf("leak = %+v, want it in the body of the version response", leaks[0])
	}
}

func TestContractRegistersTheSecretsItSends(t *testing.T) {
	t.Parallel()

	const password = "correct horse battery staple"

	echo := password
	c, audit := auditedContract(t, echoingHandler(&echo))

	c.JSON(http.MethodPost, "/api/v1/sample", map[string]string{"name": "Ada", "password": password})
	c.Get("/api/v1/version")

	requireLeaks(t, audit, 1)
}

// A cookie that a test put in the jar is sent from there, under the host of the origin of the contract (WithOrigin), so
// it is a secret the contract sends.
func TestContractRegistersTheCookiesOfItsJar(t *testing.T) {
	t.Parallel()

	const planted = "jar-session-token-value-0003"

	echo := planted
	c, audit := auditedContract(t, echoingHandler(&echo))
	c.client.Jar.SetCookies(c.CookieURL(), []*http.Cookie{
		{Name: "__Host-tonesmith_session", Value: planted, Path: "/", Secure: true},
	})

	c.Get("/api/v1/version")

	requireLeaks(t, audit, 1)
}

func TestEncryptionKeyFormsAreTheRawKeyAndItsConfiguredBase64(t *testing.T) {
	t.Parallel()

	key := config.EncryptionKey{ID: "k1", Key: bytes.Repeat([]byte{7}, config.EncryptionKeyLength)}

	got := encryptionKeyForms([]config.EncryptionKey{key})
	want := []string{string(key.Key), base64.StdEncoding.EncodeToString(key.Key)}

	if !slices.Equal(got, want) {
		t.Errorf("forms = %q, want %q", got, want)
	}
}

// zipped returns a deflated ZIP archive holding one file with content.
func zipped(t *testing.T, content string) string {
	t.Helper()

	var archive bytes.Buffer

	w := zip.NewWriter(&archive)

	file, err := w.CreateHeader(&zip.FileHeader{Name: "settings.json", Method: zip.Deflate})
	if err == nil {
		_, err = io.WriteString(file, content)
	}

	if err == nil {
		err = w.Close()
	}

	if err != nil {
		t.Fatalf("building the archive: %v", err)
	}

	return archive.String()
}

// A compressed archive, such as the data export, hides a secret from a plain search of the body.
func TestLeakAuditLooksInsideZIPResponses(t *testing.T) {
	t.Parallel()

	audit := newLeakAudit()
	body := zipped(t, strings.Repeat(`{"ui.token":"`+plantedSecret+`"}`, 20))

	if strings.Contains(body, plantedSecret) {
		t.Fatal("the archive is not compressed, so it proves nothing")
	}

	mustRecord(t, audit, response(body, "Content-Type", "application/zip"))
	mustRegister(t, audit, plantedSecret)

	leaks := requireLeaks(t, audit, 1)
	if !strings.Contains(leaks[0].excerpt, `"ui.token":"<secret>"`) {
		t.Errorf("leak = %+v, want the excerpt from the archived file", leaks[0])
	}
}

func TestOutputCaptureIsAuditedWhenTheAuditChecks(t *testing.T) {
	t.Parallel()

	audit := newLeakAudit()
	stderr := newOutputCapture(audit, "TestRunning", "stderr")
	mustRegister(t, audit, plantedSecret)

	_, _ = io.WriteString(stderr, `{"msg":"failed","detail":"`+plantedSecret+`"}`)

	leaks := requireLeaks(t, audit, 1)
	if leaks[0].where != "the stderr captured by TestRunning" {
		t.Errorf("leak = %+v, want it in the stderr captured by TestRunning", leaks[0])
	}
}

// plantedContent is made-up content of a user.
const plantedContent = "Planted note of the leak audit 0003"

// responseTo builds a response to a GET of path with the body and headers (name, value pairs) of response.
func responseTo(path, body string, headers ...string) *http.Response {
	resp := response(body, headers...)
	resp.Request.URL = mustURL(path)

	return resp
}

func mustRegisterUserContent(t *testing.T, audit *leakAudit, values ...string) {
	t.Helper()

	if err := audit.registerUserContent("TestRegistering", values); err != nil {
		t.Fatalf("registerUserContent: %v", err)
	}
}

// A user's own content goes back to them in the answers about their own data, and nowhere
// else: not in a log, a header, an answer to an administrator, the metrics or any other answer.
func TestLeakAuditAllowsUserContentOnlyInTheBodiesOfTheOperationsOnTheUsersOwnData(t *testing.T) {
	t.Parallel()

	audit := newLeakAudit()
	mustRegisterUserContent(t, audit, plantedContent)

	for _, path := range []string{"/api/v1/me", "/api/v1/me/notes"} {
		mustRecord(t, audit, responseTo(path, `{"title":"`+plantedContent+`"}`))
	}

	requireLeaks(t, audit, 0)

	for _, resp := range []*http.Response{
		responseTo("/api/v1/menu", plantedContent),
		responseTo("/api/v1/admin/users", `[{"name":"`+plantedContent+`"}]`),
		responseTo("/metrics", `notes_total{title="`+plantedContent+`"} 1`),
		responseTo("/api/v1/me", "", "X-Debug", plantedContent),
	} {
		mustRecord(t, audit, resp)
	}

	audit.recordOutput("the log captured by TestLogging", func() string { return `{"title":"` + plantedContent + `"}` })

	leaks := requireLeaks(t, audit, 5)
	if !strings.Contains(leaks[4].excerpt, `"title":"<secret>"`) {
		t.Errorf("leak = %+v, want the excerpt of the log line", leaks[4])
	}
}

// Every cookie that carries a credential may carry it in the header that sets it, and nowhere else (001/SC-007).
func TestLeakAuditAllowsACredentialCookieOnlyInTheHeaderThatSetsIt(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"tonesmith_session", "tonesmith_sign_in", "tonesmith_oidc_flow", "tonesmith_oidc_invite", "tonesmith_browser",
	} {
		for _, prefix := range []string{"__Host-", ""} {
			audit := newLeakAudit()
			mustRecord(t, audit, response("", "Set-Cookie", prefix+name+"="+plantedSecret))

			requireLeaks(t, audit, 0)

			mustRecord(t, audit, response(`{"detail":"`+plantedSecret+`"}`))

			if leaks := audit.leaks(); len(leaks) != 1 {
				t.Errorf("%s%s echoed in a body: leaks = %+v, want 1", prefix, name, leaks)
			}
		}
	}
}

// secretsHandler shows each secret of a user once, from the operation that the sample document says returns it,
// and answers the version operation with echo, which it should never send back.
func secretsHandler(shown map[string]string, echo *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/sample/code" {
			w.WriteHeader(http.StatusNoContent)

			return
		}

		w.Header().Set("Content-Type", "application/json")

		if body, ok := shown[r.URL.Path]; ok {
			_, _ = io.WriteString(w, body)

			return
		}

		_, _ = io.WriteString(w, `{"version":"`+*echo+`","commit":"abc123","built_at":"2026-12-01T08:30:00Z"}`)
	})
}

func TestContractKnowsTheSecretsThatResponsesShowOnce(t *testing.T) {
	t.Parallel()

	const (
		linkToken = "link-token-shown-once-0004"
		key       = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
		qrCode    = "data:image/png;base64,made-up-picture-of-the-key"
		code      = "WXYZ-2345-ABCD-6723"
		otherCode = "recovery-code-0006"
	)

	shown := map[string]string{
		"/api/v1/sample/link":           `{"url":"https://tonesmith.example.com/link#` + linkToken + `"}`,
		"/api/v1/sample/authenticator":  `{"key":"` + key + `","qr_code":"` + qrCode + `"}`,
		"/api/v1/sample/recovery-codes": `{"codes":["` + code + `","` + otherCode + `"]}`,
	}

	echo := "1.2.3"
	c, audit := auditedContract(t, secretsHandler(shown, &echo))

	for path := range shown {
		c.JSON(http.MethodPost, path, nil)
	}

	requireLeaks(t, audit, 0)

	// A recovery code is also searched without its separators, the form it is hashed in.
	for _, secret := range []string{
		linkToken, key, qrCode, code, otherCode, "WXYZ2345ABCD6723", "recoverycode0006",
	} {
		echo = secret
		before := len(audit.leaks())
		c.Get("/api/v1/version")

		if got := len(audit.leaks()) - before; got != 1 {
			t.Errorf("echoing %q added %d leaks, want 1", secret, got)
		}
	}
}

// A code of the second step and the token of the external login are secrets that a request carries.
func TestContractRegistersTheCodesAndTheAccessTokenItSends(t *testing.T) {
	t.Parallel()

	const (
		code        = "recovery-code-0007"
		accessToken = "access-token-of-the-external-login-0008"
	)

	echo := code
	c, audit := auditedContract(t, secretsHandler(nil, &echo))

	c.JSON(http.MethodPost, "/api/v1/sample/code", map[string]string{"code": code})
	c.Get("/api/v1/version")

	requireLeaks(t, audit, 1)

	echo = accessToken
	req := c.NewRequest(http.MethodGet, "/api/v1/version", nil)
	req.Header.Set("Cf-Access-Jwt-Assertion", accessToken)
	c.Do(req)

	requireLeaks(t, audit, 2)
}

// redirectingHandler sends the start of a linked sign-in to location, accepts the other requests with no content and
// answers the version operation with echo, a value it should never send back.
func redirectingHandler(location, echo *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"version":"`+*echo+`","commit":"abc123","built_at":"2026-12-01T08:30:00Z"}`)
		case "/api/v1/sample/oidc/start":
			w.Header().Set("Location", *location)
			w.WriteHeader(http.StatusFound)
		case "/api/v1/sample/oidc/callback":
			w.Header().Set("Location", "/")
			w.WriteHeader(http.StatusFound)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
}

// requireEchoLeaks has the version operation send value back and checks how many leaks that adds.
func requireEchoLeaks(t *testing.T, c *Contract, audit *leakAudit, echo *string, value string, want int) {
	t.Helper()

	before := len(audit.leaks())
	*echo = value
	c.Get("/api/v1/version")

	if got := len(audit.leaks()) - before; got != want {
		t.Errorf("echoing %q added %d leaks, want %d", value, got, want)
	}
}

// A query is what a request log repeats most easily, so the parameters that carry a secret count as sent secrets, by
// their name; the ordinary ones do not (001/FR-057).
func TestContractRegistersTheSecretsOfAQuery(t *testing.T) {
	t.Parallel()

	const (
		state  = "state-of-the-flow-0009"
		code   = "authorization-code-0010"
		token  = "token-in-a-query-0011"
		cursor = "cursor-of-the-next-page-0012"
		reason = "provider_unavailable"
	)

	location, echo := "/", "1.2.3"
	c, audit := auditedContract(t, redirectingHandler(&location, &echo))

	c.Get("/api/v1/sample/oidc/callback?state=" + state + "&code=" + code)
	c.Get("/api/v1/sample/events?limit=50&cursor=" + cursor + "&access_token=" + token + "&error=" + reason)
	requireLeaks(t, audit, 0)

	for _, secret := range []string{state, code, token} {
		requireEchoLeaks(t, c, audit, &echo, secret, 1)
	}

	for _, ordinary := range []string{cursor, reason} {
		requireEchoLeaks(t, c, audit, &echo, ordinary, 0)
	}
}

// The start of a linked sign-in gives the provider the state of the flow in the address it redirects to, and the
// provider sends it back in a query.
func TestContractAllowsTheStateInTheRedirectToTheProvider(t *testing.T) {
	t.Parallel()

	const state = "state-of-the-flow-0013"

	location, echo := "https://id.example.com/authorize?state="+state, "1.2.3"
	c, audit := auditedContract(t, redirectingHandler(&location, &echo))

	c.Get("/api/v1/sample/oidc/start")
	c.Get("/api/v1/sample/oidc/callback?state=" + state)
	requireLeaks(t, audit, 0)

	requireEchoLeaks(t, c, audit, &echo, state, 1)

	// A start that cannot go to the provider redirects without a state.
	location = "/sign-in?error=provider_unavailable"
	c.Get("/api/v1/sample/oidc/start")
	requireLeaks(t, audit, 1)
}

// failureRecorder stands in for the test of a contract, to see the failures the contract reports.
type failureRecorder struct {
	testing.TB

	failures []string
}

func (r *failureRecorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

// A secret that the document says a response shows, and that the audit cannot search for, fails the test that
// received it: otherwise a link with its token in the query would end the search for that token.
func TestContractFailsOnADocumentedSecretItCannotAudit(t *testing.T) {
	t.Parallel()

	const (
		token = "link-token-in-the-query-0014"
		key   = "AAAAAAAABBBBBBBB"
		short = "c0de"
	)

	link := "/api/v1/sample/link"
	setup := "/api/v1/sample/authenticator"
	codes := "/api/v1/sample/recovery-codes"

	cases := map[string]struct{ path, body, secret string }{
		"a link with its token in the query": {
			link, `{"url":"https://tonesmith.example.com/link?token=` + token + `"}`, token,
		},
		"a link with a short token": {link, `{"url":"https://tonesmith.example.com/link#` + short + `"}`, short},
		"no key":                    {setup, `{"key":"","qr_code":"data:image/png;base64,made-up"}`, "made-up"},
		"no QR code":                {setup, `{"key":"` + key + `","qr_code":""}`, key},
		"no codes":                  {codes, `{"codes":[]}`, ""},
		"a short code":              {codes, `{"codes":["` + short + `"]}`, short},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			echo := "1.2.3"
			contract, _ := auditedContract(t, secretsHandler(map[string]string{c.path: c.body}, &echo))
			rec := &failureRecorder{TB: t}
			contract.tb = rec

			contract.JSON(http.MethodPost, c.path, nil)

			if len(rec.failures) != 1 {
				t.Fatalf("failures = %q, want 1", rec.failures)
			}

			if c.secret != "" && strings.Contains(rec.failures[0], c.secret) {
				t.Errorf("the failure prints the secret: %s", rec.failures[0])
			}
		})
	}
}
