package testutil

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/config"
)

// minSecretLength is the length below which a value cannot be audited: it would turn up by chance in unrelated
// text. Every password the policy accepts and every token the service issues is longer.
const minSecretLength = 8

// excerptContext is how much text the leak report shows on each side of a leaked value.
const excerptContext = 40

// outputPart is a part of a captured log or a recorded response. A secret is allowed in a part of one response
// that legitimately returns it (see allowance), and nowhere else.
type outputPart string

const (
	// responseBody is the body of a response, for example the one-time link URL of the response that issues it.
	responseBody outputPart = "body"
	// responseSetCookie is the Set-Cookie header of a response, for example the session cookie of a sign-in.
	responseSetCookie outputPart = "Set-Cookie header"
	// responseLocation is the Location header of a response.
	responseLocation outputPart = "Location header"
	// responseHeaders are the other headers of a response; no secret is ever allowed there.
	responseHeaders outputPart = "headers"
	// capturedOutput is the whole of a captured log or stream; a secret is allowed there only when the command
	// under test writes it there by design (see OutputCapture.AllowReturned).
	capturedOutput outputPart = "output"
)

// sharedAudit is the audit of the whole test binary: fixtures register the secrets they create into it, log
// captures and contracts record their output into it, and the package's TestMain checks it after the last test.
//
//nolint:gochecknoglobals // One audit per test binary is the point: it spans every test of the package.
var sharedAudit = newLeakAudit()

// RunWithLeakAudit runs the tests of a package and then audits everything they captured: if a registered secret
// appears in a captured log or a recorded response anywhere it was not legitimately returned, it reports each leak
// on standard error and fails the run. A package whose tests capture logs, record responses or register secrets
// runs them through it from TestMain:
//
//	func TestMain(m *testing.M) {
//		os.Exit(testutil.RunWithLeakAudit(m))
//	}
func RunWithLeakAudit(m *testing.M) int {
	sharedAudit.start()

	code := m.Run()

	leaks := sharedAudit.leaks()
	if len(leaks) == 0 {
		return code
	}

	writeLeakReport(os.Stderr, leaks)

	return cmp.Or(code, 1)
}

// RegisterSecret records values, such as passwords, tokens and secret settings a test creates, that must never
// appear in any captured log or recorded response of the package. Values shorter than eight bytes cannot be
// audited and fail the test.
func RegisterSecret(tb testing.TB, values ...string) {
	tb.Helper()

	if err := sharedAudit.requireRunning(); err != nil {
		tb.Fatalf("testutil: %v", err)
	}

	if err := sharedAudit.register(tb.Name(), values); err != nil {
		tb.Fatalf("testutil: %v", err)
	}
}

// RegisterEncryptionKeys registers the material of keys: each raw key and the base64 form ENCRYPTION_KEYS
// configures it in.
func RegisterEncryptionKeys(tb testing.TB, keys ...config.EncryptionKey) {
	tb.Helper()

	RegisterSecret(tb, encryptionKeyForms(keys)...)
}

// AllowReturned registers values that resp, a response recorded before, returns in its body by design, such as a
// one-time link that is shown once. They are allowed in that body and nowhere else; each must be in it.
func AllowReturned(tb testing.TB, resp *http.Response, values ...string) {
	tb.Helper()

	if err := sharedAudit.registerReturned(tb.Name(), resp, responseBody, values); err != nil {
		tb.Fatalf("testutil: %v", err)
	}
}

// RegisterUserContent records values of a user's own data, such as the title or the text of a note or the name of an
// uploaded file, that the API shows to the user alone. Each may appear in the body of a response to an operation on the
// user's own data (see ownDataPath), and nowhere else: not in a captured log or output stream, a header, a response of
// an administrator operation, the metrics or any other response. What nobody is shown is a secret: see
// [RegisterSecret], which wins over this. Values shorter than eight bytes cannot be audited and fail the test.
func RegisterUserContent(tb testing.TB, values ...string) {
	tb.Helper()

	if err := sharedAudit.requireRunning(); err != nil {
		tb.Fatalf("testutil: %v", err)
	}

	if err := sharedAudit.registerUserContent(tb.Name(), values); err != nil {
		tb.Fatalf("testutil: %v", err)
	}
}

// RecordResponse records resp, for example one a test took from an [net/http/httptest.ResponseRecorder], so that
// the audit checks it. Responses of a [Contract] are recorded already. The body stays readable.
func RecordResponse(tb testing.TB, resp *http.Response) {
	tb.Helper()

	if err := sharedAudit.requireRunning(); err != nil {
		tb.Fatalf("testutil: %v", err)
	}

	if err := sharedAudit.recordResponse(tb.Name(), resp); err != nil {
		tb.Fatalf("testutil: %v", err)
	}
}

