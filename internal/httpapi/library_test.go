package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what a user finds through the API, and that another user's library shows nothing of
// itself, and the paper books that a user adds by hand: 003/FR-018, 003/FR-020, 003/FR-021, 003/FR-025, 003/FR-027,
// 003/FR-030, 003/SC-008.

const entriesPath = "/api/v1/library/entries"

// libraryPage is the decoded answer; the results are maps so that a test sees every member.
type libraryPage struct {
	Results      []map[string]any `json:"results"`
	NextCursor   *string          `json:"next_cursor"`
	HasLibraries bool             `json:"has_libraries"`
	Unreachable  []map[string]any `json:"unreachable_libraries"`
}

// readAt is when the stored libraries were read last.
func readAt() time.Time { return time.Date(2026, time.December, 9, 10, 1, 0, 0, time.UTC) }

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
	blues := w.storedFile(t, shared, &tab, "tab", "Songs/Blues.gp")
	loose := w.storedFile(t, mine, nil, "ebook", "Old stuff/Zebra.epub")

	bookFound := func(reason, file any) map[string]any {
		return map[string]any{
			"entry_id": book.String(), "kind": "book", "title": "Scales", "person": "Jane Example", "guessed": false,
			"shared": false, "missing": false, "reason": reason, "file": file, "single_file": nil,
			"songs": []any{},
		}
	}
	tabFound := map[string]any{
		"entry_id": tab.String(), "kind": "tab", "title": "Blues", "person": "", "guessed": false,
		"shared": true, "missing": false, "reason": nil, "file": nil,
		"single_file": map[string]any{"id": blues.String(), "name": "Blues.gp", "opens_as": "download"},
		"songs":       []any{},
	}
	looseFound := map[string]any{
		"entry_id": nil, "kind": "book", "title": "Zebra", "person": "", "guessed": true,
		"shared": false, "missing": false, "reason": "file",
		"file":        map[string]any{"id": loose.String(), "path": "Old stuff/Zebra.epub", "kind": "ebook"},
		"single_file": map[string]any{"id": loose.String(), "name": "Zebra.epub", "opens_as": "download"},
		"songs":       []any{},
	}

	for name, tc := range map[string]struct {
		query url.Values
		want  []map[string]any
	}{
		"browsing":      {url.Values{}, []map[string]any{tabFound, bookFound(nil, nil)}},
		"a blank query": {url.Values{"q": {""}, "kind": {"book"}}, []map[string]any{bookFound(nil, nil)}},
		"a name":        {url.Values{"q": {"scales"}}, []map[string]any{bookFound("name", nil)}},
		"a description": {url.Values{"q": {"setup"}}, []map[string]any{bookFound("description", nil)}},
		"a file": {url.Values{"q": {"notes"}}, []map[string]any{bookFound("file", map[string]any{
			"id": notes.String(), "path": "Books/Jane Example - Scales/Notes.pdf", "kind": "document",
		})}},
		"a file without an entry": {url.Values{"q": {"zebra"}}, []map[string]any{looseFound}},
		"another kind":            {url.Values{"q": {"scales"}, "kind": {"tab"}}, []map[string]any{}},
		"nothing there":           {url.Values{"q": {"xylophone"}}, []map[string]any{}},
		"nothing of one":          {url.Values{"kind": {"course"}}, []map[string]any{}},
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

// A user is told which of the libraries that they see cannot be reached, their own and the shared ones (003/FR-009). It
// is not told where these are, and another user, an administrator like any other, learns nothing of a private one.
func TestAUserIsToldWhichLibrariesCannotBeReached(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine, shared := w.storedLibrary(t, &memberID), w.storedLibrary(t, nil)
	entry := w.storedEntry(t, mine, "tab", "", "Blues", "")
	w.storedFile(t, mine, &entry, "tab", "Songs/Blues.gp")
	w.f.exec(t, `UPDATE libraries SET name = 'mine' WHERE id = $1`, mine)
	w.f.exec(t, `UPDATE libraries SET name = 'Everyone' WHERE id = $1`, shared)

	want := func(c *testutil.Contract, want ...map[string]any) {
		t.Helper()

		got := entriesFound(t, c, url.Values{"q": {"zither"}}).Unreachable
		if !reflect.DeepEqual(got, append([]map[string]any{}, want...)) {
			t.Errorf("unreachable libraries = %v, want %v", got, want)
		}
	}
	ofEveryone := map[string]any{"name": "Everyone", "last_read_at": nil}

	want(member)
	w.f.exec(t, `UPDATE libraries SET state = 'unreachable', last_read_at = $2 WHERE id = $1`, mine, readAt())
	want(member, map[string]any{"name": "mine", "last_read_at": "2026-12-09T10:01:00Z"})
	want(w.admin)
	w.f.exec(t, `UPDATE libraries SET state = 'unreachable' WHERE id = $1`, shared)
	want(member, ofEveryone, map[string]any{"name": "mine", "last_read_at": "2026-12-09T10:01:00Z"})
	want(w.admin, ofEveryone)

	wantMissing := func(want bool) {
		t.Helper()

		page := entriesFound(t, member, url.Values{})
		if len(page.Results) != 1 || page.Results[0]["missing"] != want {
			t.Errorf("results = %v, want one with missing = %t", page.Results, want)
		}
	}

	// No file is missing by that.
	wantMissing(false)
	w.f.exec(t, `UPDATE files SET missing_since = $1`, readAt())
	wantMissing(true)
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

func TestAUserOpensAnEntryWithItsFiles(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)
	book := w.storedEntry(t, mine, "book", "Jane Example", "Scales", "How to setup a guitar.")
	tab := w.storedFile(t, mine, &book, "tab", "Books/Jane Example - Scales/Disc/1.gp")
	pdf := w.storedFile(t, mine, &book, "document", "Books/Jane Example - Scales/Scales.pdf")
	w.f.exec(t, `UPDATE files SET title = 'Warm-up', tuning = 'Drop D', size = 5000000000, missing_since = now()
		WHERE id = $1`, tab)
	w.f.exec(t, `UPDATE files SET missing_since = $1 WHERE missing_since IS NOT NULL`, readAt())
	w.f.exec(t, `UPDATE libraries SET state = 'unreachable', last_read_at = $1`, readAt())

	// The whole answer, so that neither the owner nor the place on the server is in it.
	resp := member.Get(entriesPath + "/" + book.String())
	wantStatus(t, resp, http.StatusOK)

	var got map[string]any
	decodeBody(t, resp, &got)

	want := map[string]any{
		"read": map[string]any{
			"kind": "book", "title": "Scales", "person": "Jane Example", "description": "How to setup a guitar.",
		},
		"corrected":   []any{},
		"id":          book.String(),
		"kind":        "book",
		"title":       "Scales",
		"person":      "Jane Example",
		"description": "How to setup a guitar.",
		"guessed":     false,
		"shared":      false,
		"by_hand":     false,
		"paper":       false,
		"own_paper":   false,
		"songs":       []any{},
		"unreachable_libraries": []any{
			map[string]any{"name": "Guitar", "last_read_at": "2026-12-09T10:01:00Z"},
		},
		"folders": []any{
			map[string]any{
				"library": "Guitar", "library_id": mine.String(), "path": "",
				"path_in_library": "Books/Jane Example - Scales", "files": []any{
					map[string]any{
						"id":      pdf.String(),
						"name":    "Scales.pdf",
						"kind":    "document",
						"size":    1.0,
						"title":   "",
						"tuning":  "",
						"missing": false, "missing_since": nil,
						"reads_book": true,
						"opens_as":   "pdf",
					},
				},
				"places": []any{map[string]any{
					"path": "Books/Jane Example - Scales", "file_kind": nil, "makes_entry": true, "decision": nil,
				}},
			},
			map[string]any{
				"library": "Guitar", "library_id": mine.String(), "path": "Disc",
				"path_in_library": "Books/Jane Example - Scales/Disc", "files": []any{
					map[string]any{
						"id":      tab.String(),
						"name":    "1.gp",
						"kind":    "tab",
						"size":    5e9,
						"title":   "Warm-up",
						"tuning":  "Drop D",
						"missing": true, "missing_since": "2026-12-09T10:01:00Z",
						"reads_book": false,
						"opens_as":   "download",
					},
				},
				"places": []any{map[string]any{
					"path": "Books/Jane Example - Scales/Disc", "file_kind": nil, "makes_entry": false, "decision": nil,
				}},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the entry is %v, want %v", got, want)
	}
}

// Another user, an administrator like any other, gets the answer for an entry that does not exist.
func TestNobodyOpensAnEntryOfAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	membersEntry := w.storedEntry(t, w.storedLibrary(t, &memberID), "tab", "", "Blues", "")
	adminsEntry := w.storedEntry(t, w.storedLibrary(t, &w.adminID), "tab", "", "Blues", "")
	shared := w.storedEntry(t, w.storedLibrary(t, nil), "tab", "", "Blues", "")

	for name, tc := range map[string]struct {
		client *testutil.Contract
		others uuid.UUID
	}{
		"a user": {member, adminsEntry}, "an administrator": {w.admin, membersEntry},
	} {
		others := wantProblem(t, tc.client.Get(entriesPath+"/"+tc.others.String()), http.StatusNotFound, "not_found")
		none := wantProblem(t, tc.client.Get(entriesPath+"/"+uuid.NewV7().String()), http.StatusNotFound, "not_found")

		if others.Detail != none.Detail {
			t.Errorf(
				"%s is told %q about an entry of another user, and %q about none",
				name,
				others.Detail,
				none.Detail,
			)
		}

		wantStatus(t, tc.client.Get(entriesPath+"/"+shared.String()), http.StatusOK)
	}

	wantProblem(t, browser(t, w.h).Get(entriesPath+"/"+shared.String()), http.StatusUnauthorized, "unauthenticated")
}

func TestTheNamesOfTheFilesOfAnEntryAreNotRecorded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.storedLibrary(t, &w.adminID)
	entry := w.storedEntry(t, mine, "tab", "", "Quizzaciously", "")
	w.storedFile(t, mine, &entry, "tab", "Songs/Quizzaciously.gp")
	wantStatus(t, w.admin.Get(entriesPath+"/"+entry.String()), http.StatusOK)

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE files RENAME TO gone")
	wantStatus(t, w.admin.Get(entriesPath+"/"+entry.String()), http.StatusInternalServerError)

	if logs := w.h.logs.String(); !strings.Contains(logs, "operation failed") ||
		strings.Contains(logs, "uizzaciously") {
		t.Errorf("the log lacks the failure or has the name of a file:\n%s", logs)
	}
}

func addBook(c *testutil.Contract, book map[string]any) *http.Response {
	return c.JSON(http.MethodPost, entriesPath, book)
}

func changeEntry(c *testutil.Contract, id string, change map[string]any) *http.Response {
	return c.JSON(http.MethodPatch, entriesPath+"/"+id, change)
}

func deleteEntry(c *testutil.Contract, id string) *http.Response {
	return c.JSON(http.MethodDelete, entriesPath+"/"+id, nil)
}

// wantEntry checks the status of resp and returns the entry in it; a map, so that a test sees every member.
func wantEntry(t *testing.T, resp *http.Response, status int) map[string]any {
	t.Helper()
	wantStatus(t, resp, status)

	var entry map[string]any
	decodeBody(t, resp, &entry)

	return entry
}

func TestAUserAddsChangesAndDeletesAPaperBook(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, _ := w.join(t, memberEmail)

	added := wantEntry(t, addBook(member, map[string]any{
		"title": " Scales ", "person": "Jane Example", "description": "First line\nSecond line",
	}), http.StatusCreated)
	id := fmt.Sprint(added["id"])
	want := map[string]any{
		"id":                    id,
		"kind":                  "book",
		"title":                 "Scales",
		"person":                "Jane Example",
		"description":           "First line\nSecond line",
		"guessed":               false,
		"shared":                false,
		"by_hand":               true,
		"paper":                 true,
		"own_paper":             true,
		"folders":               []any{},
		"unreachable_libraries": []any{},
		"corrected":             []any{},
		"songs":                 []any{},
		"read": map[string]any{
			"kind": "book", "title": "Scales", "person": "Jane Example", "description": "First line\nSecond line",
		},
	}

	if !reflect.DeepEqual(added, want) {
		t.Errorf("added %v, want %v", added, want)
	}

	if page := entriesFound(t, member, url.Values{"q": {"second"}}); page.HasLibraries || len(page.Results) != 1 {
		t.Errorf("found %+v, want the book and no library", page)
	}

	want["person"], want["own_paper"] = "", false
	want["read"] = map[string]any{
		"kind": "book", "title": "Scales", "person": "", "description": "First line\nSecond line",
	}
	changed := wantEntry(t, changeEntry(member, id, map[string]any{"person": "", "own_paper": false}), http.StatusOK)

	if !reflect.DeepEqual(changed, want) {
		t.Errorf("changed to %v, want %v", changed, want)
	}

	if got := wantEntry(t, member.Get(entriesPath+"/"+id), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("after the change it is %v, want %v", got, want)
	}

	wantStatus(t, deleteEntry(member, id), http.StatusNoContent)
	wantProblem(t, member.Get(entriesPath+"/"+id), http.StatusNotFound, "not_found")

	// The title is enough.
	wantEntry(t, addBook(member, map[string]any{"title": "Scales"}), http.StatusCreated)
}

func TestAUserIsToldWhatIsWrongWithABook(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	id := fmt.Sprint(wantEntry(t, addBook(w.admin, map[string]any{"title": "Scales"}), http.StatusCreated)["id"])

	for name, book := range map[string]map[string]any{
		"title":       {"title": "  "},
		"person":      {"title": "Scales", "person": "Jane\x1b"},
		"description": {"title": "Scales", "description": "a\x00b"},
	} {
		for _, resp := range []*http.Response{addBook(w.admin, book), changeEntry(w.admin, id, book)} {
			p := wantProblem(t, resp, http.StatusUnprocessableEntity, "invalid_entry")
			wantFields(t, p, name)
		}
	}

	// The limits of the document and those of the domain are the same.
	for name, book := range map[string]map[string]any{
		"title":       {"title": strings.Repeat("é", 301)},
		"person":      {"title": "Scales", "person": strings.Repeat("é", 301)},
		"description": {"title": "Scales", "description": strings.Repeat("é", 5001)},
	} {
		body, err := json.Marshal(book)
		if err != nil {
			t.Fatalf("encoding a book: %v", err)
		}

		for method, path := range map[string]string{
			http.MethodPost: entriesPath, http.MethodPatch: entriesPath + "/" + id,
		} {
			req := w.admin.NewRequest(method, path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			wantFields(t, wantProblem(t, w.admin.DoInvalid(req), http.StatusBadRequest, "invalid_request"), name)
		}
	}

	wantStatus(t, addBook(w.admin, map[string]any{
		"title": strings.Repeat("é", 300), "person": strings.Repeat("é", 300), "description": strings.Repeat("é", 5000),
	}), http.StatusCreated)
}

// Another user, an administrator like any other, gets the answer for an entry that does not exist, and a shared entry
// is only for administrators to change. One with a file that is there is not deleted.
func TestNobodyChangesAnEntryThatIsNotTheirs(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	private := wantEntry(t, addBook(member, map[string]any{"title": "Scales"}), http.StatusCreated)
	w.storedEntry(t, w.storedLibrary(t, &memberID), "book", "", "Chords", "")
	shared := w.storedEntry(t, w.storedLibrary(t, nil), "book", "", "Blues", "")

	for name, tc := range map[string]struct {
		client *testutil.Contract
		id     string
		status int
		code   string
	}{
		"another user's": {w.admin, fmt.Sprint(private["id"]), http.StatusNotFound, "not_found"},
		"none":           {w.admin, uuid.NewV7().String(), http.StatusNotFound, "not_found"},
		"shared":         {member, shared.String(), http.StatusForbidden, "forbidden"},
		"signed out": {
			browser(t, w.h), fmt.Sprint(private["id"]), http.StatusUnauthorized, "unauthenticated",
		},
	} {
		t.Log(name)
		wantProblem(t, changeEntry(tc.client, tc.id, map[string]any{"title": "Mine"}), tc.status, tc.code)
		wantProblem(t, deleteEntry(tc.client, tc.id), tc.status, tc.code)
	}

	wantProblem(t, addBook(browser(t, w.h), map[string]any{"title": "Mine"}), http.StatusUnauthorized,
		"unauthenticated")

	got := wantEntry(t, member.Get(entriesPath+"/"+fmt.Sprint(private["id"])), http.StatusOK)
	if !reflect.DeepEqual(got, private) {
		t.Errorf("the book is now %v, want %v", got, private)
	}

	wantTitles(t, entriesFound(t, member, url.Values{}), "Blues", "Chords", "Scales")
	wantTitles(t, entriesFound(t, member, url.Values{"shared": {"true"}}), "Blues")
	wantTitles(t, entriesFound(t, member, url.Values{"shared": {"false"}}), "Chords", "Scales")
}

// Null takes a correction back, a field that is left out stays, and an entry goes when its files are gone.
func TestAUserCorrectsAnEntryAndDeletesIt(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.storedLibrary(t, &memberID)
	entry := w.storedEntry(t, mine, "tab", "Jane Example", "Blues", "Read")
	w.storedFile(t, mine, &entry, "tab", "Songs/Jane Example/Blues.gp")

	for _, tc := range []struct {
		change map[string]any
		want   map[string]any // of the answer
	}{
		{
			map[string]any{"kind": "document", "title": " Mine ", "person": "", "description": "Words"},
			map[string]any{
				"kind": "document", "title": "Mine", "person": "", "description": "Words",
				"corrected": []any{"kind", "title", "person", "description"},
			},
		},
		{
			map[string]any{"kind": nil, "title": nil},
			map[string]any{
				"kind": "tab", "title": "Blues", "person": "", "corrected": []any{"person", "description"},
			},
		},
		{
			map[string]any{"person": nil, "description": nil},
			map[string]any{"person": "Jane Example", "description": "Read", "corrected": []any{}},
		},
	} {
		got := wantEntry(t, changeEntry(member, entry.String(), tc.change), http.StatusOK)
		for field, want := range tc.want {
			if !reflect.DeepEqual(got[field], want) {
				t.Errorf("after %v the %s is %v, want %v", tc.change, field, got[field], want)
			}
		}
	}

	wantProblem(t, changeEntry(member, entry.String(), map[string]any{"own_paper": true}), http.StatusConflict,
		"entry_not_changeable")
	wantProblem(t, deleteEntry(member, entry.String()), http.StatusConflict, "entry_not_changeable")
	w.f.exec(t, `UPDATE files SET missing_since = now()`)
	wantStatus(t, deleteEntry(member, entry.String()), http.StatusNoContent)
	wantProblem(t, member.Get(entriesPath+"/"+entry.String()), http.StatusNotFound, "not_found")
}

func TestWhatAUserWritesAboutABookIsNotRecorded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	book := map[string]any{
		"title": "Quizzaciously", "person": "Quizzaciously", "description": "Quizzaciously",
	}
	id := fmt.Sprint(wantEntry(t, addBook(w.admin, book), http.StatusCreated)["id"])
	wantStatus(t, changeEntry(w.admin, id, book), http.StatusOK)

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE entries RENAME TO gone")
	wantStatus(t, addBook(w.admin, book), http.StatusInternalServerError)

	if logs := w.h.logs.String(); !strings.Contains(logs, "operation failed") ||
		strings.Contains(logs, "uizzaciously") {
		t.Errorf("the log lacks the failure or has what the user wrote:\n%s", logs)
	}
}
