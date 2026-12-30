package httpapi_test

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove how a file of a library is delivered: with ranges, so that a player can jump
// (003/FR-022), byte for byte (003/FR-023), without a way to run script (003/FR-024), to nobody else (003/FR-025,
// 003/SC-008) and without its name in the log (003/FR-027).

func contentPath(id uuid.UUID) string { return "/api/v1/library/files/" + id.String() + "/content" }

// libraryOnDisk stores a library of owner, or a shared one for nil, whose folder is there.
func (a *administration) libraryOnDisk(t *testing.T, owner *uuid.UUID) uuid.UUID {
	t.Helper()

	id := a.storedLibrary(t, owner)
	a.f.exec(t, `UPDATE libraries SET path = $1 WHERE id = $2`, a.path(id.String()), id)

	return id
}

// fileOnDisk stores a file without an entry and writes it into the folder of the library.
func (a *administration) fileOnDisk(t *testing.T, library uuid.UUID, name string, content []byte) uuid.UUID {
	t.Helper()

	file := a.path(filepath.Join(library.String(), name))
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(file, content, 0o600); err != nil {
		t.Fatal(err)
	}

	return a.storedFile(t, library, nil, "other", name)
}

func bodyOf(t *testing.T, resp *http.Response) []byte {
	t.Helper()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return body
}

