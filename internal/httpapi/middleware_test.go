package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Toshik1978/tonesmith/internal/httpapi"
)

// unknownPath is a path of the API that no operation has: a request that passes every guard gets the 404 problem of the
// mux there, whatever its method.
const unknownPath = "/api/v1/no-such-operation"

// postRequest builds a body-less POST to unknownPath, with the given request headers.
func postRequest(t *testing.T, headers map[string]string) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, unknownPath, http.NoBody)
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	return req
}

func TestCrossSiteRuleForStateChangingRequests(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		headers map[string]string
		allowed bool
	}{
		"same-origin fetch":        {map[string]string{"Sec-Fetch-Site": "same-origin"}, true},
		"user-initiated (none)":    {map[string]string{"Sec-Fetch-Site": "none"}, true},
		"same-site fetch":          {map[string]string{"Sec-Fetch-Site": "same-site"}, false},
		"cross-site fetch":         {map[string]string{"Sec-Fetch-Site": "cross-site"}, false},
		"unknown fetch site value": {map[string]string{"Sec-Fetch-Site": "elsewhere"}, false},
		"cross-site fetch from another origin": {
			map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example.net"}, false,
		},
		// The origin of the public URL is trusted whatever Sec-Fetch-Site says. A browser never sends this pair: a
		// request that comes back from another site after a redirect has the origin "null".
		"cross-site fetch with the public origin": {
			map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": publicOrigin}, true,
		},
		"origin of the public URL":      {map[string]string{"Origin": publicOrigin}, true},
		"origin of another site":        {map[string]string{"Origin": "https://evil.example.net"}, false},
		"origin of a sibling subdomain": {map[string]string{"Origin": "https://other.example.com"}, false},
		"origin on another port":        {map[string]string{"Origin": publicOrigin + ":8443"}, false},
		"opaque origin":                 {map[string]string{"Origin": "null"}, false},
		"unparsable origin":             {map[string]string{"Origin": "https://tonesmith.example.com:port"}, false},
		// A client outside a browser sends neither header, and a browser sends at least one of them with every
		// state-changing request.
		"neither fetch site nor origin":      {nil, true},
		"empty fetch site and empty origins": {map[string]string{"Sec-Fetch-Site": "", "Origin": ""}, true},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec := newHarness(t, nil).serve(postRequest(t, tc.headers))

			if tc.allowed {
				// The request passed the rule and reached the mux.
				decodeProblem(t, rec, http.StatusNotFound, "not_found")

				return
			}

			decodeProblem(t, rec, http.StatusForbidden, "cross_site_request")
		})
	}
}

func TestRequestsForAnotherHostAreRefused(t *testing.T) {
	t.Parallel()

	hosts := map[string]string{
		"another site":                       "evil.example.net",
		"a name that ends in the public one": "evil-tonesmith.example.com",
		"a name that starts with the public": "tonesmith.example.com.evil.example.net",
		"the public host on another port":    "tonesmith.example.com:8443",
		"the public host with a final dot":   "tonesmith.example.com.",
		"an address of the listener":         "127.0.0.1:8180",
		"no host":                            "",
	}

	for name, host := range hosts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, nil)

			for _, req := range []*http.Request{
				httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/version", http.NoBody),
				httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody),
				postRequest(t, map[string]string{"Sec-Fetch-Site": "same-origin"}),
			} {
				req.Host = host

				decodeProblem(t, h.serve(req), http.StatusMisdirectedRequest, "misdirected_request")
			}
		})
	}
}

func TestRequestsForThePublicHostAreServed(t *testing.T) {
	t.Parallel()

	for _, host := range []string{"tonesmith.example.com", "ToneSmith.Example.COM", "tonesmith.example.com:443"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/version", http.NoBody)
		req.Host = host

		if rec := newHarness(t, nil).serve(req); rec.Code != http.StatusOK {
			t.Errorf("Host %q: status = %d, want 200; body %q", host, rec.Code, rec.Body.String())
		}
	}
}

func TestTheHostCheckKeepsThePortOfThePublicURL(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.PublicURL = "http://localhost:5183"
		opts.Dev = true
	})

	for host, want := range map[string]int{
		"localhost:5183": http.StatusOK,
		"localhost":      http.StatusMisdirectedRequest,
		"localhost:80":   http.StatusMisdirectedRequest,
		"localhost:8180": http.StatusMisdirectedRequest,
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/version", http.NoBody)
		req.Host = host

		if rec := h.serve(req); rec.Code != want {
			t.Errorf("Host %q: status = %d, want %d", host, rec.Code, want)
		}
	}
}