// Send sends req with a plain HTTP client, as a browser or a script would, and records the response with the leak
// audit, so a test that talks to a real listener instead of a [Contract] is audited all the same. It follows
// redirects like [http.DefaultClient]. The returned response's body is read in full and stays readable; the caller
// need not close it.
func Send(tb testing.TB, req *http.Request) *http.Response {
	tb.Helper()

	if err := sharedAudit.requireRunning(); err != nil {
		tb.Fatalf("testutil: %v", err)
	}

	resp, err := send(sharedAudit, tb.Name(), &http.Client{}, req)
	if err != nil {
		tb.Fatalf("testutil: %v", err)
	}

	return resp
}

// send sends req with client and records the response with audit for test.
func send(audit *leakAudit, test string, client *http.Client, req *http.Request) (*http.Response, error) {
	resp, err := client.Do(req) //nolint:gosec // The tests choose the URL.
	if err != nil {
		return nil, fmt.Errorf("sending %s %s: %w", req.Method, req.URL, err)
	}

	if err := audit.recordResponse(test, resp); err != nil {
		return nil, err
	}

	return resp, nil
}

// leakAudit holds the secrets registered so far and every output that may leak them.
type leakAudit struct {
	mu        sync.Mutex
	running   bool
	secrets   map[string]*auditedSecret
	outputs   []*auditedOutput
	responses map[*http.Response]*auditedOutput
}

// auditedSecret is a registered value with the places where it was legitimately returned.
type auditedSecret struct {
	registeredBy string
	allowed      map[allowance]bool
	// shownIn reports whether the body of a response to a request for path may carry the value, as the content of a
	// user (see [RegisterUserContent]). It is nil for a secret, which no response may carry unless it was allowed to.
	shownIn func(path string) bool
}

// allowedIn reports whether the secret may appear in part of output: where it was returned, or, for the content of a
// user, in the body of a response that shows it to them.
func (s *auditedSecret) allowedIn(output *auditedOutput, part outputPart) bool {
	return s.allowed[allowance{output: output, part: part}] ||
		s.shownIn != nil && part == responseBody && s.shownIn(output.path)
}

// allowance is one part of one recorded output in which a secret may appear.
type allowance struct {
	output *auditedOutput
	part   outputPart
}

// auditedOutput is a captured log or a recorded response, read part by part when the audit checks it.
type auditedOutput struct {
	name  string
	parts func() map[outputPart]string
	// path is that of the request that a response answers, empty for any other output.
	path string
}

// leak is one registered secret found in one part of one output.
type leak struct {
	registeredBy string
	where        string
	excerpt      string
}

func newLeakAudit() *leakAudit {
	return &leakAudit{
		secrets:   make(map[string]*auditedSecret),
		responses: make(map[*http.Response]*auditedOutput),
	}
}

// start makes the audit accept registrations and recordings.
func (a *leakAudit) start() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.running = true
}

// requireRunning fails unless the package's TestMain runs the audit, so that no package captures output or
// registers secrets that nothing ever checks.
func (a *leakAudit) requireRunning() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.running {
		return errors.New("the leak audit is not running: the package's TestMain must call testutil.RunWithLeakAudit")
	}

	return nil
}

// register records values as secrets that registeredBy, a test name, created.
func (a *leakAudit) register(registeredBy string, values []string) error {
	if err := checkAuditable(values); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	for _, value := range values {
		a.secret(registeredBy, value).shownIn = nil
	}

	return nil
}

// registerUserContent records values as the content of a user that registeredBy, a test name, created: each may
// appear in the body of a response about the user's own data, and nowhere else. A value that is a secret as well stays
// a secret.
func (a *leakAudit) registerUserContent(registeredBy string, values []string) error {
	return a.registerContent(registeredBy, ownDataPath, values)
}

// registerContent records values as content that only the bodies of the responses to requests for the paths of shownIn
// may carry. A value that is registered already keeps what it was registered as.
func (a *leakAudit) registerContent(registeredBy string, shownIn func(path string) bool, values []string) error {
	if err := checkAuditable(values); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	for _, value := range values {
		_, known := a.secrets[value]

		s := a.secret(registeredBy, value)
		if !known {
			s.shownIn = shownIn
		}
	}

	return nil
}

