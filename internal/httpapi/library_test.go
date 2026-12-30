package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what a user finds through the API, and that another user's library shows nothing of
// itself: 003/FR-018, 003/FR-020, 003/FR-021, 003/FR-025, 003/FR-027, 003/SC-008.

const entriesPath = "/api/v1/library/entries"

// libraryPage is the decoded answer; the results are maps so that a test sees every member.
type libraryPage struct {
	Results      []map[string]any `json:"results"`
	NextCursor   *string          `json:"next_cursor"`
	HasLibraries bool             `json:"has_libraries"`
}

func findEntries(c *testutil.Contract, query url.Values) *http.Response {
	return c.Get(entriesPath + "?" + query.Encode())
}

// findRefused sends a query that the document does not allow, or that the server refuses.
func findRefused(c *testutil.Contract, query url.Values) *http.Response {
	return c.DoInvalid(c.NewRequest(http.MethodGet, entriesPath+"?"+query.Encode(), nil))
}

func entriesFound(t *testing.T, c *testutil.Contract, query url.Values) libraryPage {
	t.Helper()

	resp := findEntries(c, query)
	wantStatus(t, resp, http.StatusOK)

	var page libraryPage
	decodeBody(t, resp, &page)

	return page
}

func titles(page libraryPage) []string {
	found := make([]string, 0, len(page.Results))
	for _, result := range page.Results {
		found = append(found, fmt.Sprint(result["title"]))
	}

	return found
}

func wantTitles(t *testing.T, page libraryPage, want ...string) {
	t.Helper()

	if got := titles(page); !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("titles = %q, want %q", got, want)
	}
}

// storedLibrary stores a library of owner, or a shared one for nil, as if it had been read.
func (a *administration) storedLibrary(t *testing.T, owner *uuid.UUID) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	a.f.exec(t, `INSERT INTO libraries (id, created_at, owner_id, name, kind, path, state, shared_at)
		VALUES ($1::uuid, now(), $2, 'Guitar', 'folder', '/srv/' || $1::text, 'ready', now())`, id, owner)

	return id
}

// storedEntry stores an entry of the owner of the library.
func (a *administration) storedEntry(
	t *testing.T,
	library uuid.UUID,
	kind, person, title, description string,
) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	a.f.exec(t, `INSERT INTO entries (id, owner_id, kind, person, title, description, guessed)
		SELECT $1, owner_id, $3, $4, $5, $6, false FROM libraries WHERE id = $2`,
		id, library, kind, person, title, description)

	return id
}

// storedFile stores a file of the library, of the entry unless that is nil.
func (a *administration) storedFile(t *testing.T, library uuid.UUID, entry *uuid.UUID, kind, path string) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()
	a.f.exec(t, `INSERT INTO files (id, library_id, entry_id, path, size, modified_at, identity, kind, facts_state)
		VALUES ($1, $2, $3, $4, 1, now(), sha256(''), $5, 'read')`, id, library, entry, path, kind)

	return id
}

func TestAUserSearchesAndBrowsesTheirLibrary(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine, shared := w.storedLibrary(t, &memberID), w.storedLibrary(t, nil)

	book := w.storedEntry(t, mine, "book", "Jane Example", "Scales", "How to setup a guitar.")
	notes := w.storedFile(t, mine, &book, "document", "Books/Jane Example - Scales/Notes.pdf")
	tab := w.storedEntry(t, shared, "tab", "", "Blues", "")
	loose := w.storedFile(t, mine, nil, "ebook", "Old stuff/Zebra.epub")

	result := func(entry any, kind, title, person string, guessed, shared bool, reason, file any) map[string]any {
		return map[string]any{
			"entry_id": entry, "kind": kind, "title": title, "person": person, "guessed": guessed, "shared": shared,
			"reason": reason, "file": file,
		}
	}
	bookFound := func(reason, file any) map[string]any {
		return result(book.String(), "book", "Scales", "Jane Example", false, false, reason, file)
	}

	for name, tc := range map[string]struct {
		query url.Values
		want  []map[string]any
	}{
		"browsing": {url.Values{}, []map[string]any{
			result(tab.String(), "tab", "Blues", "", false, true, nil, nil), bookFound(nil, nil),
		}},
		"a blank query": {url.Values{"q": {""}, "kind": {"book"}}, []map[string]any{bookFound(nil, nil)}},
		"a name":        {url.Values{"q": {"scales"}}, []map[string]any{bookFound("name", nil)}},
		"a description": {url.Values{"q": {"setup"}}, []map[string]any{bookFound("description", nil)}},
		"a file": {url.Values{"q": {"notes"}}, []map[string]any{bookFound("file", map[string]any{
			"id": notes.String(), "path": "Books/Jane Example - Scales/Notes.pdf", "kind": "document",
		})}},
		"a file without an entry": {url.Values{"q": {"zebra"}}, []map[string]any{
			result(nil, "book", "Zebra", "", true, false, "file", map[string]any{
				"id": loose.String(), "path": "Old stuff/Zebra.epub", "kind": "ebook",
			}),
		}},
		"another kind":   {url.Values{"q": {"scales"}, "kind": {"tab"}}, []map[string]any{}},
		"nothing there":  {url.Values{"q": {"xylophone"}}, []map[string]any{}},
		"nothing of one": {url.Values{"kind": {"course"}}, []map[string]any{}},
	} {
		page := entriesFound(t, member, tc.query)
		if !reflect.DeepEqual(page.Results, tc.want) || page.NextCursor != nil || !page.HasLibraries {
			t.Errorf("%s: %+v, want %v, no other page and a library", name, page, tc.want)
		}
	}
}

