package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/app"
	"github.com/Toshik1978/tonesmith/internal/cfaccess"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/testutil"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeaccess"
)

// The tests in this file prove that a stop of the service leaves nothing of a file that did not come in whole
// (004/FR-021), and does not wait for its client.

const uploadSize = 2_000_000

// uploader is a user of a running service who adds a file to a song.
type uploader struct {
	*running

	token  string
	folder string // of the library
	upload string // the address of the upload
}

// startUploading starts the service, and an upload of uploadSize bytes in it. Cloudflare Access is the login, as it
// needs no steps to sign in.
func startUploading(t *testing.T) *uploader {
	t.Helper()

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	cfg := testConfig(testutil.MigratedDatabase(t))
	cfg.LibraryRoots = []string{root}
	cfg.ExternalAuth = config.ExternalAuthCloudflareAccess
	cfg.ExternalAuthTeam = fakeaccess.Team
	cfg.ExternalAuthAudience = fakeaccess.Audience
	cfg.ExternalAuthUsers = []string{"member@example.com"}

	access := fakeaccess.New(t, clock.RealClock{})
	u := &uploader{
		running: startWithAccess(t, cfg, access.Transport()), token: access.Token("member@example.com"),
		folder: filepath.Join(root, "Guitar"),
	}
	u.waitListening(t)

	if err = os.Mkdir(u.folder, 0o750); err != nil {
		t.Fatal(err)
	}

	library := uuid.NewV7().String()

	_, err = connect(t, cfg.DatabaseURL.Reveal()).Exec(t.Context(), `
		INSERT INTO libraries (id, created_at, owner_id, name, kind, path, state, accepts_files)
		VALUES ($1, now(), $2, 'Guitar', 'folder', $3, 'ready', true)`,
		library, u.answered(t, http.MethodGet, "/api/v1/me", "")["id"], u.folder)
	if err != nil {
		t.Fatal(err)
	}

	song, _ := u.answered(t, http.MethodPost, "/api/v1/songs", `{"title":"Old Tune","artist":"Ann Example"}`)["id"].(string)
	id, _ := u.answered(t, http.MethodPost, "/api/v1/songs/"+song+"/files",
		`{"library_id":"`+library+`","name":"solo.gp","size":2000000}`)["id"].(string)
	u.upload = "/api/v1/song-uploads/" + id

	return u
}

// answered returns the answer to a request that succeeds.
func (u *uploader) answered(t *testing.T, method, path, body string) map[string]any {
	t.Helper()

	status, answer := send(t, method, "http://"+u.app.Addr()+path, u.token, body)

	var decoded map[string]any
	if err := json.Unmarshal([]byte(answer), &decoded); err != nil || status >= http.StatusBadRequest {
		t.Fatalf("%s %s: status %d, %s", method, path, status, answer)
	}

	return decoded
}

// partRequest returns the request that sends the first uploadSize/2 bytes of the file, which body has.
func (u *uploader) partRequest(t *testing.T, body io.Reader) *http.Request {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		"http://"+u.app.Addr()+u.upload+"/parts?offset=0", body)
	if err != nil {
		t.Fatal(err)
	}

	req.Host = publicHost
	req.ContentLength = uploadSize / 2
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(cfaccess.TokenHeader, u.token)

	return req
}

// written returns what is in the folder of the library.
func (u *uploader) written(t *testing.T) []string {
	t.Helper()

	var paths []string

	err := fs.WalkDir(os.DirFS(u.folder), ".", func(path string, _ fs.DirEntry, err error) error {
		if path != "." {
			paths = append(paths, path)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return paths
}

// stopCleanly stops the service and checks that nothing is left of the file, and that nothing was waited for.
func (u *uploader) stopCleanly(t *testing.T) {
	t.Helper()

	if len(u.written(t)) == 0 {
		t.Fatal("there is no unfinished file before the stop")
	}

	took, err := u.stop(t)
	if err != nil {
		t.Errorf("Run after cancellation = %v, want nil", err)
	}

	if took >= shutdownTimeout {
		t.Errorf("stopping took %v, the whole shutdown timeout", took)
	}

	if left := u.written(t); len(left) > 0 {
		t.Errorf("the folder of the library still has %q", left)
	}
}

func TestAStopBetweenTwoPartsLeavesNoUnfinishedFile(t *testing.T) {
	t.Parallel()

	u := startUploading(t)

	resp := testutil.Send(t, u.partRequest(t, strings.NewReader(strings.Repeat("a", uploadSize/2))))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	u.stopCleanly(t)
}

// The client is slow, so its part would take longer than the service has for its stop.
func TestAStopDuringAPartLeavesNoUnfinishedFile(t *testing.T) {
	t.Parallel()

	u := startUploading(t)
	body, client := io.Pipe()
	req := u.partRequest(t, body)
	ended := make(chan struct{}, 2)

	go func() {
		defer func() { ended <- struct{}{} }()

		for {
			if _, err := client.Write([]byte("a")); err != nil {
				return
			}

			time.Sleep(10 * time.Millisecond)
		}
	}()

	go func() {
		defer func() { ended <- struct{}{} }()

		// The service may close the connection before the client has read an answer, so an error is no failure here.
		if resp, err := (&http.Client{}).Do(req); err == nil {
			_ = resp.Body.Close()
		}

		_ = body.Close()
	}()

	deadline := time.Now().Add(waitTimeout)
	for u.answered(t, http.MethodGet, u.upload, "")["received"] == 0.0 {
		if time.Now().After(deadline) {
			t.Fatal("nothing of the part arrived")
		}

		time.Sleep(10 * time.Millisecond)
	}

	u.stopCleanly(t)
	<-ended
	<-ended
}

// A file that is being stored can hold its upload for minutes. The stop gives up at its deadline and says so.
func TestAStopDoesNotWaitForAnUploadPastItsDeadline(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	logger := testutil.NewLogCapture(t).Logger()
	uploads := songs.NewUploads(func(_ context.Context, _, _ uuid.UUID, file songs.NewFile) (songs.Details, error) {
		_, _ = file.Content.Read(make([]byte, 1))
		<-release

		return songs.Details{}, nil
	}, logger)

	if _, err := uploads.Start(t.Context(), uuid.New(), uuid.New(), songs.UploadedFile{Size: 1}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()

	err := app.StopUploads(ctx, logger, uploads)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "uploads") {
		t.Errorf("stopping at the deadline = %v, want an error that says that uploads were still ending", err)
	}

	close(release)

	if err = app.StopUploads(t.Context(), logger, uploads); err != nil {
		t.Errorf("stopping when nothing holds an upload = %v, want nil", err)
	}
}
