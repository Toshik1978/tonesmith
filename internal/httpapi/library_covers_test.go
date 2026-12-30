package httpapi_test

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove how the cover of a book is delivered: only as an image, by what is in it (003/FR-024),
// to nobody else (003/FR-025), and without its name in the log (003/FR-027).

func coverPath(id uuid.UUID) string { return entriesPath + "/" + id.String() + "/cover" }

// bookWithCover stores a book with an EPUB that has this cover, or is no EPUB for none. It returns the entry.
func (a *administration) bookWithCover(t *testing.T, library uuid.UUID, name, cover string) uuid.UUID {
	t.Helper()

	content := "no book"
	if cover != "" {
		content = testutil.EPUB(t, testutil.Book{Cover: cover})
	}

	entry := a.storedEntry(t, library, "book", "", name, "")
	file := a.fileOnDisk(t, library, name+".epub", []byte(content))
	a.f.exec(t, `UPDATE files SET entry_id = $1, kind = 'ebook' WHERE id = $2`, entry, file)

	return entry
}

const (
	jpegStart = "\xff\xd8\xff\xe0"
	pngStart  = "\x89PNG\r\n\x1a\n"
	webpStart = "RIFF\x00\x00\x00\x00WEBPVP8 "
)

func TestACoverIsAnImageByItsFirstBytes(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.libraryOnDisk(t, &w.adminID)

	for name, tc := range map[string]struct{ image, mediaType string }{
		"JPEG":        {jpegStart + "rest", "image/jpeg"},
		"PNG":         {pngStart + "rest", "image/png"},
		"GIF":         {"GIF89a rest", "image/gif"},
		"WebP":        {webpStart + "rest", "image/webp"},
		"SVG":         {`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`, ""},
		"SVG and XML": {`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`, ""},
		"HTML":        {`<!DOCTYPE html><script>alert(1)</script>`, ""},
		"BMP":         {"BM rest", ""},
		"text":        {"text", ""},
		"damaged":     {"", ""},
	} {
		resp := w.admin.Get(coverPath(w.bookWithCover(t, mine, name, tc.image)))

		if tc.mediaType == "" {
			wantProblem(t, resp, http.StatusNotFound, "not_found")

			continue
		}

		wantStatus(t, resp, http.StatusOK)
		wantHeaders(t, resp, map[string]string{
			"Content-Type":                 tc.mediaType,
			"Content-Security-Policy":      "default-src 'none'; media-src 'self'; frame-ancestors 'none'",
			"X-Content-Type-Options":       "nosniff",
			"Cross-Origin-Resource-Policy": "same-origin",
			"Cache-Control":                "private, no-cache",
		})

		if got := string(bodyOf(t, resp)); got != tc.image {
			t.Errorf("%s: the image is %q", name, got)
		}
	}
}

func TestACoverThatTheClientHasIsNotReadAgain(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.libraryOnDisk(t, &w.adminID)
	book := w.bookWithCover(t, mine, "Quizzaciously", pngStart)

	etag := w.admin.Get(coverPath(book)).Header.Get("ETag")
	if len(etag) < 10 || strings.Contains(etag, "uizz") {
		t.Fatalf("ETag = %q", etag)
	}

	// The file goes, so an answer that reads it is a 404.
	if err := os.Remove(w.path(mine.String() + "/Quizzaciously.epub")); err != nil {
		t.Fatal(err)
	}

	for known, status := range map[string]int{
		etag: http.StatusNotModified, "W/" + etag: http.StatusNotModified, `"other", ` + etag: http.StatusNotModified,
		"*": http.StatusNotModified, `"other"`: http.StatusNotFound, "": http.StatusNotFound,
	} {
		req := w.admin.NewRequest(http.MethodGet, coverPath(book), nil)
		if known != "" {
			req.Header.Set("If-None-Match", known)
		}

		resp := w.admin.Do(req)
		if resp.StatusCode != status {
			t.Errorf("with If-None-Match %q the status is %d, want %d", known, resp.StatusCode, status)
		}

		if status == http.StatusNotModified {
			wantHeaders(t, resp, map[string]string{"ETag": etag, "Cache-Control": "private, no-cache"})
		}
	}
}

func TestNoNameOfACoverIsRecorded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	book := w.bookWithCover(t, w.libraryOnDisk(t, &w.adminID), "Quizzaciously", "")

	wantStatus(t, w.admin.Get(coverPath(book)), http.StatusNotFound)

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE files RENAME TO gone")
	wantStatus(t, w.admin.Get(coverPath(book)), http.StatusInternalServerError)

	if logged := w.h.logs.String(); !strings.Contains(logged, "operation failed") ||
		strings.Contains(logged, "uizzaciously") || strings.Contains(logged, w.f.libraryRoot) {
		t.Errorf("the log lacks the failure or names the file or its folder:\n%s", logged)
	}
}

// Another user, an administrator like any other, gets the answer for an entry that does not exist.
func TestNobodyGetsTheCoverOfABookOfAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	members := w.bookWithCover(t, w.libraryOnDisk(t, &memberID), "One", pngStart)
	shared := w.bookWithCover(t, w.libraryOnDisk(t, nil), "One", pngStart)

	wantStatus(t, member.Get(coverPath(members)), http.StatusOK)
	wantStatus(t, member.Get(coverPath(shared)), http.StatusOK)

	others := wantProblem(t, w.admin.Get(coverPath(members)), http.StatusNotFound, "not_found")
	none := wantProblem(t, w.admin.Get(coverPath(uuid.NewV7())), http.StatusNotFound, "not_found")

	if others.Detail != none.Detail {
		t.Errorf(
			"an administrator is told %q about a book of another user, and %q about none",
			others.Detail,
			none.Detail,
		)
	}

	wantProblem(t, browser(t, w.h).Get(coverPath(shared)), http.StatusUnauthorized, "unauthenticated")
}
