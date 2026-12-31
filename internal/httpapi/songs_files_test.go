package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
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
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a file reaches a song through the API in parts, whole (004/FR-018, 004/FR-019,
// 004/FR-022), that every refusal is told and leaves nothing (004/FR-021, 004/FR-023), that nobody else can add one or
// reach an upload (004/SC-007), that no log names it (004/FR-026), and that only one other operation takes a file.

const fileContent = "six strings"

func startUpload(c *testutil.Contract, song string, library uuid.UUID, name string, size int64) *http.Response {
	return c.JSON(http.MethodPost, songsPath+"/"+song+"/files",
		map[string]any{"library_id": library.String(), "name": name, "size": size})
}

func uploadPath(id string) string { return "/api/v1/song-uploads/" + id }

func partsPath(id string, offset int64) string {
	return uploadPath(id) + "/parts?offset=" + strconv.FormatInt(offset, 10)
}

func partRequest(c *testutil.Contract, id string, offset int64, body io.Reader) *http.Request {
	req := c.NewRequest(http.MethodPost, partsPath(id, offset), body)
	req.Header.Set("Content-Type", "application/octet-stream")

	return req
}

func sendPart(c *testutil.Contract, id string, offset int64, content string) *http.Response {
	return c.Do(partRequest(c, id, offset, strings.NewReader(content)))
}

func stopUpload(c *testutil.Contract, id string) *http.Response {
	return c.JSON(http.MethodDelete, uploadPath(id), nil)
}

// upload is a SongUpload as the API answers it.
type upload struct {
	ID        string         `json:"id"`
	Size      int64          `json:"size"`
	Received  int64          `json:"received"`
	PartBytes int64          `json:"part_bytes"`
	Song      map[string]any `json:"song"`
}

func uploadAnswered(t *testing.T, resp *http.Response, status int) upload {
	t.Helper()
	wantStatus(t, resp, status)

	var got upload
	decodeBody(t, resp, &got)

	return got
}

// started starts an upload of size bytes and returns its ID.
func started(t *testing.T, c *testutil.Contract, song string, library uuid.UUID, name string, size int) string {
	t.Helper()

	return uploadAnswered(t, startUpload(c, song, library, name, int64(size)), http.StatusCreated).ID
}

// addFile sends a file in one part. It returns the answer to that, or to the start when that is refused.
func addFile(c *testutil.Contract, song string, library uuid.UUID, name, content string) *http.Response {
	resp := startUpload(c, song, library, name, int64(len(content)))
	if resp.StatusCode != http.StatusCreated {
		return resp
	}

	var begun upload
	if json.NewDecoder(resp.Body).Decode(&begun) != nil {
		return resp
	}

	return sendPart(c, begun.ID, 0, content)
}

// sendBroken sends content as a part that breaks off after it, with an error that names a file.
func (a *administration) sendBroken(t *testing.T, id string, offset int64, content string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, partsPath(id, offset),
		io.MultiReader(strings.NewReader(content), iotest.ErrReader(errors.New("reset of Zyzzyva"))))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Sec-Fetch-Site", "same-origin")

	for _, cookie := range a.admin.Client().Jar.Cookies(a.admin.CookieURL()) {
		req.AddCookie(cookie)
	}

	return a.h.serve(req)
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

	song := uploadAnswered(t, addFile(member, id, mine, "solo.gp", fileContent), http.StatusOK).Song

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

// Each answer says how much is there, and the last one has the song, which can be asked for again.
func TestAFileIsSentInPieces(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	song := newSong(t, w.admin, "Ann Example", "Old Tune")
	size := int64(len(fileContent))

	begun := uploadAnswered(t, startUpload(w.admin, song, mine, "solo.gp", size), http.StatusCreated)
	want := upload{ID: begun.ID, Size: size, PartBytes: 20_000_000}
	requireUpload(t, "started", begun, want)

	want.Received = 4
	requireUpload(t, "the first part", uploadAnswered(t, sendPart(w.admin, begun.ID, 0, fileContent[:4]),
		http.StatusOK), want)
	requireUpload(t, "asked for", uploadAnswered(t, w.admin.Get(uploadPath(begun.ID)), http.StatusOK), want)

	for _, offset := range []int64{0, 5} {
		wantProblem(t, sendPart(w.admin, begun.ID, offset, "a"), http.StatusConflict, "upload_offset")
	}

	last := uploadAnswered(t, sendPart(w.admin, begun.ID, 4, fileContent[4:]), http.StatusOK)

	want.Received, want.Song = size, decodedSongs(t, w.admin.Get(songsPath+"/"+song))
	requireUpload(t, "the last part", last, want)
	requireUpload(t, "asked for at the end", uploadAnswered(t, w.admin.Get(uploadPath(begun.ID)), http.StatusOK), want)

	if entries, _ := last.Song["entries"].([]any); len(entries) != 1 {
		t.Errorf("entries = %v, want one", last.Song["entries"])
	}

	wantProblem(t, sendPart(w.admin, begun.ID, size, "a"), http.StatusConflict, "upload_offset")
	wantProblem(t, stopUpload(w.admin, begun.ID), http.StatusConflict, "upload_finished")

	written, err := os.ReadFile(w.path(mine.String() + "/Songs/Ann Example/Old Tune/solo.gp"))
	if err != nil || string(written) != fileContent {
		t.Errorf("the file has %q, %v, want %q", written, err, fileContent)
	}
}

func requireUpload(t *testing.T, what string, got, want upload) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: %+v, want %+v", what, got, want)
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

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	away := w.libraryOnDisk(t, &w.adminID) // its folder is not there
	w.f.exec(t, `UPDATE libraries SET accepts_files = true WHERE id = $1`, away)

	id, noArtist := newSong(t, w.admin, "Ann Example", "Old Tune"), newSong(t, w.admin, "", "Old Tune")
	noFolder := newSong(t, w.admin, "Bob Sample", "Old Tune")
	w.f.exec(t, `INSERT INTO placements (library_id, path, choice) VALUES ($1, 'Songs/Bob Sample', 'single')`, mine)

	noName := newSong(t, w.admin, "Bob/Sample", "Long Road")
	w.f.exec(t, `UPDATE songs SET place_artist = artist, place_title = title WHERE id = $1`, noName)

	before := w.onDisk(t)

	for what, tc := range map[string]struct {
		song    string
		library uuid.UUID
		name    string
		size    int64
		status  int
		code    string
	}{
		"empty":        {id, mine, "a.gp", 0, http.StatusUnprocessableEntity, "invalid_file"},
		"another kind": {id, mine, "a.exe", 1, http.StatusUnprocessableEntity, "invalid_file"},
		"no name":      {id, mine, "...gp", 1, http.StatusUnprocessableEntity, "invalid_file"},
		"no folder":    {noFolder, mine, "a.gp", 1, http.StatusUnprocessableEntity, "invalid_file"},
		"no such name": {noName, mine, "a.gp", 1, http.StatusUnprocessableEntity, "invalid_file"},
		"no artist":    {noArtist, mine, "a.gp", 1, http.StatusConflict, "song_without_artist"},
		"unreachable":  {id, away, "a.gp", 1, http.StatusConflict, "library_not_writable"},
		"too large": {
			id, mine, "a.gp", httpapi.MaxFileBytes + 1, http.StatusRequestEntityTooLarge, "request_too_large",
		},
	} {
		p := wantProblem(t, startUpload(w.admin, tc.song, tc.library, tc.name, tc.size), tc.status, tc.code)
		if p.Detail == "" && tc.code != "request_too_large" {
			t.Errorf("%s: the user is not told why", what)
		}
	}

	for field, tc := range map[string]struct {
		name string
		size int
	}{"name": {strings.Repeat("a", 1001), 1}, "size": {"a.gp", -1}} {
		req := w.admin.NewRequest(http.MethodPost, songsPath+"/"+id+"/files", strings.NewReader(
			fmt.Sprintf(`{"library_id": %q, "name": %q, "size": %d}`, mine, tc.name, tc.size),
		))
		req.Header.Set("Content-Type", "application/json")
		wantFields(t, wantProblem(t, w.admin.DoInvalid(req), http.StatusBadRequest, "invalid_request"), field)
	}

	if after := w.onDisk(t); !reflect.DeepEqual(after, before) {
		t.Errorf("the folders have %q, want %q", after, before)
	}

	largest := started(t, w.admin, id, mine, "a.gp", httpapi.MaxFileBytes)
	wantStatus(t, stopUpload(w.admin, largest), http.StatusNoContent)
}

