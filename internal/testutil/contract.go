package testutil

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/Toshik1978/tonesmith/internal/observability"
)

// specPath is where the API document lives, relative to the module root.
const specPath = "api/openapi.yaml"

// uuidPattern is the format of the identifiers the document declares as uuid (any RFC 9562 version).
const uuidPattern = openapi3.FormatOfStringForUUIDOfRFC9562

// loadedSpec is the API document and its router, loaded from disk once per test binary. They are read-only after
// loading, so tests share them.
//
//nolint:gochecknoglobals // A process-wide once is the point: parsing the document for every test is wasteful.
var loadedSpec struct {
	once   sync.Once
	doc    *openapi3.T
	router routers.Router
	err    error
}

// Contract serves a handler over real HTTP and holds every exchange to api/openapi.yaml: the request (method,
// path, parameters, body) before it is sent and the response (a status the operation lists, the content type and
// the body schema, problem+json errors included) after it arrives. A violation fails the test with a message that
// names the operation; a request for a path or method the document does not have fails it too.
//
// The document is read from disk, not from the generated embedded copy, which renames operation IDs.
//
// The handler sits behind a TLS test server and the client keeps cookies, so a test signs in and reuses the
// session cookie, which is Secure, exactly as a browser does. The client never follows redirects: the response of
// every hop is validated and returned. Security schemes are not enforced here (a missing or present session cookie
// never fails validation): authentication belongs to the tests of the handlers.
//
// Every exchange feeds the package's leak audit (see [RunWithLeakAudit]): the cookies and the token of the external
// login that a request sends, and the strings its JSON body holds under secret-looking keys, are registered as secrets,
// and every response is recorded. The secrets that the document says a response shows once (see documentedReturns) are
// allowed in its body alone; any other that a response legitimately returns is allowed with [AllowReturned]. Recovery
// codes are searched for without their separators too, a form no response may hold.
type Contract struct {
	tb     testing.TB
	server *httptest.Server
	client *http.Client
	router routers.Router
	origin string
	audit  *leakAudit
}

// undatedJar is a cookie jar that ignores the Expires date of cookies. The handlers date them with their fake clock and
// a jar judges the date by the wall clock, so it would drop a cookie once the real date has passed the one of the test.
// A cookie removed with a Max-Age is removed.
type undatedJar struct {
	http.CookieJar
}

// SetCookies implements [http.CookieJar].
func (j undatedJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	undated := make([]*http.Cookie, len(cookies))

	for i, cookie := range cookies {
		kept := *cookie //nolint:gosec // G124: a copy of what the handler set, its attributes included.
		kept.Expires = time.Time{}
		undated[i] = &kept
	}

	j.CookieJar.SetCookies(u, undated)
}

// ContractOption adjusts a [Contract].
type ContractOption func(*Contract)

// WithOrigin makes the contract play a browser with a page of the public origin open, whose user acts on that page: it
// sends every request with the Host of origin unless the request names another (req.Host), origin as the Origin header
// of every state-changing request that has neither an Origin nor a Sec-Fetch-Site header, and Sec-Fetch-Site:
// same-origin with every other request that does not set Sec-Fetch-Site itself. A request that must go without the
// header sets it to
// no values (req.Header["Sec-Fetch-Site"] = nil). Without this option, requests are sent as they are.
func WithOrigin(origin string) ContractOption {
	return func(c *Contract) { c.origin = origin }
}

// NewContract serves handler on a test server that lives until the end of the test.
func NewContract(tb testing.TB, handler http.Handler, opts ...ContractOption) *Contract {
	tb.Helper()

	if err := sharedAudit.requireRunning(); err != nil {
		tb.Fatalf("contract: %v", err)
	}

	loadedSpec.once.Do(loadSpec)

	if loadedSpec.err != nil {
		tb.Fatalf("contract: %v", loadedSpec.err)
	}

	return newContract(tb, handler, loadedSpec.router, opts...)
}

