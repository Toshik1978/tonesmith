package httpapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"unicode/utf8"

	"github.com/Toshik1978/tonesmith/internal/httpapi/gen"
)

// MaxRequestBodyBytes is the largest request body of every operation but the two that take a file or a part of one,
// which have [MaxFactsFileBytes] and [MaxPartBytes]. The other bodies are small JSON documents, so 1 MiB leaves ample
// room while keeping a single request from tying up memory.
const MaxRequestBodyBytes = 1 << 20

// The media types of the request bodies: a file is sent as it is, and everything else is JSON.
const (
	mediaTypeJSON = "application/json"
	mediaTypeFile = "application/octet-stream"
)

// contentSecurityPolicy lets the single-page app load its own scripts, styles, images, fonts and API responses and
// nothing else: no inline or evaluated script, no plugins, no framing by any site, and forms post only back here.
// data: images are allowed for the small icons the CSS embeds.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; " +
	"frame-ancestors 'none'"

// strictTransportSecurity tells browsers to use HTTPS for a year. It is sent only when the public URL is HTTPS
// outside development, so a development instance on http://localhost never pins localhost to HTTPS, and only when the
// operator has not left it to the edge (Options.HSTS).
const strictTransportSecurity = "max-age=31536000"

// isolationPolicy is the value of Cross-Origin-Opener-Policy and Cross-Origin-Resource-Policy: the page shares its
// window and its responses with its own origin only.
const isolationPolicy = "same-origin"

// recoverPanics turns a panic in a handler into a logged error and a 500 problem, so one faulty request neither
// crashes the process nor shows the client anything about the failure. It must run inside the correlation
// middleware so the log entry and the problem carry the request's correlation ID, and inside the security headers
// middleware: the problem keeps only the headers set before this middleware ran, so nothing the handler set, such
// as a cookie or a Content-Length, leaks onto it.
//
// A panic with [http.ErrAbortHandler] is passed on, because it asks the server to abort the response. So is any
// panic after the response has started: a problem can no longer be sent, and aborting tells the client that the
// response it received is incomplete. Handlers learn whether the response has started from [responseStarted].
func recoverPanics(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tracked := &startTracker{ResponseWriter: w}
			initialHeader := w.Header().Clone()

			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}

				if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(recovered)
				}

				logger.ErrorContext(r.Context(), "request panicked",
					slog.Any("panic", recovered), slog.String("stack", string(debug.Stack())))

				if tracked.started {
					panic(http.ErrAbortHandler)
				}

				resetHeader(w.Header(), initialHeader)
				writeProblem(w, r, http.StatusInternalServerError, codeInternalError, "")
			}()

			next.ServeHTTP(tracked, r.WithContext(context.WithValue(r.Context(), startTrackerKey{}, tracked)))
		})
	}
}

// resetHeader makes header equal to initial again.
func resetHeader(header, initial http.Header) {
	clear(header)
	maps.Copy(header, initial)
}

// startTrackerKey is the context key under which recoverPanics stores the request's startTracker.
type startTrackerKey struct{}

// responseStarted reports whether the response to r has started, so an error can no longer become a problem. It
// reports false for a request that did not pass through recoverPanics.
func responseStarted(r *http.Request) bool {
	tracked, ok := r.Context().Value(startTrackerKey{}).(*startTracker)

	return ok && tracked.started
}

// startTracker records whether a response has started, that is whether its header has been sent. It exposes
// Flush and Unwrap so streaming handlers and [http.ResponseController] keep reaching the real writer.
type startTracker struct {
	http.ResponseWriter

	started bool
}

func (s *startTracker) WriteHeader(code int) {
	s.started = true
	s.ResponseWriter.WriteHeader(code)
}

func (s *startTracker) Write(b []byte) (int, error) {
	s.started = true

	return s.ResponseWriter.Write(b) //nolint:wrapcheck // a decorator passes the writer's error through unchanged
}

// Flush implements [http.Flusher]. It does nothing if the underlying writer cannot flush.
func (s *startTracker) Flush() {
	_ = s.FlushError()
}

// FlushError lets [http.ResponseController.Flush] report whether the underlying writer could flush.
func (s *startTracker) FlushError() error {
	s.started = true

	return http.NewResponseController(s.ResponseWriter).Flush() //nolint:wrapcheck // passes the writer's error through
}

// Unwrap returns the underlying writer for [http.ResponseController].
func (s *startTracker) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