// A user has at most 10 uploads that are not finished. One that is stopped is gone, with its file.
func TestAUserStopsAnUpload(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	song := newSong(t, w.admin, "Ann Example", "Old Tune")
	ids := make([]string, 10)

	for i := range ids {
		ids[i] = started(t, w.admin, song, mine, "a.gp", 2)
		wantStatus(t, sendPart(w.admin, ids[i], 0, "a"), http.StatusOK)
	}

	p := wantProblem(t, startUpload(w.admin, song, mine, "a.gp", 2), http.StatusConflict, "too_many")
	if p.Detail == "" {
		t.Error("the user is not told why")
	}

	for _, id := range ids {
		wantStatus(t, stopUpload(w.admin, id), http.StatusNoContent)
		wantProblem(t, w.admin.Get(uploadPath(id)), http.StatusNotFound, "not_found")
	}

	for _, path := range w.onDisk(t) {
		if strings.HasSuffix(path, ".part") {
			t.Errorf("%q is still there", path)
		}
	}
}

// What is wrong with the content ends the upload, and is told again to a page that did not get the answer.
func TestAFileLargerThanSaidLeavesNothing(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	song := newSong(t, w.admin, "Ann Example", "Old Tune")
	before := w.onDisk(t)
	id := started(t, w.admin, song, mine, "a.gp", len(fileContent)-1)

	for _, resp := range []*http.Response{
		sendPart(w.admin, id, 0, fileContent), w.admin.Get(uploadPath(id)), sendPart(w.admin, id, 0, "a"),
	} {
		if p := wantProblem(t, resp, http.StatusUnprocessableEntity, "invalid_file"); p.Detail == "" {
			t.Error("the user is not told why")
		}
	}

	if after := w.onDisk(t); !reflect.DeepEqual(after, before) {
		t.Errorf("the folders have %q, want %q", after, before)
	}
}