// The probes of an orchestrator or a container runtime reach the listener at its own address, not through the public
// name, and a probe's answer gives nothing away.
func TestHealthProbesAreServedAtAnyHost(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)

	for _, path := range []string{"/healthz/live", "/healthz/ready"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
		req.Host = "10.0.0.5:8080"

		if rec := h.serve(req); rec.Code != http.StatusOK {
			t.Errorf("%s at another host: status = %d, want 200", path, rec.Code)
		}
	}

	// A path that only starts like a probe's is sent to its clean form, which is asked at the host again.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz/../api/v1/version", http.NoBody)
	req.Host = "10.0.0.5:8080"

	if rec := h.serve(req); rec.Code == http.StatusOK {
		t.Errorf("a path through the probes reached the version at another host: %q", rec.Body.String())
	}
}

func TestRefusedHostsAreLoggedWithBoundedValues(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/version", http.NoBody)
	req.Host = strings.Repeat("h", 5000) + ".example.net"

	h.serve(req)

	for _, entry := range h.logs.Entries() {
		if entry["msg"] != "request for another host refused" {
			continue
		}

		if got, _ := entry["host"].(string); len(got) != 256 {
			t.Errorf("logged host is %d bytes long, want 256", len(got))
		}

		return
	}

	t.Fatalf("no \"request for another host refused\" entry in %s", h.logs.String())
}

func TestRefusedCrossSiteRequestsAreLoggedWithBoundedValues(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)

	method := strings.Repeat("M", 300)
	origin := "https://evil.example.net/" + strings.Repeat("o", 5000)

	req := httptest.NewRequestWithContext(t.Context(), method, unknownPath, http.NoBody)
	req.Header.Set("Sec-Fetch-Site", strings.Repeat("s", 5000))
	req.Header.Set("Origin", origin)

	if rec := h.serve(req); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}

	for _, entry := range h.logs.Entries() {
		if entry["msg"] != "cross-site request refused" {
			continue
		}

		for _, key := range []string{"method", "sec_fetch_site", "origin"} {
			if got, _ := entry[key].(string); len(got) != 256 {
				t.Errorf("logged %s is %d bytes long, want 256", key, len(got))
			}
		}

		if got, _ := entry["origin"].(string); !strings.HasPrefix(got, "https://evil.example.net/") {
			t.Errorf("logged origin = %q, want it to start with the sent origin", got)
		}

		return
	}

	t.Fatalf("no \"cross-site request refused\" entry in %s", h.logs.String())
}

func TestRefusedCrossSiteRequestsAreLoggedWithoutSplittingACharacter(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)

	// With the leading "x", byte 256 is the second half of a two-byte character, so a cut at 256 would break it.
	req := postRequest(t, map[string]string{"Origin": "x" + strings.Repeat("\u00e9", 300)})
	h.serve(req)

	for _, entry := range h.logs.Entries() {
		if entry["msg"] != "cross-site request refused" {
			continue
		}

		got, _ := entry["origin"].(string)
		if len(got) > 256 || strings.ContainsRune(got, utf8.RuneError) {
			t.Errorf("logged origin is %d bytes with a broken character, want at most 256 and whole", len(got))
		}

		return
	}

	t.Fatalf("no \"cross-site request refused\" entry in %s", h.logs.String())
}

func TestCrossSiteRuleAppliesToEveryStateChangingMethod(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, "PURGE"} {
		req := httptest.NewRequestWithContext(t.Context(), method, unknownPath, http.NoBody)
		req.Header.Set("Sec-Fetch-Site", "cross-site")

		if rec := h.serve(req); rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", method, rec.Code)
		}
	}
}

func TestCrossSiteRuleLetsSafeMethodsThrough(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		req := httptest.NewRequestWithContext(t.Context(), method, "/healthz/live", http.NoBody)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://evil.example.net")

		if rec := h.serve(req); rec.Code == http.StatusForbidden {
			t.Errorf("%s was refused as cross-site", method)
		}
	}
}

func TestCrossSiteRuleUsesTheOriginOfThePublicURL(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.PublicURL = "HTTPS://ToneSmith.Example.com:443/base/path/"
	})

	rec := h.serve(postRequest(t, map[string]string{"Origin": publicOrigin}))

	decodeProblem(t, rec, http.StatusNotFound, "not_found")
}

func TestStateChangingRequestsMustBeJSON(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		contentType string
		body        string
		allowed     bool
	}{
		"JSON":                  {"application/json", `{}`, true},
		"JSON with a charset":   {"application/json; charset=utf-8", `{}`, true},
		"JSON in capitals":      {"Application/JSON", `{}`, true},
		"form":                  {"application/x-www-form-urlencoded", "a=b", false},
		"multipart":             {"multipart/form-data; boundary=x", "--x--", false},
		"plain text":            {"text/plain", `{}`, false},
		"plain text, no body":   {"text/plain", "", false},
		"body without a type":   {"", `{}`, false},
		"malformed media type":  {"application/json; =", `{}`, false},
		"JSON-like suffix type": {"application/vnd.other+json", `{}`, false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, unknownPath,
				strings.NewReader(tc.body))
			req.Header.Set("Sec-Fetch-Site", "same-origin")

			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}

			rec := newHarness(t, nil).serve(req)

			if tc.allowed {
				// Past the media type rule, the request reaches the mux.
				decodeProblem(t, rec, http.StatusNotFound, "not_found")

				return
			}

			decodeProblem(t, rec, http.StatusUnsupportedMediaType, "unsupported_media_type")
		})
	}
}