// newContract is [NewContract] with the router of another document, for the tests of the contract itself.
func newContract(tb testing.TB, handler http.Handler, router routers.Router, opts ...ContractOption) *Contract {
	tb.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		tb.Fatalf("contract: creating the cookie jar: %v", err)
	}

	server := httptest.NewTLSServer(handler)
	tb.Cleanup(server.Close)

	client := server.Client()
	client.Jar = undatedJar{jar}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	c := &Contract{tb: tb, server: server, client: client, router: router, audit: sharedAudit}
	for _, opt := range opts {
		opt(c)
	}

	return c
}

// URL is the base URL of the served handler.
func (c *Contract) URL() string {
	return c.server.URL
}

// CookieURL is the URL under which the cookie jar of the client keeps the cookies of the served handler: the test
// server's, with the host of the origin of [WithOrigin] when the contract has one, because the requests go to that
// host.
func (c *Contract) CookieURL() *url.URL {
	cookieURL, _ := url.Parse(c.server.URL) // the test server's URL is always valid
	if c.origin != "" {
		origin, _ := url.Parse(c.origin) // the origin of a contract is always valid
		cookieURL.Host = origin.Host
	}

	return cookieURL
}

// Client is the HTTP client behind the contract, with its cookie jar. Requests sent through it directly are not
// validated.
func (c *Contract) Client() *http.Client {
	return c.client
}

// NewRequest builds a request for a path of the served handler, for example "/api/v1/version?x=1", with the Host of the
// origin of [WithOrigin] when the contract has one, so that it reaches the handler as the contract sends it also when
// a test sends it through [Contract.Client].
func (c *Contract) NewRequest(method, path string, body io.Reader) *http.Request {
	c.tb.Helper()

	req, err := http.NewRequestWithContext(c.tb.Context(), method, c.server.URL+path, body)
	if err != nil {
		c.tb.Fatalf("contract: building the %s %s request: %v", method, path, err)
	}

	req.Host = c.CookieURL().Host

	return req
}

// Get sends a GET request for path and validates the exchange.
func (c *Contract) Get(path string) *http.Response {
	c.tb.Helper()

	return c.Do(c.NewRequest(http.MethodGet, path, nil))
}

// JSON sends a request whose body is body encoded as JSON (no body when it is nil) and validates the exchange.
func (c *Contract) JSON(method, path string, body any) *http.Response {
	c.tb.Helper()

	var reader io.Reader

	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			c.tb.Fatalf("contract: encoding the %s %s body: %v", method, path, err)
		}

		reader = bytes.NewReader(encoded)
	}

	req := c.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	return c.Do(req)
}

// Do sends req and validates the request and the response against the document. A relative request URL is
// resolved against the served handler. The returned response keeps its body readable.
func (c *Contract) Do(req *http.Request) *http.Response {
	c.tb.Helper()

	return c.do(req, true)
}

// DoInvalid sends a request that violates the document on purpose, to see how the handler refuses it. The request
// is not validated; the response still is, so the refusal must be one the document describes.
func (c *Contract) DoInvalid(req *http.Request) *http.Response {
	c.tb.Helper()

	return c.do(req, false)
}

func (c *Contract) do(req *http.Request, checkRequest bool) *http.Response {
	c.tb.Helper()

	c.resolve(req)

	requestBody := c.readRequestBody(req)

	route, pathParams, routeErr := c.router.FindRoute(req)
	if routeErr != nil {
		c.tb.Errorf("contract: %s %s is not described by %s: %v", req.Method, req.URL.Path, specPath, routeErr)
	}

	input := &openapi3filter.RequestValidationInput{
		Request:    req.Clone(req.Context()),
		PathParams: pathParams,
		Route:      route,
		Options:    &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
	}

	if routeErr == nil && checkRequest {
		input.Request.Body = io.NopCloser(bytes.NewReader(requestBody))

		if err := openapi3filter.ValidateRequest(req.Context(), input); err != nil {
			c.tb.Errorf("contract: the request of operation %s violates %s: %v",
				route.Operation.OperationID, specPath, err)
		}
	}

	c.registerSent(req, requestBody)

	resp, err := c.client.Do(req) //nolint:gosec // The URL is always the test server's.
	if err != nil {
		c.tb.Fatalf("contract: sending %s %s: %v", req.Method, req.URL.Path, err)
	}

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		c.tb.Fatalf("contract: reading the response to %s %s: %v", req.Method, req.URL.Path, err)
	}

	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(responseBody))

	var operation *openapi3.Operation
	if routeErr == nil {
		operation = route.Operation
	}

	c.recordReceived(operation, resp, responseBody)

	if routeErr == nil {
		c.checkResponse(input, resp, responseBody)
	}

	return resp
}

