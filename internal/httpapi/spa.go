package httpapi

import (
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const (
	// spaIndex is the entry document of the web app, served for every path that is not a file and whose last segment
	// has no file extension.
	spaIndex = "index.html"
	// assetsPrefix is the path prefix of the build output whose file names carry a content hash.
	assetsPrefix = "/assets/"

	// cacheImmutable lets browsers keep a content-hashed file for a year without asking again.
	cacheImmutable = "public, max-age=31536000, immutable"
	// cacheRevalidate lets browsers keep a file but makes them check that it is still current before every use, so
	// a new release is picked up at once.
	cacheRevalidate = "no-cache"
)

// spa serves a built single-page web app: files by their path, and its entry document for every other path without
// a file extension in its last segment, so that deep links work after a reload.
type spa struct {
	files fs.FS
}

// newSPA returns the handler that serves the web app in files, whose root holds index.html.
func newSPA(files fs.FS) http.Handler {
	return spa{files: files}
}

// ServeHTTP serves a file of the web app, or its entry document. Only GET and HEAD are served. A path under
// /assets/ that is no file gets a 404 problem instead of the entry document: a stale reference to a replaced,
// content-hashed file must fail loudly, not hand the browser HTML where it expects a script. So does a path whose
// last segment has a file extension, such as a missing icon: a browser that asks for an image or a script must not
// be handed HTML either. Only the paths of the app itself have no extension.
func (s spa) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case isBackendPath(r.URL.Path):
		notFound(w, r)

		return
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		w.Header().Set("Allow", "GET, HEAD")
		writeProblem(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "")

		return
	}

	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if hasHiddenSegment(name) {
		notFound(w, r)

		return
	}

	if name != "" && s.serveFile(w, r, name) {
		return
	}

	if strings.HasPrefix(r.URL.Path, assetsPrefix) || path.Ext(name) != "" || !s.serveFile(w, r, spaIndex) {
		notFound(w, r)
	}
}

// serveFile sends the regular file name, with the cache policy of its place, and reports whether there is one.
func (s spa) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	file, err := s.files.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}

	// The files of the embedded build seek; one that cannot is not served rather than read whole into memory.
	content, ok := file.(io.ReadSeeker)
	if !ok {
		return false
	}

	header := w.Header()
	header.Set("Cache-Control", cacheFor(name))

	if contentType := contentTypeOf(name); contentType != "" {
		header.Set("Content-Type", contentType)
	}

	http.ServeContent(w, r, name, info.ModTime(), content)

	return true
}

// cacheFor returns the Cache-Control value for the file name: files under assets/ have a content hash in their
// name, so they never change; every other file, including the entry document, must be revalidated.
func cacheFor(name string) string {
	if strings.HasPrefix("/"+name, assetsPrefix) {
		return cacheImmutable
	}

	return cacheRevalidate
}

// contentTypeOf returns the media type for the file name if it is one that a web build contains and the system's
// media type registry may lack or name differently, or "" to let [http.ServeContent] choose from the registry and the
// content. The released image has no registry at all, and a machine that has one may call an icon
// image/vnd.microsoft.icon, so every type of the files of web/public is fixed here: the service answers the same
// wherever it runs.
func contentTypeOf(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ico":
		return "image/x-icon"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".webmanifest":
		return "application/manifest+json"
	default:
		return ""
	}
}

// isBackendPath reports whether p is, or is under, one of the path prefixes that belong to the server, not to the
// web app.
func isBackendPath(p string) bool {
	// Never fall back for these: an unknown one is a 404 problem, not an HTML page that a client would take for an
	// answer. Known paths under them are routed to their operations before the web app is consulted.
	for _, prefix := range [...]string{"/api", "/auth", "/healthz", "/metrics"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}

	return false
}

// hasHiddenSegment reports whether a segment of the cleaned path name starts with a dot, such as a .gitkeep
// placeholder in the build output.
func hasHiddenSegment(name string) bool {
	for segment := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}

	return false
}
