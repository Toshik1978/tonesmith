package httpapi_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a file reaches a song through the API, whole (004/FR-018, 004/FR-019, 004/FR-022),
// that every refusal is told and leaves nothing (004/FR-021, 004/FR-023), that nobody else can add one (004/SC-007),
// that no log names it (004/FR-026), and that only one other operation takes a file.

const fileContent = "six strings"

func filesPath(song string, library uuid.UUID, name string) string {
	return songsPath + "/" + song + "/files?" +
		url.Values{"library_id": {library.String()}, "name": {name}}.Encode()
}

func fileRequest(c *testutil.Contract, song string, library uuid.UUID, name string, body io.Reader) *http.Request {
	req := c.NewRequest(http.MethodPost, filesPath(song, library, name), body)
	req.Header.Set("Content-Type", "application/octet-stream")

	return req
}

func addFile(c *testutil.Contract, song string, library uuid.UUID, name, content string) *http.Response {
	return c.Do(fileRequest(c, song, library, name, strings.NewReader(content)))
}

// acceptingLibrary stores a library of owner that accepts files, whose folder is there.
func (a *administration) acceptingLibrary(t *testing.T, owner uuid.UUID) uuid.UUID {
	t.Helper()

	id := a.libraryOnDisk(t, &owner)
	a.f.exec(t, `UPDATE libraries SET accepts_files = true, shared_at = NULL WHERE id = $1`, id)

	if err := os.Mkdir(a.path(id.String()), 0o750); err != nil {
		t.Fatal(err)
	}

	return id
}

func newSong(t *testing.T, c *testutil.Contract, artist, title string) string {
	t.Helper()

	made := songAnswered(t, makeSong(c, map[string]any{"title": title, "artist": artist}), http.StatusCreated)

	return fmt.Sprint(made["id"])
}