// jarURLOf is the URL under which [http.Client] takes the cookies of req from its jar: the URL of req, with the Host of
// req when it names one.
func jarURLOf(req *http.Request) *url.URL {
	if req.Host == "" {
		return req.URL
	}

	jarURL := *req.URL
	jarURL.Host = req.Host

	return &jarURL
}

// registerSent registers with the leak audit the secrets req carries: the value of every cookie it sends, from
// the jar or set by the test, the token of the external login in its header, and every string that its query or its
// JSON body holds under a name that looks secret (see secretName). Values too short to audit are skipped: they belong
// to requests that test the refusal of a too-short password. What else a request carries is registered by the test that
// sends it, when it is the content of a user: see [RegisterUserContent].
func (c *Contract) registerSent(req *http.Request, body []byte) {
	values := []string{req.Header.Get("Cf-Access-Jwt-Assertion")}

	for _, cookie := range slices.Concat(c.client.Jar.Cookies(jarURLOf(req)), req.Cookies()) {
		values = append(values, cookie.Value)
	}

	for name, parameters := range req.URL.Query() {
		if secretName(name) {
			values = append(values, parameters...)
		}
	}

	var decoded any
	if json.Unmarshal(body, &decoded) == nil {
		values = append(values, sensitiveStrings(decoded)...)
	}

	c.audit.registerAuditable(c.tb.Name(), values)
}

// recordReceived records resp, the response of operation (nil when the document lacks it), with the leak audit. The
// secrets the document says the response shows are registered and allowed where it shows them alone. One that the audit
// cannot search for, because it is missing, too short or not where the document puts it, fails the test: it would
// otherwise never be looked for.
func (c *Contract) recordReceived(operation *openapi3.Operation, resp *http.Response, body []byte) {
	c.tb.Helper()

	if err := c.audit.recordResponse(c.tb.Name(), resp); err != nil {
		c.tb.Fatalf("contract: %v", err)
	}

	if operation == nil {
		return
	}

	part, values, err := documentedReturns(operation, resp, body)
	if err == nil {
		err = c.audit.registerReturned(c.tb.Name(), resp, part, values)
	}

	if err == nil && returnedSchema(operation, resp.StatusCode) == "RecoveryCodes" {
		// No response shows a code in this form, so it is allowed nowhere.
		c.audit.registerAuditable(c.tb.Name(), withoutSeparators(values))
	}

	if err != nil {
		c.tb.Errorf("contract: the response of operation %s (status %d) does not show its secret as documented: %v",
			operation.OperationID, resp.StatusCode, err)
	}
}

// withoutSeparators returns the recovery codes as the service hashes them, without the hyphens they are shown with.
func withoutSeparators(codes []string) []string {
	plain := make([]string, len(codes))
	for i, code := range codes {
		plain[i] = strings.ReplaceAll(code, "-", "")
	}

	return plain
}

// resolve points a request that has only a path at the served handler and adds the headers of [WithOrigin].
func (c *Contract) resolve(req *http.Request) {
	if req.URL.Host == "" {
		base, _ := url.Parse(c.server.URL) // the test server's URL is always valid
		req.URL.Scheme = base.Scheme
		req.URL.Host = base.Host
		req.Host = ""
	}

	if c.origin == "" {
		return
	}

	if req.Host == "" || req.Host == req.URL.Host {
		origin, _ := url.Parse(c.origin) // the origin of a contract is always valid
		req.Host = origin.Host
	}

	if safeMethod(req.Method) {
		if _, set := req.Header["Sec-Fetch-Site"]; !set {
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		}

		return
	}

	if req.Header.Get("Origin") == "" && req.Header.Get("Sec-Fetch-Site") == "" {
		req.Header.Set("Origin", c.origin)
	}
}