func wantHeaders(t *testing.T, resp *http.Response, want map[string]string) {
	t.Helper()

	for name, value := range want {
		if got := resp.Header.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

func TestAFileIsDeliveredByteForByteAndInRanges(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)

	content := make([]byte, 100_000)
	for i := range content {
		content[i] = byte(i % 251)
	}

	mine := w.libraryOnDisk(t, &memberID)
	id := w.fileOnDisk(t, mine, "Tracks/One.mp3", content)
	changed := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	if err := os.Chtimes(w.path(mine.String()+"/Tracks/One.mp3"), changed, changed); err != nil {
		t.Fatal(err)
	}

	const lastModified = "Wed, 04 Mar 2026 05:06:07 GMT"

	for name, tc := range map[string]struct {
		headers map[string]string
		status  int
		body    []byte
		span    string // Content-Range
	}{
		"all of it":     {nil, http.StatusOK, content, ""},
		"the middle":    {map[string]string{"Range": "bytes=500-1499"}, http.StatusPartialContent, content[500:1500], "bytes 500-1499/100000"},
		"from there":    {map[string]string{"Range": "bytes=70000-"}, http.StatusPartialContent, content[70000:], "bytes 70000-99999/100000"},
		"the end":       {map[string]string{"Range": "bytes=-10"}, http.StatusPartialContent, content[99990:], "bytes 99990-99999/100000"},
		"several":       {map[string]string{"Range": "bytes=0-1,5-6"}, http.StatusOK, content, ""},
		"unchanged":     {map[string]string{"If-Modified-Since": lastModified}, http.StatusNotModified, nil, ""},
		"still so":      {map[string]string{"Range": "bytes=0-1", "If-Range": lastModified}, http.StatusPartialContent, content[:2], "bytes 0-1/100000"},
		"changed":       {map[string]string{"Range": "bytes=0-1", "If-Range": "Tue, 03 Mar 2026 05:06:07 GMT"}, http.StatusOK, content, ""},
		"after its end": {map[string]string{"Range": "bytes=100000-"}, http.StatusRequestedRangeNotSatisfiable, []byte("invalid range: failed to overlap\n"), "bytes */100000"},
	} {
		req := member.NewRequest(http.MethodGet, contentPath(id), nil)
		for header, value := range tc.headers {
			req.Header.Set(header, value)
		}

		resp := member.Do(req)
		if resp.StatusCode != tc.status || resp.Header.Get("Content-Range") != tc.span {
			t.Errorf("%s: %d of %q, want %d of %q",
				name, resp.StatusCode, resp.Header.Get("Content-Range"), tc.status, tc.span)
		}

		if got := bodyOf(t, resp); !bytes.Equal(got, tc.body) {
			t.Errorf("%s: %d bytes that are not the %d expected", name, len(got), len(tc.body))
		}

		if tc.status != http.StatusRequestedRangeNotSatisfiable {
			wantHeaders(t, resp, map[string]string{
				"Cache-Control": "private, no-cache", "Last-Modified": lastModified,
			})
		}
	}
}

// opensAsOf is what the app is to do with a file of this media type.
func opensAsOf(mediaType string) string {
	switch mediaType {
	case "application/octet-stream":
		return "download"
	case "application/pdf":
		return "pdf"
	default:
		top, _, _ := strings.Cut(mediaType, "/")

		return top // audio or video
	}
}

// filesOpenAs returns what the answer for an entry says of its files, by name.
func filesOpenAs(t *testing.T, c *testutil.Contract, id uuid.UUID) map[string]string {
	t.Helper()

	var entry struct {
		Folders []struct {
			Files []struct {
				Name    string `json:"name"`
				OpensAs string `json:"opens_as"`
			} `json:"files"`
		} `json:"folders"`
	}

	decodeBody(t, c.Get(entriesPath+"/"+id.String()), &entry)

	files := make(map[string]string)

	for _, folder := range entry.Folders {
		for _, file := range folder.Files {
			files[file.Name] = file.OpensAs
		}
	}

	return files
}

// Only what is on the list is shown, by the ending of the name, and an entry says the same of its files. The files here
// hold a page with a script.
func TestOnlyWhatRunsNoScriptIsShownInTheBrowser(t *testing.T) {
	t.Parallel()

	const attachment = "application/octet-stream"

	page := []byte("<!DOCTYPE html><html><script>alert(1)</script></html>")
	w := newAdministration(t)
	mine := w.libraryOnDisk(t, &w.adminID)
	course := w.storedEntry(t, mine, "course", "", "Scales", "")
	opensAs := make(map[string]string)

	for name, mediaType := range map[string]string{
		"a.pdf": "application/pdf", "b.PDF": "application/pdf", "a.mp3": "audio/mpeg", "a.m4a": "audio/mp4",
		"a.aac": "audio/aac", "a.ogg": "audio/ogg", "a.opus": "audio/ogg", "a.flac": "audio/flac",
		"a.wav": "audio/wav", "a.mp4": "video/mp4", "a.m4v": "video/mp4", "a.webm": "video/webm",
		"a.mov": "video/quicktime",

		"a.html": attachment, "a.htm": attachment, "a.xhtml": attachment, "a.svg": attachment, "a.xml": attachment,
		"a.musicxml": attachment, "a.js": attachment, "a.txt": attachment, "a.png": attachment, "a.epub": attachment,
		"a.gp": attachment, "a.wma": attachment, "a.avi": attachment, "a.pdf.html": attachment, "pdf": attachment,
	} {
		id := w.fileOnDisk(t, mine, name, page)
		w.f.exec(t, `UPDATE files SET entry_id = $1 WHERE id = $2`, course, id)
		opensAs[name] = opensAsOf(mediaType)

		for _, download := range []bool{false, true} {
			shown := mediaType != attachment && !download
			want := map[string]string{
				"Content-Type":                 attachment,
				"Content-Disposition":          "attachment; filename*=UTF-8''" + name,
				"Content-Security-Policy":      "default-src 'none'; media-src 'self'; frame-ancestors 'none'",
				"X-Content-Type-Options":       "nosniff",
				"X-Frame-Options":              "DENY",
				"Referrer-Policy":              "no-referrer",
				"Cross-Origin-Resource-Policy": "same-origin",
			}

			if shown {
				want["Content-Type"], want["Content-Disposition"] = mediaType, "inline; filename*=UTF-8''"+name
			}

			resp := w.admin.Get(contentPath(id) + "?download=" + strconv.FormatBool(download))
			wantStatus(t, resp, http.StatusOK)
			wantHeaders(t, resp, want)

			if got := bodyOf(t, resp); !bytes.Equal(got, page) {
				t.Errorf("%s: the content is %q", name, got)
			}
		}
	}

	got := filesOpenAs(t, w.admin, course)
	if !maps.Equal(got, opensAs) {
		t.Errorf("the files open as %v, want %v", got, opensAs)
	}
}

func TestTheNameOfADownloadArrivesWhole(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.libraryOnDisk(t, &w.adminID)

	for _, name := range []string{
		"Übung für Anfänger.gp", "Гаммы.gp", "Κλίμακες.gp", "🎸.gp", `"Loud"; quiet.gp`, "100%41.gp", "a+b=c & 'd' (e)*.gp",
		`back\slash.gp`, "two\nlines.gp", ".gp",
	} {
		id := w.fileOnDisk(t, mine, "Songs/"+name, nil)
		disposition := w.admin.Get(contentPath(id)).Header.Get("Content-Disposition")

		encoded, found := strings.CutPrefix(disposition, "attachment; filename*=UTF-8''")
		if !found || !regexp.MustCompile(`^[\w.~%-]+$`).MatchString(encoded) {
			t.Errorf("%q: the header is %q", name, disposition)
		}

		if got, err := url.PathUnescape(encoded); err != nil || got != name {
			t.Errorf("%q arrives as %q, %v", name, got, err)
		}
	}
}

// Another user, an administrator like any other, gets the answer for a file that does not exist.
func TestNobodyOpensAFileOfAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	members := w.fileOnDisk(t, w.libraryOnDisk(t, &memberID), "One.gp", nil)
	admins := w.fileOnDisk(t, w.libraryOnDisk(t, &w.adminID), "One.gp", nil)
	shared := w.fileOnDisk(t, w.libraryOnDisk(t, nil), "One.gp", nil)

	for name, tc := range map[string]struct {
		client *testutil.Contract
		others uuid.UUID
	}{
		"a user": {member, admins}, "an administrator": {w.admin, members},
	} {
		others := wantProblem(t, tc.client.Get(contentPath(tc.others)), http.StatusNotFound, "not_found")
		none := wantProblem(t, tc.client.Get(contentPath(uuid.NewV7())), http.StatusNotFound, "not_found")

		if others.Detail != none.Detail {
			t.Errorf("%s is told %q about a file of another user, and %q about none", name, others.Detail, none.Detail)
		}

		wantStatus(t, tc.client.Get(contentPath(shared)), http.StatusOK)
	}

	wantProblem(t, browser(t, w.h).Get(contentPath(shared)), http.StatusUnauthorized, "unauthenticated")
}