func TestAUserPagesThroughWhatTheyHaveAndWhatTheyFound(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)

	for _, title := range []string{"Etude 1", "Etude 2", "Etude 3"} {
		w.storedEntry(t, mine, "tab", "", title, "")
	}

	for name, query := range map[string]url.Values{"browsing": {}, "searching": {"q": {"etude"}}} {
		query.Set("limit", "2")

		first := entriesFound(t, member, query)
		wantTitles(t, first, "Etude 1", "Etude 2")

		if first.NextCursor == nil {
			t.Fatalf("%s: no cursor of the next page", name)
		}

		query.Set("cursor", *first.NextCursor)

		next := entriesFound(t, member, query)
		wantTitles(t, next, "Etude 3")

		if next.NextCursor != nil {
			t.Errorf("%s: a cursor after the last page: %q", name, *next.NextCursor)
		}
	}
}

func TestAUserIsToldWhatIsWrongWithAQuery(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)

	for field, query := range map[string]url.Values{
		"cursor": {"cursor": {"garbage"}},
		"q":      {"q": {strings.Repeat("é", 201)}},
		"kind":   {"kind": {"other"}},
		"limit":  {"limit": {"201"}},
	} {
		p := wantProblem(t, findRefused(w.admin, query), http.StatusBadRequest, "invalid_request")
		wantFields(t, p, field)
	}

	wantTitles(t, entriesFound(t, w.admin, url.Values{"q": {strings.Repeat("é", 200)}, "limit": {"200"}}))
}

// Another user, an administrator like any other, learns nothing: neither by browsing nor by searching for exactly what
// is there, not even that there is a library.
func TestNobodyFindsAnythingOfAnotherUsersLibrary(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	_, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)
	entry := w.storedEntry(t, mine, "book", "Jane Example", "Scales", "How to setup a guitar.")
	w.storedFile(t, mine, &entry, "document", "Books/Jane Example - Scales/Notes.pdf")
	w.storedFile(t, mine, nil, "ebook", "Old stuff/Zebra.epub")

	for _, query := range []url.Values{
		{},
		{"kind": {"book"}},
		{"q": {"scales"}},
		{"q": {"exmaple"}}, //nolint:misspell // A typing error on purpose.
		{"q": {"setup"}},
		{"q": {"notes"}},
		{"q": {"zebra"}},
	} {
		if page := entriesFound(t, w.admin, query); len(page.Results) != 0 || page.NextCursor != nil ||
			page.HasLibraries {
			t.Errorf("%v: another user is told %+v", query, page)
		}

		wantProblem(t, findEntries(browser(t, w.h), query), http.StatusUnauthorized, "unauthenticated")
	}

	w.storedLibrary(t, nil)

	if page := entriesFound(t, w.admin, url.Values{}); !page.HasLibraries || len(page.Results) != 0 {
		t.Errorf("with a shared library that is empty: %+v, want a library and no result", page)
	}
}

// What a user types, and the cursor that holds a title, are in the address of the request, which is recorded nowhere.
func TestWhatAUserLooksForIsNotRecorded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	w.storedEntry(t, mine, "tab", "", "Quizzaciously", "")
	w.storedEntry(t, mine, "tab", "", "Quizzaciously too", "")

	query := url.Values{"q": {"quizzaciously"}, "limit": {"1"}}
	first := entriesFound(t, w.admin, query)

	if first.NextCursor == nil {
		t.Fatal("no cursor of the next page")
	}

	query.Set("cursor", *first.NextCursor)
	entriesFound(t, w.admin, query)

	query.Set("cursor", *first.NextCursor+"!")
	wantStatus(t, findEntries(w.admin, query), http.StatusBadRequest)
	tooLong := url.Values{"q": {strings.Repeat("quizzaciously ", 20)}}
	wantStatus(t, findRefused(w.admin, tooLong), http.StatusBadRequest)

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE entries RENAME TO gone")
	query.Set("cursor", *first.NextCursor)
	wantStatus(t, findEntries(w.admin, query), http.StatusInternalServerError)

	if !w.h.logs.Contains("operation failed") {
		t.Error("the failure was not logged")
	}

	metrics, err := w.h.metrics.Registry().Gather()
	if err != nil {
		t.Fatalf("gathering the metrics: %v", err)
	}

	recorded := w.h.logs.String() + fmt.Sprint(metrics)
	for _, secret := range []string{"uizzaciously", *first.NextCursor} {
		if strings.Contains(recorded, secret) {
			t.Errorf("%q is in the log or the metrics:\n%s", secret, w.h.logs.String())
		}
	}
}