// A client that goes away is no failure of the service. What arrived is kept, all of the file, too: then an empty part
// finishes it.
func TestAFileGoesOnAfterAPartThatBrokeOff(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	song := newSong(t, w.admin, "Ann Example", "Old Tune")
	size := int64(len(fileContent))
	id := started(t, w.admin, song, mine, "solo.gp", len(fileContent))

	for _, part := range []struct{ from, to int64 }{{0, 4}, {4, size}} {
		decodeProblem(t, w.sendBroken(t, id, part.from, fileContent[part.from:part.to]), http.StatusBadRequest,
			"invalid_request")

		got := uploadAnswered(t, w.admin.Get(uploadPath(id)), http.StatusOK)
		if got.Received != part.to || got.Song != nil {
			t.Fatalf("after a part that broke off: %+v, want %d bytes and no song", got, part.to)
		}
	}

	// DoInvalid, as the contract wants a body.
	last := uploadAnswered(t, w.admin.DoInvalid(partRequest(w.admin, id, size, http.NoBody)), http.StatusOK)
	if last.Song == nil {
		t.Errorf("the answer to the empty part is %+v, want the song", last)
	}

	written, err := os.ReadFile(w.path(mine.String() + "/Songs/Ann Example/Old Tune/solo.gp"))
	if err != nil || string(written) != fileContent {
		t.Errorf("the file has %q, %v, want %q", written, err, fileContent)
	}
}

