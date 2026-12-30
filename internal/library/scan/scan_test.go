package scan_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/library/scan"
)

// expect compares what a walk listed, left unread and skipped.
func expect(t *testing.T, listing scan.Listing, files, unread []string, skipped int) {
	t.Helper()

	if got := paths(listing); !slices.Equal(got, files) {
		t.Errorf("files = %q, want %q", got, files)
	}

	if !slices.Equal(listing.Unread, unread) {
		t.Errorf("unread = %q, want %q", listing.Unread, unread)
	}

	if listing.Skipped != skipped {
		t.Errorf("skipped = %d, want %d", listing.Skipped, skipped)
	}
}

// write makes a file below dir, with the folders above it.
func write(t *testing.T, dir, path string, content []byte) {
	t.Helper()

	full := filepath.Join(dir, path)
	check(t, os.MkdirAll(filepath.Dir(full), 0o750))
	check(t, os.WriteFile(full, content, 0o600))
}

func check(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// forbid takes every right on path away for the length of the test.
func forbid(t *testing.T, path string, mode os.FileMode) {
	t.Helper()

	if os.Geteuid() == 0 {
		t.Skip("root may read everything")
	}

	info, err := os.Stat(path)
	check(t, err)
	check(t, os.Chmod(path, mode))
	t.Cleanup(func() { check(t, os.Chmod(path, info.Mode().Perm())) })
}

func open(t *testing.T, dir string) *scan.Folder {
	t.Helper()

	folder, err := scan.Open(dir)
	check(t, err)
	t.Cleanup(func() { check(t, folder.Close()) })

	return folder
}

func walk(t *testing.T, dir string) scan.Listing {
	t.Helper()

	listing, err := open(t, dir).Walk(t.Context())
	check(t, err)

	return listing
}

func paths(listing scan.Listing) []string {
	found := make([]string, 0, len(listing.Files))
	for _, file := range listing.Files {
		found = append(found, file.Path)
	}

	return found
}

func TestWalkListsFilesWithSizeAndTimeInMicroseconds(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, "Made Up Song.gp", []byte("12345"))
	write(t, dir, "Course/Lesson 1/video.mp4", nil)
	changed := time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.UTC)
	check(t, os.Chtimes(filepath.Join(dir, "Made Up Song.gp"), changed, changed))

	listing := walk(t, dir)

	expect(t, listing, []string{"Course/Lesson 1/video.mp4", "Made Up Song.gp"}, nil, 0)

	if len(listing.Files) != 2 {
		t.FailNow()
	}

	if song := listing.Files[1]; song.Size != 5 || !song.ModTime.Equal(changed.Truncate(time.Microsecond)) {
		t.Errorf("size = %d, time = %v", song.Size, song.ModTime)
	}
}

// 003/FR-010.
func TestWalkIgnoresNamesThatBeginWithAnUnderscoreOrADot(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, path := range []string{"_draft.gp", ".hidden", "_old/a.gp", ".cache/b.gp", "kept/_c.gp", "kept/d_.e.gp"} {
		write(t, dir, path, nil)
	}

	listing := walk(t, dir)

	expect(t, listing, []string{"kept/d_.e.gp"}, nil, 0)
}

func TestWalkListsAFolderWhoseOwnNameBeginsWithADot(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), ".library")
	write(t, dir, "a.gp", nil)

	expect(t, walk(t, dir), []string{"a.gp"}, nil, 0)
}

func TestWalkAndIdentityFollowNoLinkOutOfTheFolder(t *testing.T) {
	t.Parallel()

	outside := t.TempDir()
	write(t, outside, "secret.txt", []byte("outside"))
	dir := t.TempDir()
	write(t, dir, "a.gp", nil)
	check(t, os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "file-link")))
	check(t, os.Symlink(outside, filepath.Join(dir, "folder-link")))
	check(t, os.Symlink("a.gp", filepath.Join(dir, "inner-link")))
	folder := open(t, dir)

	listing, err := folder.Walk(t.Context())
	check(t, err)
	expect(t, listing, []string{"a.gp"}, nil, 0)

	for _, path := range []string{"file-link", "folder-link/secret.txt", "../" + filepath.Base(outside) + "/secret.txt"} {
		if _, err = folder.Identity(path); err == nil {
			t.Errorf("Identity(%q) did not fail", path)
		}
	}
}