func TestAFileThatIsNotThereHasACodeOfItsOwnAndNoNameIsRecorded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.libraryOnDisk(t, &w.adminID)
	there := w.fileOnDisk(t, mine, "Quizzaciously.mp3", []byte("content"))
	gone := w.storedFile(t, mine, nil, "track", "Quizzaciously too.mp3")
	unreachable := w.storedFile(t, w.storedLibrary(t, &w.adminID), nil, "track", "Quizzaciously.mp3")

	wantStatus(t, w.admin.Get(contentPath(there)), http.StatusOK)

	for _, id := range []uuid.UUID{gone, unreachable} {
		p := wantProblem(t, w.admin.Get(contentPath(id)), http.StatusNotFound, "file_missing")
		if strings.Contains(p.Detail, "uizzaciously") || strings.Contains(p.Detail, "/") {
			t.Errorf("the problem names the file or its folder: %q", p.Detail)
		}
	}

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE files RENAME TO gone")
	wantStatus(t, w.admin.Get(contentPath(there)), http.StatusInternalServerError)

	metrics, err := w.h.metrics.Registry().Gather()
	if err != nil {
		t.Fatalf("gathering the metrics: %v", err)
	}

	if recorded := w.h.logs.String() + fmt.Sprint(metrics); !strings.Contains(recorded, "operation failed") ||
		strings.Contains(recorded, "uizzaciously") || strings.Contains(recorded, w.f.libraryRoot) {
		t.Errorf("the log lacks the failure or names the file or its folder:\n%s", w.h.logs.String())
	}
}
