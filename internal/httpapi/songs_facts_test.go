package httpapi_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that a user is told what a file says about its title and artist before anything is
// stored (004/FR-028), and that no log names the file or what it says.

const factsPath = songsPath + "/file-facts"

func factsRequest(c *testutil.Contract, name string, body io.Reader) *http.Request {
	req := c.NewRequest(http.MethodPost, factsPath+"?"+url.Values{"name": {name}}.Encode(), body)
	req.Header.Set("Content-Type", "application/octet-stream")

	return req
}

// factsTold returns the title and the artist that resp, an answer to [factsRequest], has.
func factsTold(t *testing.T, resp *http.Response) (string, string) {
	t.Helper()

	defer resp.Body.Close()

	var said struct {
		Title  *string `json:"title"`
		Artist *string `json:"artist"`
	}

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	if err := json.NewDecoder(resp.Body).Decode(&said); err != nil || said.Title == nil || said.Artist == nil {
		t.Fatalf("answer without title and artist: %v", err)
	}

	return *said.Title, *said.Artist
}

// guitarPro is a tab of Guitar Pro 7 or 8 with a title and an artist.
func guitarPro(t *testing.T, title, artist string) []byte {
	t.Helper()

	var content bytes.Buffer

	archive := zip.NewWriter(&content)

	score, err := archive.Create("Content/score.gpif")
	if err != nil {
		t.Fatal(err)
	}

	_, err = io.WriteString(score, "<GPIF><Score><Title>"+title+"</Title><Artist>"+artist+"</Artist></Score></GPIF>")
	if err != nil {
		t.Fatal(err)
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	return content.Bytes()
}

// mp3 is an audio file with an ID3v2.3 tag that has a title and an artist.
func mp3(title, artist string) []byte {
	var frames []byte

	for _, frame := range [][2]string{{"TIT2", title}, {"TPE1", artist}} {
		frames = append(frames, frame[0]...)
		frames = binary.BigEndian.AppendUint32(frames, uint32(len(frame[1])+1))
		frames = append(append(frames, 0, 0, 3), frame[1]...)
	}

	// The size of the tag is of four bytes of seven bits; this one needs one.
	return slices.Concat([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, byte(len(frames))}, frames, []byte("\xff\xfbsound"))
}

// Any signed-in user is told, also one who has no library that accepts files.
func TestAUserIsToldWhatAFileSays(t *testing.T) {
	t.Parallel()

	const (
		title  = "Flibbertigibbet"
		artist = "Quizzaciously"
	)

	w := newAdministration(t)
	member, _ := w.join(t, memberEmail)
	before := w.onDisk(t)

	for what, tc := range map[string]struct {
		name          string
		content       []byte
		title, artist string
	}{
		"a tab":                {"Zyzzyva.gp", guitarPro(t, title, artist), title, artist},
		"a track":              {"Zyzzyva.MP3", mp3(title, artist), title, artist},
		"a tab without artist": {"Ann Example - Zyzzyva.gp", guitarPro(t, title, ""), title, ""},
		"a track without a tag": {
			"Ann Example - Zyzzyva.mp3", []byte("\xff\xfbsound"), "", "",
		},
		"a damaged tab":                   {"Zyzzyva.gp", []byte("no archive"), "", ""},
		"a tab that lost its first bytes": {"Zyzzyva.gp", guitarPro(t, title, artist)[20:], "", ""},
		"a damaged track":                 {"Zyzzyva.mp3", []byte("ID3\x03"), "", ""},
		"an empty body":                   {"Zyzzyva.gp", nil, "", ""},
	} {
		// DoInvalid, as the contract wants a body.
		got, by := factsTold(t, member.DoInvalid(factsRequest(member, tc.name, bytes.NewReader(tc.content))))
		if got != tc.title || by != tc.artist {
			t.Errorf("%s: told %q by %q, want %q by %q", what, got, by, tc.title, tc.artist)
		}
	}

	if after := w.onDisk(t); !reflect.DeepEqual(after, before) {
		t.Errorf("the folders have %q, want %q", after, before)
	}

	if songs := getSongs(t, member, url.Values{})["songs"]; !reflect.DeepEqual(songs, []any{}) {
		t.Errorf("songs = %v, want none", songs)
	}

	logs := w.h.logs.String()
	for _, secret := range []string{"libbertigibbet", "uizzaciously", "yzzyva"} {
		if strings.Contains(logs, secret) {
			t.Errorf("%q is in the log:\n%s", secret, logs)
		}
	}
}

func TestAUserIsToldWhyAFileIsNotRead(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)

	cookies := w.admin.Client().Jar.Cookies(w.admin.CookieURL())

	for _, name := range []string{"Old Tune.pdf", "Old Tune", "gp"} {
		// The body fails when it is read, so the refusal comes before that.
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
			factsPath+"?"+url.Values{"name": {name}}.Encode(),
			io.MultiReader(iotest.ErrReader(errors.New("read"))))
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Sec-Fetch-Site", "same-origin")

		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}

		p := decodeProblem(t, w.h.serve(req), http.StatusUnprocessableEntity, "invalid_file")
		if p.Detail == "" {
			t.Errorf("%q: the user is not told why", name)
		}
	}

	// A reader of which the client does not know the length.
	large := io.MultiReader(bytes.NewReader(make([]byte, httpapi.MaxFactsFileBytes+1)))
	wantProblem(t, w.admin.DoInvalid(factsRequest(w.admin, "a.gp", large)), http.StatusRequestEntityTooLarge,
		"request_too_large")

	long := w.admin.DoInvalid(factsRequest(w.admin, strings.Repeat("a", 1001), strings.NewReader("a")))
	wantFields(t, wantProblem(t, long, http.StatusBadRequest, "invalid_request"), "name")

	wantProblem(t, browser(t, w.h).Do(factsRequest(browser(t, w.h), "a.gp", strings.NewReader("a"))),
		http.StatusUnauthorized, "unauthenticated")
}

// countingBody tells how often anything of a body was read.
type countingBody struct{ reads int }

func (b *countingBody) Read([]byte) (int, error) {
	b.reads++

	return 0, io.EOF
}

// Nothing of a file is read before the operation takes it: not into memory, and not for somebody without a session.
func TestNothingOfAFileIsReadBeforeItsOperation(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	for _, target := range []string{
		filesPath(uuid.NewV7().String(), uuid.NewV7(), "a.gp"), factsPath + "?name=a.gp",
	} {
		body := &countingBody{}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, body)
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Sec-Fetch-Site", "same-origin")

		decodeProblem(t, h.serve(req), http.StatusUnauthorized, "unauthenticated")

		if body.reads != 0 {
			t.Errorf("%s: the body was read %d times", target, body.reads)
		}
	}
}