// registerAuditable registers the values that are long enough to audit and skips the others. It is for values a
// helper picks up on its own, such as the password of a request that tests a too-short one.
func (a *leakAudit) registerAuditable(registeredBy string, values []string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, value := range values {
		if len(value) >= minSecretLength {
			a.secret(registeredBy, value).shownIn = nil
		}
	}
}

// registerReturned records values as secrets that part of resp, a recorded response, legitimately returns.
func (a *leakAudit) registerReturned(
	registeredBy string,
	resp *http.Response,
	part outputPart,
	values []string,
) error {
	if err := checkAuditable(values); err != nil {
		return err
	}

	a.mu.Lock()
	output, ok := a.responses[resp]
	a.mu.Unlock()

	if !ok {
		return errors.New("registering a returned secret: the response was not recorded")
	}

	return a.registerReturnedIn(registeredBy, output, part, values)
}

// registerReturnedIn records values as secrets that part of output, a recorded output, legitimately carries.
func (a *leakAudit) registerReturnedIn(
	registeredBy string,
	output *auditedOutput,
	part outputPart,
	values []string,
) error {
	if err := checkAuditable(values); err != nil {
		return err
	}

	content := output.parts()[part]

	a.mu.Lock()
	defer a.mu.Unlock()

	for _, value := range values {
		if !strings.Contains(content, value) {
			return fmt.Errorf("registering a returned secret: the %s of %s does not carry it", part, output.name)
		}

		a.secret(registeredBy, value).allowed[allowance{output: output, part: part}] = true
	}

	return nil
}

// registered reports whether value is a registered secret.
func (a *leakAudit) registered(value string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	_, ok := a.secrets[value]

	return ok
}

// secret returns the registration of value, creating it for registeredBy. The caller holds the lock.
func (a *leakAudit) secret(registeredBy, value string) *auditedSecret {
	s, ok := a.secrets[value]
	if !ok {
		s = &auditedSecret{registeredBy: registeredBy, allowed: make(map[allowance]bool)}
		a.secrets[value] = s
	}

	return s
}

// recordOutput records the output that read returns, described by name. The output is read only when the audit
// checks it, so everything written until then is audited.
func (a *leakAudit) recordOutput(name string, read func() string) *auditedOutput {
	output := &auditedOutput{
		name:  name,
		parts: func() map[outputPart]string { return map[outputPart]string{capturedOutput: read()} },
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.outputs = append(a.outputs, output)

	return output
}

// recordResponse records resp, received by test, and leaves its body readable. The service's credential cookies
// carry their secret to the browser: the value of each one resp sets is registered and allowed in resp's
// Set-Cookie header only. The value of any other cookie gets no such allowance.
func (a *leakAudit) recordResponse(test string, resp *http.Response) error {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("recording a response: reading its body: %w", err)
	}

	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))

	text, err := bodyText(resp.Header, body)
	if err != nil {
		return err
	}

	parts := responseParts(resp.Header, text)
	name, path := "the response", ""

	if resp.Request != nil && resp.Request.URL != nil {
		path = resp.Request.URL.Path
		name += " to " + resp.Request.Method + " " + path
	}

	output := &auditedOutput{
		name:  name + " in " + test,
		parts: func() map[outputPart]string { return parts },
		path:  path,
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.outputs = append(a.outputs, output)
	a.responses[resp] = output

	for _, cookie := range resp.Cookies() {
		if credentialCookie(cookie.Name) && len(cookie.Value) >= minSecretLength {
			a.secret(test, cookie.Value).allowed[allowance{output: output, part: responseSetCookie}] = true
		}
	}

	return nil
}

// leaks returns every registered secret found in a part of an output where it is not allowed, ordered by output.
func (a *leakAudit) leaks() []leak {
	a.mu.Lock()
	defer a.mu.Unlock()

	search := newSecretSearch(slices.Collect(maps.Keys(a.secrets)))

	var leaks []leak

	for _, output := range a.outputs {
		parts := output.parts()

		for _, part := range auditedParts() {
			if content := parts[part]; content != "" {
				leaks = append(leaks, a.leaksIn(output, part, content, search)...)
			}
		}
	}

	return leaks
}

// leaksIn returns the secrets that search finds in content, a part of output, where they are not allowed. The caller
// holds a.mu.
func (a *leakAudit) leaksIn(output *auditedOutput, part outputPart, content string, search *secretSearch) []leak {
	var leaks []leak

	for _, value := range search.in(content) {
		secret := a.secrets[value]
		if secret.allowedIn(output, part) {
			continue
		}

		leaks = append(leaks, leak{
			registeredBy: secret.registeredBy,
			where:        describePart(output, part),
			excerpt:      excerpt(content, value),
		})
	}

	return leaks
}

