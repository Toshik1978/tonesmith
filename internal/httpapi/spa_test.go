package httpapi_test

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Toshik1978/tonesmith/internal/httpapi"
)

const (
	indexHTML      = "<!doctype html><title>ToneSmith</title><div id=app></div>"
	appJS          = "console.log('app');"
	immutableAsset = "public, max-age=31536000, immutable"
)

// spaHarness serves an in-memory build of the web app next to the API.
func spaHarness(t *testing.T) harness {
	t.Helper()

	assets := fstest.MapFS{
		"index.html":            {Data: []byte(indexHTML)},
		"favicon.svg":           {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
		"favicon.ico":           {Data: []byte{0, 0, 1, 0, 1, 0, 32, 32}},
		"icon.svg":              {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
		"icon-192.png":          {Data: []byte("\x89PNG\r\n\x1a\n")},
		"theme.js":              {Data: []byte("'use strict'")},
		"site.webmanifest":      {Data: []byte(`{"name":"ToneSmith"}`)},
		"assets/app-abc123.js":  {Data: []byte(appJS)},
		"assets/app-abc123.css": {Data: []byte("body{}")},
		"assets/font-1.woff2":   {Data: []byte("font")},
		".gitkeep":              {Data: nil},
	}

	return newHarness(t, func(opts *httpapi.Options) { opts.Assets = assets })
}

func TestSPAServesIndexForDeepLinks(t *testing.T) {
	t.Parallel()

	h := spaHarness(t)

	for _, target := range []string{"/", "/tabs/123", "/notes", "/sign-in", "/index.html", "/assets"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			rec := h.get(t, target)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", target, rec.Code)
			}

			if rec.Body.String() != indexHTML {
				t.Errorf("GET %s body = %q, want index.html", target, rec.Body.String())
			}

			if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
				t.Errorf("Content-Type = %q, want text/html", got)
			}

			if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
				t.Errorf("Cache-Control = %q, want no-cache", got)
			}
		})
	}
}

func TestSPAServesHashedAssetsAsImmutable(t *testing.T) {
	t.Parallel()

	h := spaHarness(t)

	tests := map[string]string{
		"/assets/app-abc123.js":  "text/javascript; charset=utf-8",
		"/assets/app-abc123.css": "text/css; charset=utf-8",
		"/assets/font-1.woff2":   "font/woff2",
	}

	for target, contentType := range tests {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			rec := h.get(t, target)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}

			if got := rec.Header().Get("Cache-Control"); got != immutableAsset {
				t.Errorf("Cache-Control = %q, want %q", got, immutableAsset)
			}

			if got := rec.Header().Get("Content-Type"); got != contentType {
				t.Errorf("Content-Type = %q, want %q", got, contentType)
			}
		})
	}

	if body := h.get(t, "/assets/app-abc123.js").Body.String(); body != appJS {
		t.Errorf("asset body = %q, want %q", body, appJS)
	}
}

func TestSPAServesRootFilesWithRevalidation(t *testing.T) {
	t.Parallel()

	rec := spaHarness(t).get(t, "/favicon.svg")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache: only files under /assets/ are content-hashed", got)
	}

	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "image/svg+xml") {
		t.Errorf("Content-Type = %q, want image/svg+xml", got)
	}
}

// The released image has no system table of media types, so the type of every file that web/public adds to the root
// of the build is fixed in the code and does not depend on what the machine that runs the service knows. The
// Cache-Control value is the one of every file whose name carries no hash.
func TestSPAServesTheFilesOfPublicWithTheirOwnTypes(t *testing.T) {
	t.Parallel()

	h := spaHarness(t)

	tests := map[string]string{
		"/favicon.ico":      "image/x-icon",
		"/icon.svg":         "image/svg+xml",
		"/icon-192.png":     "image/png",
		"/site.webmanifest": "application/manifest+json",
		"/theme.js":         "text/javascript; charset=utf-8",
	}

	for target, contentType := range tests {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			rec := h.get(t, target)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}

			if got := rec.Header().Get("Content-Type"); got != contentType {
				t.Errorf("Content-Type = %q, want %q", got, contentType)
			}

			if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
				t.Errorf("Cache-Control = %q, want no-cache: the name has no hash", got)
			}
		})
	}
}

func TestSPAAnswersHeadWithoutBody(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodHead, "/tabs/123", http.NoBody)
	rec := spaHarness(t).serve(req)

	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD status = %d with %d body bytes, want 200 and none", rec.Code, rec.Body.Len())
	}

	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
}