func TestBodylessStateChangingRequestsNeedNoContentType(t *testing.T) {
	t.Parallel()

	rec := newHarness(t, nil).serve(postRequest(t, map[string]string{"Sec-Fetch-Site": "same-origin"}))

	decodeProblem(t, rec, http.StatusNotFound, "not_found")
}

func TestCrossSiteRefusalComesBeforeTheContentTypeCheck(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, unknownPath,
		strings.NewReader("email=a"))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	decodeProblem(t, newHarness(t, nil).serve(req), http.StatusForbidden, "cross_site_request")
}

func TestBodiesAboveTheLimitAreRefused(t *testing.T) {
	t.Parallel()

	req := sameOriginJSON(t, http.MethodPost, unknownPath, strings.Repeat(" ", httpapi.MaxRequestBodyBytes+1))

	decodeProblem(t, newHarness(t, nil).serve(req), http.StatusRequestEntityTooLarge, "request_too_large")
}

func TestBodiesAtTheLimitAreAccepted(t *testing.T) {
	t.Parallel()

	req := sameOriginJSON(t, http.MethodPost, unknownPath, strings.Repeat(" ", httpapi.MaxRequestBodyBytes))

	decodeProblem(t, newHarness(t, nil).serve(req), http.StatusNotFound, "not_found")
}

func TestSecurityHeadersAreSetOnEveryResponse(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)

	responses := map[string]*httptest.ResponseRecorder{
		"success":   h.get(t, "/healthz/live"),
		"problem":   h.get(t, unknownPath),
		"not found": h.get(t, "/no-such-page"),
		"refusal":   h.serve(postRequest(t, map[string]string{"Sec-Fetch-Site": "cross-site"})),
	}

	want := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "no-referrer",
		"X-Frame-Options":              "DENY",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
	}

	for name, rec := range responses {
		for header, value := range want {
			if got := rec.Header().Get(header); got != value {
				t.Errorf("%s: %s = %q, want %q", name, header, got, value)
			}
		}

		csp := rec.Header().Get("Content-Security-Policy")
		for _, directive := range []string{
			"default-src 'self'", "script-src 'self'", "object-src 'none'", "base-uri 'none'",
			"frame-ancestors 'none'", "form-action 'self'",
		} {
			if !strings.Contains(csp, directive) {
				t.Errorf("%s: Content-Security-Policy %q lacks %q", name, csp, directive)
			}
		}

		if strings.Contains(csp, "unsafe-") {
			t.Errorf("%s: Content-Security-Policy %q allows unsafe sources", name, csp)
		}
	}
}

func TestEveryAPIResponseIsNotCacheable(t *testing.T) {
	t.Parallel()

	h := spaHarness(t)

	responses := map[string]*httptest.ResponseRecorder{
		"operation":          h.get(t, "/api/v1/version"),
		"unknown API path":   h.get(t, unknownPath),
		"bare API path":      h.get(t, "/api"),
		"cross-site refusal": h.serve(postRequest(t, map[string]string{"Sec-Fetch-Site": "cross-site"})),
	}

	for name, rec := range responses {
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", name, got)
		}
	}

	// The web app keeps its own caching.
	if got := h.get(t, "/assets/app-abc123.js").Header().Get("Cache-Control"); got != immutableAsset {
		t.Errorf("asset: Cache-Control = %q, want %q", got, immutableAsset)
	}

	if got := h.get(t, "/").Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("index: Cache-Control = %q, want no-cache", got)
	}
}

func TestStrictTransportSecurityOnlyForAnHTTPSPublicURLOutsideDevelopmentWhenEnabled(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		publicURL string
		dev       bool
		hsts      bool
		want      string
	}{
		"production over HTTPS":            {publicURL, false, true, "max-age=31536000"},
		"production over HTTPS, HSTS off":  {publicURL, false, false, ""},
		"development over HTTPS":           {publicURL, true, true, ""},
		"development over HTTP":            {"http://localhost:8080", true, true, ""},
		"production over HTTP":             {"http://tonesmith.example.com", false, true, ""},
		"production over HTTP, HSTS off":   {"http://tonesmith.example.com", false, false, ""},
		"development over HTTPS, HSTS off": {publicURL, true, false, ""},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, func(opts *httpapi.Options) {
				opts.PublicURL = tc.publicURL
				opts.Dev = tc.dev
				opts.HSTS = tc.hsts
			})

			if got := h.get(t, "/healthz/live").Header().Get("Strict-Transport-Security"); got != tc.want {
				t.Errorf("Strict-Transport-Security = %q, want %q", got, tc.want)
			}
		})
	}
}