// readRequestBody returns the body of req and leaves req readable again.
func (c *Contract) readRequestBody(req *http.Request) []byte {
	c.tb.Helper()

	if req.Body == nil || req.Body == http.NoBody {
		return nil
	}

	body, err := io.ReadAll(req.Body)
	if err != nil {
		c.tb.Fatalf("contract: reading the %s %s request body: %v", req.Method, req.URL.Path, err)
	}

	_ = req.Body.Close()

	req.Body = io.NopCloser(bytes.NewReader(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }

	return body
}

// checkResponse validates one response against the operation the request was routed to.
func (c *Contract) checkResponse(input *openapi3filter.RequestValidationInput, resp *http.Response, body []byte) {
	c.tb.Helper()

	output := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: input,
		Status:                 resp.StatusCode,
		Header:                 resp.Header,
		Body:                   io.NopCloser(bytes.NewReader(body)),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}

	if err := openapi3filter.ValidateResponse(input.Request.Context(), output); err != nil {
		c.tb.Errorf("contract: the response of operation %s (status %d, content type %q) violates %s: %v",
			input.Route.Operation.OperationID, resp.StatusCode, resp.Header.Get("Content-Type"), specPath, err)
	}
}

// ContractOperation is an operation of api/openapi.yaml.
type ContractOperation struct {
	// ID is the operationId of the document, as written there (getVersion, not the generated GetVersion).
	ID string
	// Method and Path locate the operation, as the document writes them.
	Method, Path string
	// NeedsSession tells whether the operation has a security requirement: its own or the document's, rather than
	// opting out with an empty list.
	NeedsSession bool
	// Parameters are the names of the parameters of components/parameters that the operation refers to, in the
	// document's order.
	Parameters []string
}

// ContractOperations returns every operation of api/openapi.yaml, read from disk, not from the generated embedded
// copy, which renames operation IDs, ordered by path and method.
func ContractOperations(tb testing.TB) []ContractOperation {
	tb.Helper()

	loadedSpec.once.Do(loadSpec)

	if loadedSpec.err != nil {
		tb.Fatalf("contract: %v", loadedSpec.err)
	}

	return operationsOf(loadedSpec.doc)
}

// operationsOf returns the operations of doc, ordered by path and method.
func operationsOf(doc *openapi3.T) []ContractOperation {
	var operations []ContractOperation

	for path, item := range doc.Paths.Map() {
		for method, operation := range item.Operations() {
			requirements := doc.Security
			if operation.Security != nil {
				requirements = *operation.Security
			}

			var parameters []string

			for _, parameter := range operation.Parameters {
				if name, ok := strings.CutPrefix(parameter.Ref, "#/components/parameters/"); ok {
					parameters = append(parameters, name)
				}
			}

			operations = append(operations, ContractOperation{
				ID:           operation.OperationID,
				Method:       method,
				Path:         path,
				NeedsSession: len(requirements) > 0,
				Parameters:   parameters,
			})
		}
	}

	slices.SortFunc(operations, func(a, b ContractOperation) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Method, b.Method))
	})

	return operations
}

// secretName reports whether a field of a request body or a parameter of its query with this name carries a secret:
// the names the log redaction hides (password, token, client_secret, ...), "code", which carries a recovery code or the
// authorization code of a provider, and "state", which binds the answer of a provider to the sign-in that asked.
func secretName(name string) bool {
	return name == "code" || name == "state" || observability.SensitiveKey(name)
}

// sensitiveStrings returns every string in a decoded JSON value that sits under an object key that looks secret (see
// secretName).
func sensitiveStrings(value any) []string {
	var found []string

	switch v := value.(type) {
	case map[string]any:
		for key, field := range v {
			if text, ok := field.(string); ok && secretName(key) {
				found = append(found, text)

				continue
			}

			found = append(found, sensitiveStrings(field)...)
		}
	case []any:
		for _, item := range v {
			found = append(found, sensitiveStrings(item)...)
		}
	}

	return found
}