func TestSPADoesNotFallBackForMissingAssets(t *testing.T) {
	t.Parallel()

	h := spaHarness(t)

	for _, target := range []string{
		"/assets/missing-123.js", "/assets/", "/assets/sub/missing.css", "/.gitkeep", "/.env", "/missing.ico",
		"/missing.png", "/tabs/logo.svg", "/tabs/logo.svg/", "/logo%2esvg",
	} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			rec := h.get(t, target)

			decodeProblem(t, rec, http.StatusNotFound, "not_found")

			if got := rec.Header().Get("Cache-Control"); strings.Contains(got, "immutable") {
				t.Errorf("a missing asset is cacheable as immutable: %q", got)
			}
		})
	}
}

func TestSPAFallsBackWhenOnlyAnEarlierSegmentHasADot(t *testing.T) {
	t.Parallel()

	rec := spaHarness(t).get(t, "/tabs/v1.2/details")

	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Errorf("status = %d, Content-Type = %q, want the entry document", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestSPAKeepsBackendPathsOutOfTheFallback(t *testing.T) {
	t.Parallel()

	h := spaHarness(t)

	for _, target := range []string{
		"/api/unknown", "/api/v1/unknown",
		"/auth", "/auth/oidc", "/auth/oidc/corp/unknown",
		"/metrics", "/healthz", "/healthz/other",
	} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			rec := h.get(t, target)

			decodeProblem(t, rec, http.StatusNotFound, "not_found")

			if strings.Contains(rec.Body.String(), "ToneSmith") {
				t.Errorf("GET %s served the single-page app", target)
			}
		})
	}
}

func TestSPAStillServesTheOperations(t *testing.T) {
	t.Parallel()

	h := spaHarness(t)

	if rec := h.get(t, "/healthz/live"); rec.Code != http.StatusOK {
		t.Errorf("GET /healthz/live status = %d, want 200", rec.Code)
	}

	if rec := h.get(t, "/api/v1/version"); rec.Code != http.StatusOK {
		t.Errorf("GET /api/v1/version status = %d, want 200", rec.Code)
	}
}

func TestSPARefusesOtherMethods(t *testing.T) {
	t.Parallel()

	req := sameOriginJSON(t, http.MethodPost, "/tabs/123", `{}`)
	rec := spaHarness(t).serve(req)

	decodeProblem(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")

	if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
		t.Errorf("Allow = %q, want %q", got, "GET, HEAD")
	}
}

func TestSPAKeepsTheSecurityHeaders(t *testing.T) {
	t.Parallel()

	h := spaHarness(t)

	for _, target := range []string{"/tabs/123", "/assets/app-abc123.js", "/assets/missing.js"} {
		rec := h.get(t, target)

		for _, header := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "X-Request-ID"} {
			if rec.Header().Get(header) == "" {
				t.Errorf("GET %s: header %s is missing", target, header)
			}
		}
	}
}

func TestSPAWithoutBuildAnswersNotFoundProblems(t *testing.T) {
	t.Parallel()

	// A checkout whose web app was never built embeds only a placeholder.
	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Assets = fstest.MapFS{".gitkeep": {Data: nil}}
	})

	decodeProblem(t, h.get(t, "/"), http.StatusNotFound, "not_found")
	decodeProblem(t, h.get(t, "/tabs/123"), http.StatusNotFound, "not_found")
}

func TestHandlerWithoutAssetsServesNoSPA(t *testing.T) {
	t.Parallel()

	rec := newHarness(t, nil).get(t, "/tabs/123")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// streamOnlyFS opens files that cannot seek, as no file of the built web app does.
type streamOnlyFS struct{ fs.FS }

func (s streamOnlyFS) Open(name string) (fs.File, error) {
	file, err := s.FS.Open(name)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", name, err)
	}

	return struct{ fs.File }{file}, nil
}

func TestSPADoesNotServeAFileThatCannotSeek(t *testing.T) {
	t.Parallel()

	h := newHarness(t, func(opts *httpapi.Options) {
		opts.Assets = streamOnlyFS{fstest.MapFS{
			"index.html": {Data: []byte(indexHTML)},
			"icon.svg":   {Data: []byte("<svg/>")},
		}}
	})

	decodeProblem(t, h.get(t, "/icon.svg"), http.StatusNotFound, "not_found")
}