// An unexpected failure is told without its cause, as often as it is asked for, and logged once.
func TestAnUnexpectedFailureOfAnUploadIsTold(t *testing.T) {
	t.Parallel()

	f := newAccountsFixture(t)
	h := f.harnessWith(t, func(opts *httpapi.Options) {
		opts.Uploads = songs.NewUploads(func(
			_ context.Context, _, _ uuid.UUID, file songs.NewFile,
		) (songs.Details, error) {
			_, _ = io.ReadAll(file.Content)

			return songs.Details{}, errors.New("the database is gone")
		}, opts.Logger)
		t.Cleanup(opts.Uploads.Close)
	}, adminEmail)
	c := browser(t, h)
	f.signUp(t, c)

	id := started(t, c, uuid.NewV7().String(), uuid.NewV7(), "a.gp", 1)
	for _, resp := range []*http.Response{
		sendPart(c, id, 0, "a"), c.Get(uploadPath(id)), c.Get(uploadPath(id)),
	} {
		if p := wantProblem(t, resp, http.StatusInternalServerError, "internal_error"); p.Detail != "" {
			t.Errorf("detail = %q, want none", p.Detail)
		}
	}

	if logged := strings.Count(h.logs.String(), `"level":"ERROR"`); logged != 1 {
		t.Errorf("%d errors are in the log, want one:\n%s", logged, h.logs.String())
	}
}

// No name and no title is in the log, neither of a file that is added nor of one that fails in the middle.
func TestTheLogNamesNoUploadedFile(t *testing.T) {
	t.Parallel()

	const name = "Flibbertigibbet.gp"

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	song := newSong(t, w.admin, "Quizzaciously", "Zyzzyva")

	wantStatus(t, addFile(w.admin, song, mine, name, fileContent), http.StatusOK)

	id := started(t, w.admin, song, mine, name, len(fileContent))
	decodeProblem(t, w.sendBroken(t, id, 0, "six"), http.StatusBadRequest, "invalid_request")
	wantProblem(t, sendPart(w.admin, id, 3, fileContent), http.StatusUnprocessableEntity, "invalid_file")
	wantStatus(t, stopUpload(w.admin, started(t, w.admin, song, mine, name, 1)), http.StatusNoContent)

	w.requireNothingNamed(t)

	if !w.h.logs.Contains("file added") || w.h.logs.Contains(`"level":"ERROR"`) {
		t.Errorf("want one file added and no failure in the log:\n%s", w.h.logs.String())
	}
}

// requireNothingNamed checks that the log has none of the made-up names of these tests.
func (a *administration) requireNothingNamed(t *testing.T) {
	t.Helper()

	logs := a.h.logs.String()
	for _, secret := range []string{"libbertigibbet", "uizzaciously", "yzzyva"} {
		if strings.Contains(logs, secret) {
			t.Errorf("%q is in the log:\n%s", secret, logs)
		}
	}
}