// securityHeaders sets the browser security headers on every response before the handler runs, so error
// responses and panics carry them too. hsts adds Strict-Transport-Security.
//
// Every answer under /api/ and /auth/ also gets Cache-Control: no-store, because it may depend on who asks, and a
// shared cache that stores answers by default would hand one user's data to another. An operation that sets its own
// Cache-Control replaces it; the web app's files, outside these prefixes, keep the value of the web app.
func securityHeaders(hsts bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := w.Header()
			header.Set("Content-Security-Policy", contentSecurityPolicy)
			header.Set("X-Content-Type-Options", "nosniff")
			header.Set("X-Frame-Options", "DENY")
			header.Set("Referrer-Policy", "no-referrer")
			header.Set("Cross-Origin-Opener-Policy", isolationPolicy)
			header.Set("Cross-Origin-Resource-Policy", isolationPolicy)

			if hsts {
				header.Set("Strict-Transport-Security", strictTransportSecurity)
			}

			if isAnswerOfTheServer(r.URL.Path) {
				header.Set("Cache-Control", "no-store")
			}

			next.ServeHTTP(w, r)
		})
	}
}

// isAnswerOfTheServer reports whether p is /api, /auth or a path under one of them: the answers there may depend on
// who asks, unlike the files of the web app.
func isAnswerOfTheServer(p string) bool {
	for _, prefix := range [...]string{apiPrefix, authPrefix} {
		if p == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(p, prefix) {
			return true
		}
	}

	return false
}

// guardRequests returns the middleware that holds requests to the public URL: first the host ([pinHost]), then the
// CSRF rule and the media types ([guardStateChanges]). takesFile tells the requests that send a file.
func guardRequests(
	publicURL *url.URL, takesFile func(*http.Request) bool, logger *slog.Logger,
) (func(http.Handler) http.Handler, error) {
	publicOrigin, _ := originOf(publicURL) // checkOptions verified that the URL has an origin

	guard, err := guardStateChanges(publicOrigin, takesFile, logger)
	if err != nil {
		return nil, err
	}

	host := pinHost(publicURL, logger)

	return func(next http.Handler) http.Handler { return host(guard(next)) }, nil
}

// healthPrefix is the path prefix of the health probes, which answer at any host.
const healthPrefix = "/healthz/"

// pinHost refuses every request whose Host is not the host of the public URL with a 421 problem, except the health
// probes (healthPrefix): an orchestrator or a container runtime probes the listener at its own address, and a probe's
// answer gives nothing away. Letter case does not matter, and the default port of the public URL's scheme may be
// named or not; any other port is another host.
//
// A page that reaches the listener under another name, for example through a name of its own that it points at the
// listener's address (DNS rebinding), is of the same origin as itself to the browser, so the CSRF rule
// ([guardStateChanges]) would let it through: the Host of its requests is the name it chose.
//
// It does not copy the request, so it may sit between the metrics middleware and the mux.
func pinHost(publicURL *url.URL, logger *slog.Logger) func(http.Handler) http.Handler {
	defaultPort, _ := defaultPortOf(publicURL.Scheme) // checkOptions verified that the scheme is HTTP or HTTPS
	publicHost := canonicalHost(publicURL.Host, defaultPort)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if canonicalHost(r.Host, defaultPort) == publicHost || strings.HasPrefix(r.URL.Path, healthPrefix) {
				next.ServeHTTP(w, r)

				return
			}

			logger.InfoContext(r.Context(), "request for another host refused",
				slog.String("host", truncated(r.Host)))
			writeProblem(w, r, http.StatusMisdirectedRequest, codeMisdirectedRequest,
				"This instance answers only at the host of its public URL.")
		})
	}
}

// canonicalHost returns host, a host with an optional port, in lower case and without the port when it is
// defaultPort.
func canonicalHost(host, defaultPort string) string {
	host = strings.ToLower(host)

	name, port, err := net.SplitHostPort(host)
	if err != nil || port != defaultPort {
		return host
	}

	if strings.Contains(name, ":") {
		return "[" + name + "]" // an IPv6 address keeps its brackets
	}

	return name
}

// guardStateChanges enforces the CSRF rule on state-changing requests, that is every method other than GET,
// HEAD and OPTIONS (unknown methods count as state-changing):
//
//   - The request must not come from another site, as [http.CrossOriginProtection] decides it with publicOrigin as
//     its one trusted origin. When the browser sends Sec-Fetch-Site, it must be "same-origin", or "none" for a request
//     the user started directly. Otherwise an Origin header must name the host of the request, which [pinHost] has
//     pinned to the host of the public URL, or be publicOrigin. A request with neither header passes: it does not
//     come from a browser, which sends at least one of them with every state-changing request.
//   - A request with a body must send it as application/json, or as application/octet-stream when takesFile says that
//     it sends a file. A cross-site HTML form can only send form, multipart or plain-text bodies, so this rule alone
//     keeps it from every operation.
//
// It does not copy the request, so it may sit between the metrics middleware and the mux.
func guardStateChanges(
	publicOrigin string, takesFile func(*http.Request) bool, logger *slog.Logger,
) (func(http.Handler) http.Handler, error) {
	protection := http.NewCrossOriginProtection()
	if err := protection.AddTrustedOrigin(publicOrigin); err != nil {
		return nil, fmt.Errorf("trusting the public origin: %w", err)
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if safeMethod(r.Method) {
				next.ServeHTTP(w, r)

				return
			}

			if protection.Check(r) != nil {
				logger.InfoContext(r.Context(), "cross-site request refused",
					slog.String("method", truncated(r.Method)),
					slog.String("sec_fetch_site", truncated(r.Header.Get("Sec-Fetch-Site"))),
					slog.String("origin", truncated(r.Header.Get("Origin"))))
				writeProblem(w, r, http.StatusForbidden, codeCrossSiteRequest,
					"State-changing requests must come from this site.")

				return
			}

			mediaType := mediaTypeJSON
			if takesFile(r) {
				mediaType = mediaTypeFile
			}

			if !hasBodyOf(r, mediaType) {
				writeProblem(w, r, http.StatusUnsupportedMediaType, codeUnsupportedMediaType,
					"The request body must be "+mediaType+".")

				return
			}

			next.ServeHTTP(w, r)
		})
	}, nil
}