// documentedReturns returns the secrets that the document says resp, the answer of operation, shows, and the part that
// shows them: the token in the fragment of the url of an IssuedLink, the key of an AuthenticatorSetup, also as its QR
// code, and the codes of RecoveryCodes, in the body; and the state of the flow in the Location of the redirect of
// startOidc to the provider. A secret that is not there is returned empty, but for the state: the other redirects of
// startOidc, which lead back into the application, have none.
func documentedReturns(operation *openapi3.Operation, resp *http.Response, body []byte) (outputPart, []string, error) {
	if operation.OperationID == "startOidc" && resp.StatusCode == http.StatusFound {
		location, err := url.Parse(resp.Header.Get("Location"))
		if err != nil {
			return responseLocation, nil, errors.New("its Location is no address")
		}

		if state := location.Query().Get("state"); state != "" {
			return responseLocation, []string{state}, nil
		}

		return responseLocation, nil, nil
	}

	var shown struct {
		URL    string   `json:"url"`
		Key    string   `json:"key"`
		QRCode string   `json:"qr_code"` //nolint:tagliatelle // The name of the document.
		Codes  []string `json:"codes"`
	}

	// A body that is no such object leaves the fields empty, which fails like a missing secret.
	_ = json.Unmarshal(body, &shown)

	switch returnedSchema(operation, resp.StatusCode) {
	case "IssuedLink":
		_, token, _ := strings.Cut(shown.URL, "#")

		return responseBody, []string{token}, nil
	case "AuthenticatorSetup":
		return responseBody, []string{shown.Key, shown.QRCode}, nil
	case "RecoveryCodes":
		if len(shown.Codes) == 0 {
			return responseBody, nil, errors.New("it has no recovery codes")
		}

		return responseBody, shown.Codes, nil
	default:
		return responseBody, nil, nil
	}
}

// returnedSchema returns the name of the component schema of the JSON with which the document says operation answers
// status, or "" for an answer written in place or not listed.
func returnedSchema(operation *openapi3.Operation, status int) string {
	response := operation.Responses.Status(status)
	if response == nil || response.Value == nil {
		return ""
	}

	media := response.Value.Content.Get("application/json")
	if media == nil || media.Schema == nil {
		return ""
	}

	name, _ := strings.CutPrefix(media.Schema.Ref, "#/components/schemas/")

	return name
}

// safeMethod reports whether method is one that must not change state.
func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// loadSpec reads and checks the API document and builds its router into loadedSpec.
func loadSpec() {
	doc, err := loadDocument()
	if err != nil {
		loadedSpec.err = err

		return
	}

	router, err := legacy.NewRouter(doc)
	if err != nil {
		loadedSpec.err = fmt.Errorf("building the router of %s: %w", specPath, err)

		return
	}

	loadedSpec.doc = doc
	loadedSpec.router = router
}

// loadDocument reads and checks the API document.
func loadDocument() (*openapi3.T, error) {
	// The library validates date and date-time out of the box; the other formats the document uses are opt-in.
	openapi3.DefineStringFormatValidator("uuid", openapi3.NewRegexpFormatValidator(uuidPattern))
	openapi3.DefineStringFormatValidator("email", openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForEmail))

	root, err := moduleRoot()
	if err != nil {
		return nil, err
	}

	path := filepath.Join(root, filepath.FromSlash(specPath))

	doc, err := openapi3.NewLoader().LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("loading %s: %w", path, err)
	}

	if err = doc.Validate(context.Background()); err != nil {
		return nil, fmt.Errorf("%s is not a valid OpenAPI document: %w", path, err)
	}

	// The document's only server is the relative "/", which the router cannot match against the absolute URL of
	// the test server. Without servers, routing goes by path alone, and the document's paths are root-relative.
	doc.Servers = nil

	return doc, nil
}

// moduleRoot finds the directory holding go.mod, starting from this source file, so tests find the document
// whatever directory they run in.
func moduleRoot() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("locating the module root: no caller information")
	}

	dir := filepath.Dir(file)

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("locating the module root: no go.mod above %s", filepath.Dir(file))
		}

		dir = parent
	}
}