// For any other user, an administrator like a member, an upload is not there, word for word as one that nobody has.
func TestNobodyReachesTheUploadOfAnotherUser(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	owner, ownerID := w.join(t, memberEmail)
	member, _ := w.join(t, "other@example.com")
	song := newSong(t, owner, "Ann Example", "Old Tune")
	id := started(t, owner, song, w.acceptingLibrary(t, ownerID), "a.gp", len(fileContent))

	told := func(c *testutil.Contract, id string) []string {
		said := make([]string, 0, 3)

		for _, resp := range []*http.Response{
			c.Get(uploadPath(id)), sendPart(c, id, 0, fileContent), stopUpload(c, id),
		} {
			p := wantProblem(t, resp, http.StatusNotFound, "not_found")
			said = append(said, p.Title+p.Detail)
		}

		return said
	}

	for who, c := range map[string]*testutil.Contract{"a member": member, "an administrator": w.admin} {
		if got, want := told(c, id), told(c, uuid.New().String()); !reflect.DeepEqual(got, want) {
			t.Errorf("%s is told %q of it, and %q of none", who, got, want)
		}
	}

	signedOut := browser(t, w.h)
	for _, resp := range []*http.Response{
		signedOut.Get(uploadPath(id)), sendPart(signedOut, id, 0, fileContent), stopUpload(signedOut, id),
	} {
		wantProblem(t, resp, http.StatusUnauthorized, "unauthenticated")
	}

	if got := uploadAnswered(t, owner.Get(uploadPath(id)), http.StatusOK); got.Received != 0 {
		t.Errorf("the upload has %d bytes, want none", got.Received)
	}

	wantStatus(t, sendPart(owner, id, 0, fileContent), http.StatusOK)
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

	if after := w.onDisk(t); !reflect.DeepEqual(after, before) {
		t.Errorf("the folders have %q, want %q", after, before)
	}

	// An upload is only for the user whom the page was loaded for.
	meant := partRequest(w.admin, started(t, w.admin, ownSong, own, "a.gp", len(fileContent)), 0,
		strings.NewReader(fileContent))
	meant.Header.Set("Tonesmith-Expected-User", memberID.String())
	wantProblem(t, w.admin.Do(meant), http.StatusConflict, "other_user_signed_in")
}

// A file that is in its folder is never told as one that is not, and no name is in the log, whatever happens.
func TestAFileThatCouldNotBeStoredIsTold(t *testing.T) {
	t.Parallel()

	const name = "Flibbertigibbet.gp"

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	id := newSong(t, w.admin, "Quizzaciously", "Zyzzyva")
	wantStatus(t, addFile(w.admin, id, mine, name, fileContent), http.StatusOK)
	w.f.exec(t, `ALTER TABLE song_entries ADD CONSTRAINT none CHECK (automatic) NOT VALID`)

	kept := started(t, w.admin, id, mine, name, len(fileContent))
	for _, resp := range []*http.Response{
		sendPart(w.admin, kept, 0, fileContent), w.admin.Get(uploadPath(kept)),
	} {
		p := wantProblem(t, resp, http.StatusInternalServerError, "internal_error")
		if !strings.Contains(p.Detail, "is in the folder") {
			t.Errorf("detail = %q, want that the file is in the folder", p.Detail)
		}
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

	w.requireNothingNamed(t)

	logs := w.h.logs.String()
	if logged := strings.Count(logs, `"level":"ERROR"`); logged != 1 {
		t.Errorf("%d errors are in the log, want one for the file that was kept:\n%s", logged, logs)
	}

	for _, message := range []string{"file added", "adding a file failed", mine.String()} {
		if !strings.Contains(logs, message) {
			t.Errorf("%q is not in the log:\n%s", message, logs)
		}
	}
}

// Of all operations two take a file, or a part of one, each with its limit. Every other keeps its limit and takes
// nothing but JSON, and none, those two neither, serves another site.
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
		case "sendSongUploadPart", "readSongFileFacts":
			limit, takes, other = 20_000_000, other, takes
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

// A part that is too large, of which the service learns that only while it comes in, is refused, but what arrived up to
// the limit is kept.
func TestWhatArrivedOfAPartThatIsTooLargeIsKept(t *testing.T) {
	t.Parallel()

	const limit = 20_000_000

	w := newAdministration(t)
	mine := w.acceptingLibrary(t, w.adminID)
	id := started(t, w.admin, newSong(t, w.admin, "Ann Example", "Old Tune"), mine, "a.gp", 2*limit)

	// A reader of which the client does not know the length.
	large := io.MultiReader(bytes.NewReader(make([]byte, limit+1)))
	wantProblem(t, w.admin.Do(partRequest(w.admin, id, 0, large)), http.StatusRequestEntityTooLarge,
		"request_too_large")

	if got := uploadAnswered(t, w.admin.Get(uploadPath(id)), http.StatusOK); got.Received != limit {
		t.Errorf("received = %d, want %d", got.Received, limit)
	}
}