// 003/FR-009.
func TestAFolderThatCannotBeReachedIsUnreachable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, "file", nil)

	for _, path := range []string{filepath.Join(dir, "gone"), filepath.Join(dir, "file")} {
		if _, err := scan.Open(path); !errors.Is(err, scan.ErrUnreachable) {
			t.Errorf("Open(%q) = %v, want ErrUnreachable", path, err)
		}
	}
}

func TestAFolderThatMayNotBeReadIsUnreachable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	forbid(t, dir, 0)

	if _, err := scan.Open(dir); !errors.Is(err, scan.ErrUnreachable) {
		t.Errorf("Open = %v, want ErrUnreachable", err)
	}
}

func TestAFolderThatMayNoLongerBeListedIsUnreachable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	folder := open(t, dir)
	forbid(t, dir, 0)

	if _, err := folder.Walk(t.Context()); !errors.Is(err, scan.ErrUnreachable) {
		t.Errorf("Walk = %v, want ErrUnreachable", err)
	}
}

func TestWalkGoesOnPastASubfolderThatCannotBeReadAndNamesIt(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, "a/closed/x.gp", nil)
	write(t, dir, "b.gp", nil)
	forbid(t, filepath.Join(dir, "a", "closed"), 0)

	expect(t, walk(t, dir), []string{"b.gp"}, []string{"a/closed"}, 1)
}

func TestWalkCountsNamesThatCannotBeStored(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, "good.gp", nil)

	if err := os.WriteFile(dir+"/bad\xff.gp", nil, 0o600); err != nil {
		t.Skip("this file system takes only UTF-8 names")
	}

	write(t, dir, "bad\xfe/inside.gp", nil)

	expect(t, walk(t, dir), []string{"good.gp"}, nil, 2)
}

func TestWalkStopsWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := open(t, t.TempDir()).Walk(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Walk = %v, want context.Canceled", err)
	}
}

func TestIdentityIsOfTheSizeAndTheFirstAndLast64KiB(t *testing.T) {
	t.Parallel()

	const part = 64 << 10

	digest := func(size int, parts ...[]byte) []byte {
		sum := sha256.Sum256(append(binary.BigEndian.AppendUint64(nil, uint64(size)), bytes.Join(parts, nil)...))
		return sum[:]
	}
	content := make([]byte, 3*part)
	for i := range content {
		content[i] = byte(i % 251)
	}

	dir := t.TempDir()
	folder := open(t, dir)

	for _, size := range []int{0, 100, part, part + 1, 2 * part, 3 * part} {
		write(t, dir, "f", content[:size])

		want := digest(size, content[:size])
		if size > 2*part {
			want = digest(size, content[:part], content[size-part:size])
		}

		got, err := folder.Identity("f")
		check(t, err)

		if !bytes.Equal(got, want) {
			t.Errorf("size %d: identity = %x, want %x", size, got, want)
		}
	}
}

func TestIdentityDoesNotReadTheMiddleOfABigFile(t *testing.T) {
	t.Parallel()

	content := make([]byte, 200<<10)
	dir := t.TempDir()
	write(t, dir, "a", content)
	content[100<<10] = 1
	write(t, dir, "middle", content)
	content[len(content)-1] = 1
	write(t, dir, "end", content)
	folder := open(t, dir)

	identity := func(path string) []byte {
		got, err := folder.Identity(path)
		check(t, err)

		return got
	}

	if !bytes.Equal(identity("a"), identity("middle")) {
		t.Error("a change in the middle changed the identity")
	}

	if bytes.Equal(identity("a"), identity("end")) {
		t.Error("a change at the end kept the identity")
	}
}

func TestIdentityOfAFileThatIsNotThereFails(t *testing.T) {
	t.Parallel()

	if _, err := open(t, t.TempDir()).Identity("gone"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Identity = %v, want os.ErrNotExist", err)
	}
}

func TestAnOpenedFileComesWithItsSize(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, "Tracks/a.mp3", []byte("content"))

	file, info, err := open(t, dir).OpenFile("Tracks/a.mp3")
	check(t, err)

	defer file.Close()

	content, err := io.ReadAll(file)
	check(t, err)

	if string(content) != "content" || info.Size() != 7 {
		t.Errorf("content = %q of %d bytes, want %q of 7", content, info.Size(), "content")
	}
}
