package testutil

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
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