// writeLeakReport writes one line per leak, naming where the secret was registered and where it leaked, with the
// text around it; the secret itself is shown as <secret>.
func writeLeakReport(w io.Writer, leaks []leak) {
	fmt.Fprintf(w, "leak audit: %d registered secret(s) found where they must not appear\n", len(leaks))

	for _, l := range leaks {
		fmt.Fprintf(w, "  - a secret first registered by %s appears in %s: %s\n", l.registeredBy, l.where, l.excerpt)
	}
}

// credentialCookie reports whether name is one of the service's cookies that carry a credential: the session, and the
// bindings of a sign-in that waits for a code, of a sign-in in progress at a provider and of an opened invite, each
// under its production (__Host-) or DEV name. A feature that adds a cookie with a credential adds its name here.
func credentialCookie(name string) bool {
	switch strings.TrimPrefix(name, "__Host-") {
	case "tonesmith_session", "tonesmith_sign_in", "tonesmith_oidc_flow", "tonesmith_oidc_invite", "tonesmith_browser":
		return true
	default:
		return false
	}
}

// ownDataPath reports whether path is that of an operation on the signed-in user's own data. A feature whose operations
// live outside /api/v1/me adds its prefix here.
func ownDataPath(path string) bool {
	const own = "/api/v1/me"

	return path == own || strings.HasPrefix(path, own+"/")
}

// encryptionKeyForms returns the forms in which the material of keys could leak: raw and as configured.
func encryptionKeyForms(keys []config.EncryptionKey) []string {
	forms := make([]string, 0, 2*len(keys))
	for _, key := range keys {
		forms = append(forms, string(key.Key), base64.StdEncoding.EncodeToString(key.Key))
	}

	return forms
}

// auditedParts returns the parts of an output the audit searches, in the order it reports them.
func auditedParts() []outputPart {
	return []outputPart{capturedOutput, responseBody, responseSetCookie, responseLocation, responseHeaders}
}

// checkAuditable fails for a value too short to audit.
func checkAuditable(values []string) error {
	for _, value := range values {
		if len(value) < minSecretLength {
			return fmt.Errorf("registering a secret: %d bytes is too short to audit (at least %d)",
				len(value), minSecretLength)
		}
	}

	return nil
}

// bodyText returns the text of a response body to search for secrets. A ZIP archive, such as the data export,
// compresses its files, so their contents follow the raw body, each after its name.
func bodyText(header http.Header, body []byte) (string, error) {
	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	if mediaType != "application/zip" {
		return string(body), nil
	}

	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return "", fmt.Errorf("recording a response: opening its ZIP archive: %w", err)
	}

	var text strings.Builder

	text.Write(body)

	for _, file := range archive.File {
		content, err := readZIPFile(file)
		if err != nil {
			return "", err
		}

		fmt.Fprintf(&text, "\n%s:\n%s", file.Name, content)
	}

	return text.String(), nil
}

// readZIPFile returns the uncompressed content of file.
func readZIPFile(file *zip.File) ([]byte, error) {
	r, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("recording a response: opening %s in its ZIP archive: %w", file.Name, err)
	}
	defer r.Close()

	content, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("recording a response: reading %s in its ZIP archive: %w", file.Name, err)
	}

	return content, nil
}

// responseParts splits a response into the parts a secret may be allowed in.
func responseParts(header http.Header, body string) map[outputPart]string {
	var other strings.Builder

	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for name := range header {
			if !yield(name) {
				return
			}
		}
	}) {
		if name == "Set-Cookie" || name == "Location" {
			continue
		}

		fmt.Fprintf(&other, "%s: %s\n", name, strings.Join(header[name], ", "))
	}

	return map[outputPart]string{
		responseBody:      body,
		responseSetCookie: strings.Join(header.Values("Set-Cookie"), "\n"),
		responseLocation:  strings.Join(header.Values("Location"), "\n"),
		responseHeaders:   other.String(),
	}
}

// describePart names part of output for the report.
func describePart(output *auditedOutput, part outputPart) string {
	if part == capturedOutput {
		return output.name
	}

	return "the " + string(part) + " of " + output.name
}

// excerpt returns the text around the first occurrence of value in content, with value shown as <secret>.
func excerpt(content, value string) string {
	at := strings.Index(content, value)
	start := max(0, at-excerptContext)
	end := min(len(content), at+len(value)+excerptContext)

	shown := strings.ReplaceAll(content[start:end], value, "<secret>")
	shown = strings.ReplaceAll(strings.ToValidUTF8(shown, "?"), "\n", `\n`)

	return "..." + shown + "..."
}