// maxLoggedHeaderBytes bounds each client-chosen value in the log of a refused request.
const maxLoggedHeaderBytes = 256

// truncated cuts value to at most [maxLoggedHeaderBytes] bytes, without splitting a character. The client chooses the
// method and both headers, so unbounded they would let it fill the log with whatever it likes, limited only by the
// size of the request header.
func truncated(value string) string {
	if len(value) <= maxLoggedHeaderBytes {
		return value
	}

	cut := maxLoggedHeaderBytes
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}

	return value[:cut]
}

// safeMethod reports whether method is one that must not change state.
func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// fromOwnPage reports whether a page of this instance sent the browser to r, which the browser says with
// Sec-Fetch-Site: same-origin. It is the rule for the one GET that must not be reached from elsewhere, the start of
// linking an identity ([linkedSignInAPI.StartOidc]), and it is stricter than the CSRF rule of [guardStateChanges]:
//
//   - "none" does not pass. A browser sends it for an address the user typed, but also for a link opened from another
//     program, such as a mail client, so it does not show that the user asked for anything here.
//   - A request without the header does not pass either. There is nothing else to go by: a browser sends no Origin
//     with a navigation, and the web app's own pages send no Referer (Referrer-Policy: no-referrer).
func fromOwnPage(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

type ownPageKey struct{}

// tellOwnPage is the [gen.StrictMiddlewareFunc] that hands the result of [fromOwnPage] to the start of a sign-in at a
// provider, which cannot see the request's headers itself.
func tellOwnPage(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	if operationID != operationStartOidc {
		return next
	}

	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		return next(context.WithValue(ctx, ownPageKey{}, fromOwnPage(r)), w, r, request)
	}
}

// startedOnOwnPage reports whether the request of ctx came from a page of this instance, as [fromOwnPage] decides
// it. It reports false for a request that did not pass through [tellOwnPage].
func startedOnOwnPage(ctx context.Context) bool {
	own, ok := ctx.Value(ownPageKey{}).(bool)

	return ok && own
}

// The schemes a public URL may use.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// originOf returns the serialized origin of an absolute HTTP or HTTPS URL, with the host lower-cased and without
// the scheme's default port, which is how browsers send the Origin header. It reports false for any other URL.
// [url.Parse] has already lower-cased the scheme.
func originOf(u *url.URL) (string, bool) {
	defaultPort, known := defaultPortOf(u.Scheme)
	if !known || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return "", false
	}

	host := strings.ToLower(u.Hostname())

	if port := u.Port(); port != "" && port != defaultPort {
		return u.Scheme + "://" + net.JoinHostPort(host, port), true
	}

	if strings.Contains(host, ":") {
		host = "[" + host + "]" // an IPv6 address keeps its brackets
	}

	return u.Scheme + "://" + host, true
}

// defaultPortOf returns the default port of an HTTP or HTTPS scheme and reports false for any other scheme.
func defaultPortOf(scheme string) (string, bool) {
	switch scheme {
	case schemeHTTP:
		return "80", true
	case schemeHTTPS:
		return "443", true
	default:
		return "", false
	}
}

// hasBodyOf reports whether r has no body or declares its body as one of mediaType.
func hasBodyOf(r *http.Request, mediaType string) bool {
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		return r.ContentLength == 0
	}

	declared, _, err := mime.ParseMediaType(contentType)

	return err == nil && declared == mediaType
}

// limitBodies refuses bodies larger than [MaxRequestBodyBytes], or than what maxFile says of a request that sends a
// file, which is 0 for every other: at once when Content-Length announces one, and when the handler reads past the
// limit otherwise (the validator, the generated server or the operation then reports a 413 problem). It replaces the
// body of the request it receives instead of copying the request, so it may sit between the metrics middleware and the
// mux.
func limitBodies(maxFile func(*http.Request) int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			limit := cmp.Or(maxFile(r), MaxRequestBodyBytes)

			if r.ContentLength > limit {
				writeProblem(w, r, http.StatusRequestEntityTooLarge, codeRequestTooLarge, "")

				return
			}

			r.Body = http.MaxBytesReader(w, r.Body, limit)

			next.ServeHTTP(w, r)
		})
	}
}