// onDisk returns the paths of everything below the folder of the libraries.
func (a *administration) onDisk(t *testing.T) []string {
	t.Helper()

	var paths []string

	err := filepath.WalkDir(a.f.libraryRoot, func(path string, _ fs.DirEntry, err error) error {
		paths = append(paths, strings.TrimPrefix(path, a.f.libraryRoot))

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return paths
}

func TestAUserAddsAFileToASong(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	mine := w.acceptingLibrary(t, memberID)
	id := newSong(t, member, "Ann Example", "Old Tune")

	song := songAnswered(t, addFile(member, id, mine, "solo.gp", fileContent), http.StatusCreated)

	entries, ok := song["entries"].([]any)
	if !ok || len(entries) != 1 {
		t.Fatalf("entries = %v, want one", song["entries"])
	}

	entry := fmt.Sprint(entries[0])
	for _, want := range []string{"file_name:solo.gp", "automatic:false", " kind:tab"} {
		if !strings.Contains(entry, want) {
			t.Errorf("entry = %s, want %s in it", entry, want)
		}
	}

	if again := decodedSongs(t, member.Get(songsPath+"/"+id)); !reflect.DeepEqual(again, song) {
		t.Errorf("the song is %v, want it as it was answered: %v", again, song)
	}

	written, err := os.ReadFile(w.path(mine.String() + "/Songs/Ann Example/Old Tune/solo.gp"))
	if err != nil || string(written) != fileContent {
		t.Errorf("the file has %q, %v, want %q", written, err, fileContent)
	}
}

// Whoever may add files is told where to, with the songs and with each song that has an artist.
func TestAUserIsToldWhereFilesCanBeAdded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	addTo := []any{map[string]any{"id": w.acceptingLibrary(t, memberID).String(), "name": "Guitar"}}

	id := newSong(t, member, "Ann Example", "Old Tune")
	if got := decodedSongs(t, member.Get(songsPath+"/"+id))["add_to"]; !reflect.DeepEqual(got, addTo) {
		t.Errorf("add_to of the song = %v, want %v", got, addTo)
	}

	noArtist := newSong(t, member, "", "Old Tune")
	if got := decodedSongs(t, member.Get(songsPath+"/"+noArtist))["add_to"]; !reflect.DeepEqual(got, addTo) {
		t.Errorf("add_to of a song without an artist = %v, want %v", got, addTo)
	}

	if got := getSongs(t, member, url.Values{"q": {"nothing"}})["add_to"]; !reflect.DeepEqual(got, addTo) {
		t.Errorf("add_to of the list = %v, want %v", got, addTo)
	}

	if got := getSongs(t, w.admin, url.Values{})["add_to"]; !reflect.DeepEqual(got, []any{}) {
		t.Errorf("add_to for another user = %v, want none", got)
	}
}

func TestAUserIsToldWhyAFileWasNotAdded(t *testing.T) {
	t.Parallel()

	const limit = 100

	f := newAccountsFixture(t)
	h := f.harnessWith(t, func(opts *httpapi.Options) { opts.LimitFiles(limit) }, adminEmail, opsEmail)
	admin := browser(t, h)
	f.signUp(t, admin)

	w := &administration{f: f, h: h, admin: admin, adminID: f.userID(t, adminEmail)}
	mine := w.acceptingLibrary(t, w.adminID)
	away := w.libraryOnDisk(t, &w.adminID) // its folder is not there
	w.f.exec(t, `UPDATE libraries SET accepts_files = true WHERE id = $1`, away)

	id, noArtist := newSong(t, admin, "Ann Example", "Old Tune"), newSong(t, admin, "", "Old Tune")
	before := w.onDisk(t)
	large := strings.Repeat("a", limit+1)

	for what, tc := range map[string]struct {
		song    string
		library uuid.UUID
		name    string
		body    io.Reader
		status  int
		code    string
	}{
		"empty":        {id, mine, "a.gp", strings.NewReader(""), http.StatusUnprocessableEntity, "invalid_file"},
		"another kind": {id, mine, "a.exe", strings.NewReader("a"), http.StatusUnprocessableEntity, "invalid_file"},
		"no name":      {id, mine, "...gp", strings.NewReader("a"), http.StatusUnprocessableEntity, "invalid_file"},
		"no artist":    {noArtist, mine, "a.gp", strings.NewReader("a"), http.StatusConflict, "song_without_artist"},
		"unreachable":  {id, away, "a.gp", strings.NewReader("a"), http.StatusConflict, "library_not_writable"},
		"too large": {
			id, mine, "a.gp", strings.NewReader(large), http.StatusRequestEntityTooLarge, "request_too_large",
		},
		// A reader of which the client does not know the length.
		"too large, unannounced": {
			id, mine, "a.gp", io.MultiReader(strings.NewReader(large)), http.StatusRequestEntityTooLarge,
			"request_too_large",
		},
	} {
		// DoInvalid, as the contract wants a body.
		p := wantProblem(
			t,
			admin.DoInvalid(fileRequest(admin, tc.song, tc.library, tc.name, tc.body)),
			tc.status,
			tc.code,
		)
		if p.Detail == "" && tc.code != "request_too_large" {
			t.Errorf("%s: the user is not told why", what)
		}
	}

	long := admin.DoInvalid(fileRequest(admin, id, mine, strings.Repeat("a", 1001), strings.NewReader("a")))
	wantFields(t, wantProblem(t, long, http.StatusBadRequest, "invalid_request"), "name")

	if after := w.onDisk(t); !reflect.DeepEqual(after, before) {
		t.Errorf("the folders have %q, want %q", after, before)
	}

	wantStatus(t, addFile(admin, id, mine, "a.gp", large[:limit]), http.StatusCreated)
}

// A client that goes away is no failure of the service, and leaves nothing.
func TestAnAbortedFileLeavesNothing(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	id := newSong(t, w.admin, "Ann Example", "Old Tune")
	before := w.onDisk(t)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, filesPath(id, mine, "Zyzzyva.gp"),
		io.MultiReader(strings.NewReader(fileContent), iotest.ErrReader(errors.New("reset of Zyzzyva"))))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Sec-Fetch-Site", "same-origin")

	for _, cookie := range w.admin.Client().Jar.Cookies(w.admin.CookieURL()) {
		req.AddCookie(cookie)
	}

	decodeProblem(t, w.h.serve(req), http.StatusBadRequest, "invalid_request")

	if after := w.onDisk(t); !reflect.DeepEqual(after, before) {
		t.Errorf("the folders have %q, want %q", after, before)
	}

	if w.h.logs.Contains("operation failed") || strings.Contains(w.h.logs.String(), "yzzyva") {
		t.Errorf("the log has %s", w.h.logs.String())
	}
}

// Another user, an administrator like any other, gets the answers for a song and a library that do not exist, word for
// word.
func TestNobodyAddsAFileForAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, memberID := w.join(t, memberEmail)
	theirs, own := w.acceptingLibrary(t, memberID), w.acceptingLibrary(t, w.adminID)
	readOnly := w.libraryOnDisk(t, &w.adminID)
	theirSong, ownSong := newSong(t, member, "Ann Example", "Old Tune"), newSong(t, w.admin, "Ann Example", "Mine")
	before := w.onDisk(t)

	told := func(song string, library uuid.UUID) string {
		p := wantProblem(t, addFile(w.admin, song, library, "a.gp", fileContent), http.StatusNotFound, "not_found")

		return p.Title + p.Detail
	}

	if got, want := told(theirSong, own), told(uuid.NewV7().String(), own); got != want {
		t.Errorf("of the song of another user they are told %q, and of none %q", got, want)
	}

	for what, library := range map[string]uuid.UUID{"of another user": theirs, "that takes no files": readOnly} {
		if got, want := told(ownSong, library), told(ownSong, uuid.NewV7()); got != want {
			t.Errorf("of a library %s they are told %q, and of none %q", what, got, want)
		}
	}

	wantProblem(t, addFile(browser(t, w.h), theirSong, theirs, "a.gp", fileContent), http.StatusUnauthorized,
		"unauthenticated")

	meant := fileRequest(w.admin, ownSong, own, "a.gp", strings.NewReader(fileContent))
	meant.Header.Set("Tonesmith-Expected-User", memberID.String())
	wantProblem(t, w.admin.Do(meant), http.StatusConflict, "other_user_signed_in")

	if after := w.onDisk(t); !reflect.DeepEqual(after, before) {
		t.Errorf("the folders have %q, want %q", after, before)
	}
}

// A file that is in its folder is never told as one that is not, and no name is in the log, whatever happens.
func TestAFileThatCouldNotBeStoredIsTold(t *testing.T) {
	t.Parallel()

	const name = "Flibbertigibbet.gp"

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	id := newSong(t, w.admin, "Quizzaciously", "Zyzzyva")
	wantStatus(t, addFile(w.admin, id, mine, name, fileContent), http.StatusCreated)
	w.f.exec(t, `ALTER TABLE song_entries ADD CONSTRAINT none CHECK (automatic) NOT VALID`)

	p := wantProblem(t, addFile(w.admin, id, mine, name, fileContent), http.StatusInternalServerError, "internal_error")
	if !strings.Contains(p.Detail, "is in the folder") {
		t.Errorf("detail = %q, want that the file is in the folder", p.Detail)
	}

	if _, err := os.Stat(w.path(mine.String() + "/Songs/Quizzaciously/Zyzzyva/Flibbertigibbet (2).gp")); err != nil {
		t.Errorf("the file is not there: %v", err)
	}

	folder := w.path(mine.String() + "/Songs/Quizzaciously/Zyzzyva")
	if err := os.Rename(folder, folder+" away"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(folder, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	wantProblem(t, addFile(w.admin, id, mine, name, fileContent), http.StatusConflict, "library_not_writable")

	logs := w.h.logs.String()
	for _, secret := range []string{"libbertigibbet", "uizzaciously", "yzzyva"} {
		if strings.Contains(logs, secret) {
			t.Errorf("%q is in the log:\n%s", secret, logs)
		}
	}

	for _, message := range []string{"file added", "operation failed", mine.String()} {
		if !strings.Contains(logs, message) {
			t.Errorf("%q is not in the log:\n%s", message, logs)
		}
	}
}

// Of all operations two take a file, each with its limit. Every other keeps its limit and takes nothing but JSON, and
// none, those two neither, serves another site.
func TestOnlyTwoOperationsTakeAFile(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	files := 0

	for _, operation := range testutil.ContractOperations(t) {
		if operation.Method == http.MethodGet {
			continue
		}

		target := strings.NewReplacer("{", "", "}", "").Replace(operation.Path)
		answer := func(site, mediaType string, length int64) *httptest.ResponseRecorder {
			req := sameOriginJSON(t, operation.Method, target, "{}")
			req.Header.Set("Sec-Fetch-Site", site)
			req.Header.Set("Content-Type", mediaType)
			req.ContentLength = length

			return h.serve(req)
		}

		limit, takes, other := int64(httpapi.MaxRequestBodyBytes), "application/json", "application/octet-stream"

		switch operation.ID {
		case "createSongFile":
			limit, takes, other = httpapi.MaxFileBytes, other, takes
			files++
		case "readSongFileFacts":
			limit, takes, other = httpapi.MaxFactsFileBytes, other, takes
			files++
		case "finishPasskeySignIn", "addPasskey":
			limit = httpapi.MaxCredentialBodyBytes
		}

		t.Run(operation.ID, func(t *testing.T) {
			t.Parallel()

			decodeProblem(t, answer("cross-site", takes, 2), http.StatusForbidden, "cross_site_request")
			decodeProblem(t, answer("same-origin", other, 2), http.StatusUnsupportedMediaType, "unsupported_media_type")
			decodeProblem(t, answer("same-origin", takes, limit+1), http.StatusRequestEntityTooLarge,
				"request_too_large")

			if rec := answer("same-origin", takes, limit); rec.Code == http.StatusRequestEntityTooLarge ||
				rec.Code == http.StatusUnsupportedMediaType {
				t.Errorf("a body as long as the limit is refused with %d", rec.Code)
			}
		})
	}

	if files != 2 {
		t.Errorf("%d operations take a file, want 2", files)
	}
}
