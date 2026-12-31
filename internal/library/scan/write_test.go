package scan_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
)

// The tests in this file prove that a new file is stored byte for byte under its own name or the next free one
// (004/FR-019), that nothing else in the folder changes (004/FR-020, 004/SC-006), and that a file that is not complete
// is never seen and does not stay (004/FR-021).

const (
	songFolder = "Songs/The Placeholders/Long Road"
	leftOver   = ".tonesmith-0198c0de-0000-7000-8000-000000000001.part"
)

// content is what comes in, in pieces, with something that happens before a piece is given. Then it ends with err, or
// well without one.
type content struct {
	pieces []string
	before func(piece int) // piece is len(pieces) before the end
	err    error
	given  int
}

func (c *content) Read(into []byte) (int, error) {
	if c.before != nil {
		c.before(c.given)
	}

	if c.given == len(c.pieces) {
		if c.err != nil {
			return 0, c.err
		}

		return 0, io.EOF
	}

	c.given++

	return copy(into, c.pieces[c.given-1]), nil
}

// everything returns what lies below dir: the rights and the target of a link, and of a file its time and content, too.
func everything(t *testing.T, dir string) map[string]string {
	t.Helper()

	found := map[string]string{}

	check(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat: %w", err)
		}

		is := info.Mode().String()

		switch {
		case info.Mode().IsRegular():
			bytes, readErr := os.ReadFile(path)
			if readErr != nil {
				return fmt.Errorf("read: %w", readErr)
			}

			is += info.ModTime().String() + string(bytes)
		case !info.IsDir():
			target, linkErr := os.Readlink(path)
			if linkErr != nil {
				return fmt.Errorf("read link: %w", linkErr)
			}

			is += target
		}

		found[strings.TrimPrefix(path, dir+"/")] = is

		return nil
	}))

	return found
}

// requireNew fails the test unless dir has these new files and folders and everything of before as it was.
func requireNew(t *testing.T, dir string, before map[string]string, want ...string) {
	t.Helper()

	after := everything(t, dir)
	added := []string{}

	for name := range after {
		if _, ok := before[name]; !ok {
			added = append(added, name)
		}
	}

	slices.Sort(added)

	if !slices.Equal(added, want) {
		t.Errorf("new = %q, want %q", added, want)
	}

	maps.DeleteFunc(after, func(name, _ string) bool { return slices.Contains(added, name) })

	if !maps.Equal(after, before) {
		t.Errorf("what was there is now %q, want %q", after, before)
	}
}

func requireContent(t *testing.T, dir, path, want string) {
	t.Helper()

	got, err := os.ReadFile(filepath.Join(dir, path))
	check(t, err)

	if string(got) != want {
		t.Errorf("%s holds %q, want %q", path, got, want)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(path), 0o750))
	check(t, os.Symlink(target, path))
}

func TestAFileIsAddedToTheFolderThatIsThere(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, there, asked string }{
		{"the same name", songFolder, songFolder},
		{"another case", "songs/THE placeholders/long road", songFolder},
		{"another form of an accent", "Songs/Cafe\u0301/Long Road", "Songs/Caf\u00e9/Long Road"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			write(t, dir, tc.there+"/old.gp", []byte("old"))
			before := everything(t, dir)

			incoming := &content{pieces: []string{"one\x00", "\r\ntwo"}}

			got, err := open(t, dir).Add(t.Context(), tc.asked, "lead.gp", incoming)
			check(t, err)

			if want := tc.there + "/lead.gp"; got != want {
				t.Errorf("path = %q, want %q", got, want)
			}

			requireNew(t, dir, before, tc.there+"/lead.gp")
			requireContent(t, dir, got, "one\x00\r\ntwo")
		})
	}
}

func TestOfFoldersWithOneNameTheExactOneIsTaken(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, folder := range []string{"SONGS", "Songs", "songs"} {
		if err := os.Mkdir(filepath.Join(dir, folder), 0o750); err != nil {
			t.Skipf("the file system takes these names for one: %v", err)
		}
	}

	got, err := open(t, dir).Add(t.Context(), "Songs", "lead.gp", strings.NewReader("new"))
	check(t, err)

	if got != "Songs/lead.gp" {
		t.Errorf("path = %q", got)
	}
}

func TestNewFoldersAndFilesHaveTheRightsOfTheFolder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	rights := os.ModeSetgid | 0o777 // more than the umask of a test leaves
	check(t, os.Chmod(dir, rights))
	before := everything(t, dir)

	got, err := open(t, dir).Add(t.Context(), songFolder, "lead.gp", strings.NewReader("new"))
	check(t, err)
	requireNew(t, dir, before, "Songs", "Songs/The Placeholders", songFolder, songFolder+"/lead.gp")

	for path, want := range map[string]fs.FileMode{
		"Songs": fs.ModeDir | rights, "Songs/The Placeholders": fs.ModeDir | rights, songFolder: fs.ModeDir | rights,
		got: 0o666,
	} {
		info, err := os.Stat(filepath.Join(dir, path))
		check(t, err)

		if info.Mode() != want {
			t.Errorf("rights of %q = %v, want %v", path, info.Mode(), want)
		}
	}
}

func TestATakenNameStaysAndTheNextOneIsUsed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, songFolder+"/lead.gp", []byte("old"))
	check(t, os.Mkdir(filepath.Join(dir, songFolder, "lead (2).gp"), 0o750))
	symlink(t, "nowhere", filepath.Join(dir, songFolder, "lead (3).gp"))
	before := everything(t, dir)

	got, err := open(t, dir).Add(t.Context(), songFolder, "lead.gp", strings.NewReader("new"))
	check(t, err)

	if want := songFolder + "/lead (4).gp"; got != want {
		t.Errorf("path = %q, want %q", got, want)
	}

	requireNew(t, dir, before, songFolder+"/lead (4).gp")
	requireContent(t, dir, got, "new")
}

func TestANameThatIsTakenAtTheLastMomentStays(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	incoming := &content{pieces: []string{"new"}, before: func(piece int) {
		if piece == 1 {
			write(t, dir, songFolder+"/lead.gp", []byte("of another program"))
		}
	}}

	got, err := open(t, dir).Add(t.Context(), songFolder, "lead.gp", incoming)
	check(t, err)

	if want := songFolder + "/lead (2).gp"; got != want {
		t.Errorf("path = %q, want %q", got, want)
	}

	requireContent(t, dir, got, "new")
	requireContent(t, dir, songFolder+"/lead.gp", "of another program")
}

func TestAnUnfinishedFileIsNotSeen(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	folder := open(t, dir)
	incoming := &content{pieces: []string{"one", "two"}, before: func(int) {
		listing, err := folder.Walk(t.Context())
		check(t, err)
		expect(t, listing, []string{}, nil, 0)

		if len(listing.Unfinished) != 1 {
			t.Errorf("unfinished = %q, want one", listing.Unfinished)
		}

		entries, err := os.ReadDir(filepath.Join(dir, songFolder))
		check(t, err)

		if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), ".tonesmith-") {
			t.Errorf("the folder holds %v, want the unfinished file alone", entries)
		}
	}}

	_, err := folder.Add(t.Context(), songFolder, "lead.gp", incoming)
	check(t, err)
	expect(t, walk(t, dir), []string{songFolder + "/lead.gp"}, nil, 0)
}

func TestAnInterruptedFileLeavesNothing(t *testing.T) {
	t.Parallel()

	errBroken := errors.New("connection lost")

	for _, at := range []int{0, 1, 2} {
		for _, isCancelled := range []bool{false, true} {
			// The folder of the artist is there and empty, and stays.
			for _, there := range []string{".", "Songs/The Placeholders", songFolder} {
				t.Run(fmt.Sprint(at, isCancelled, there), func(t *testing.T) {
					t.Parallel()

					dir := t.TempDir()
					check(t, os.MkdirAll(filepath.Join(dir, there), 0o750))
					before := everything(t, dir)
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()

					incoming, want := &content{pieces: []string{"one", "two"}[:at], err: errBroken}, errBroken
					if isCancelled { // and the content does not notice, not even at its end
						incoming, want = &content{pieces: []string{"one", "two"}, before: func(piece int) {
							if piece == at {
								cancel()
							}
						}}, context.Canceled
					}

					if _, err := open(t, dir).Add(ctx, songFolder, "lead.gp", incoming); !errors.Is(err, want) {
						t.Errorf("Add = %v, want %v", err, want)
					}

					requireNew(t, dir, before)
				})
			}
		}
	}
}

func TestANewFolderThatAnotherProgramUsesStays(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	incoming := &content{err: io.ErrUnexpectedEOF, before: func(int) {
		write(t, dir, "Songs/The Placeholders/other.gp", []byte("other"))
	}}

	if _, err := open(t, dir).Add(t.Context(), songFolder, "lead.gp", incoming); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Add = %v, want io.ErrUnexpectedEOF", err)
	}

	requireContent(t, dir, "Songs/The Placeholders/other.gp", "other")

	if _, err := os.Lstat(filepath.Join(dir, songFolder)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the empty folder of the song: %v, want it gone", err)
	}
}

func TestWhatTookThePlaceOfANewFolderStays(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	incoming := &content{err: io.ErrUnexpectedEOF, before: func(int) {
		check(t, os.Rename(filepath.Join(dir, songFolder), filepath.Join(dir, "moved")))
		write(t, dir, songFolder, []byte("other"))
	}}

	if _, err := open(t, dir).Add(t.Context(), songFolder, "lead.gp", incoming); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Add = %v, want io.ErrUnexpectedEOF", err)
	}

	requireContent(t, dir, songFolder, "other")
}

func TestNoLinkInThePlaceOfAFolderIsFollowed(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"Songs", "songs", "Songs/The Placeholders", songFolder} {
		for _, isInside := range []bool{false, true} {
			t.Run(fmt.Sprint(path, isInside), func(t *testing.T) {
				t.Parallel()

				dir, outside := t.TempDir(), t.TempDir()
				target := outside

				if isInside {
					write(t, dir, "Other/a.gp", []byte("a"))

					target = strings.Repeat("../", strings.Count(path, "/")) + "Other"
				}

				symlink(t, target, filepath.Join(dir, path))
				before, beforeOutside := everything(t, dir), everything(t, outside)

				_, err := open(t, dir).Add(t.Context(), songFolder, "lead.gp", strings.NewReader("new"))
				if !errors.Is(err, scan.ErrNotAFolder) {
					t.Errorf("Add = %v, want ErrNotAFolder", err)
				}

				requireNew(t, dir, before)
				requireNew(t, outside, beforeOutside)
			})
		}
	}
}

func TestAFileInThePlaceOfAFolderStays(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, songFolder, []byte("a file without an ending"))
	before := everything(t, dir)

	_, err := open(t, dir).Add(t.Context(), songFolder, "lead.gp", strings.NewReader("new"))
	if !errors.Is(err, scan.ErrNotAFolder) {
		t.Errorf("Add = %v, want ErrNotAFolder", err)
	}

	requireNew(t, dir, before)
}

func TestALinkThatTakesThePlaceOfTheFolderMeanwhileIsNotFollowed(t *testing.T) {
	t.Parallel()

	dir, outside := t.TempDir(), t.TempDir()
	write(t, dir, songFolder+"/old.gp", []byte("old"))
	before := everything(t, outside)
	incoming := &content{pieces: []string{"new"}, before: func(piece int) {
		if piece == 1 {
			check(t, os.Rename(filepath.Join(dir, songFolder), filepath.Join(dir, "moved")))
			symlink(t, outside, filepath.Join(dir, songFolder))
		}
	}}

	_, err := open(t, dir).Add(t.Context(), songFolder, "lead.gp", incoming)
	check(t, err)

	requireNew(t, outside, before)
	requireContent(t, dir, "moved/lead.gp", "new")
}

func TestAPlaceOrNameThatCannotBeIsRefused(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	before := everything(t, dir)

	for _, place := range []string{"", ".", "..", "../Songs", "Songs/../..", "/Songs", "Songs//a"} {
		_, err := open(t, dir).Add(t.Context(), place, "lead.gp", strings.NewReader("new"))
		if !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Add to %q = %v, want fs.ErrInvalid", place, err)
		}
	}

	_, err := open(t, dir).Add(t.Context(), songFolder, "...", strings.NewReader("new"))
	if !errors.Is(err, layout.ErrNoName) {
		t.Errorf("Add = %v, want ErrNoName", err)
	}

	requireNew(t, dir, before)
}

func TestAFolderWithoutTheRightToWriteIsSaidToBeSo(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, "Songs/old.gp", []byte("old"))
	forbid(t, dir, 0o500)
	forbid(t, filepath.Join(dir, "Songs"), 0o500)
	before := everything(t, dir)
	folder := open(t, dir)

	if err := folder.TryAdding(); !errors.Is(err, scan.ErrNotWritable) {
		t.Errorf("TryAdding = %v, want ErrNotWritable", err)
	}

	for _, place := range []string{"Songs", songFolder, "Other"} {
		_, err := folder.Add(t.Context(), place, "lead.gp", strings.NewReader("new"))
		if !errors.Is(err, scan.ErrNotWritable) {
			t.Errorf("Add to %q = %v, want ErrNotWritable", place, err)
		}
	}

	requireNew(t, dir, before)
}

func TestTryingToAddLeavesNothing(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, "a.gp", []byte("a"))
	before := everything(t, dir)

	check(t, open(t, dir).TryAdding())
	requireNew(t, dir, before)
}

func TestWhatTheSystemSaysIsToldApart(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		is     syscall.Errno
		isLink bool
		want   error // nil when it is neither
	}{
		{syscall.EACCES, false, scan.ErrNotWritable},
		{syscall.EPERM, false, scan.ErrNotWritable},
		{syscall.EROFS, false, scan.ErrNotWritable},
		{syscall.ENOSPC, false, scan.ErrNotWritable},
		{syscall.EDQUOT, false, scan.ErrNotWritable},
		{syscall.EIO, false, nil},
		{syscall.EPERM, true, scan.ErrNoHardLinks},
		{syscall.EOPNOTSUPP, true, scan.ErrNoHardLinks},
		{syscall.ENOSYS, true, scan.ErrNoHardLinks},
		{syscall.EACCES, true, scan.ErrNotWritable},
		{syscall.EIO, true, nil},
	} {
		var err error = &os.PathError{Op: "try", Path: "a", Err: tc.is}
		if tc.isLink {
			err = scan.LinkRefusal(err)
		}

		err = scan.Refusal(err)

		for _, kind := range []error{scan.ErrNotWritable, scan.ErrNoHardLinks} {
			if errors.Is(err, kind) != (kind == tc.want) { //nolint:errorlint // which of the two is asked for
				t.Errorf("%v (link: %t) = %v, want %v", tc.is, tc.isLink, err, tc.want)
			}
		}

		if !errors.Is(err, tc.is) {
			t.Errorf("%v lost its cause: %v", tc.is, err)
		}
	}
}

func TestOnlyOldUnfinishedFilesAreRemoved(t *testing.T) {
	t.Parallel()

	const id = "0198c0de-0000-7000-8000-00000000000"

	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	old := []string{leftOver, songFolder + "/" + leftOver}

	for _, name := range append([]string{
		"a.gp", songFolder + "/lead.gp", ".tonesmith-.part", ".tonesmith-notes.part", ".tonesmith-" + id + "2.PART",
		".tonesmith-" + id + "a.part.gp", "tonesmith-" + id + "2.part", ".tonesmith-" + strings.ToUpper(id) + "A.part",
		".tonesmith-{" + id + "2}.part", ".tonesmith-" + id + "3.part/kept.gp", ".hidden/" + leftOver,
	}, old...) {
		write(t, dir, name, []byte(name))
		check(t, os.Chtimes(filepath.Join(dir, name), now, now.Add(-24*time.Hour-time.Second)))
	}

	symlink(t, "a.gp", filepath.Join(dir, ".tonesmith-"+id+"4.part"))
	write(t, dir, ".tonesmith-"+id+"5.part", []byte("coming in"))
	check(t, os.Chtimes(filepath.Join(dir, ".tonesmith-"+id+"5.part"), now, now.Add(-24*time.Hour)))

	// The service was stopped after the file had its name and before the first name was gone.
	named, second := songFolder+"/named.gp", songFolder+"/.tonesmith-"+id+"6.part"
	write(t, dir, named, []byte("whole"))
	check(t, os.Chtimes(filepath.Join(dir, named), now, now.Add(-48*time.Hour)))
	check(t, os.Link(filepath.Join(dir, named), filepath.Join(dir, second)))

	want := everything(t, dir)
	for _, name := range append(old, second) {
		delete(want, name)
	}

	folder := open(t, dir)
	listing, err := folder.Walk(t.Context())
	check(t, err)
	check(t, folder.RemoveUnfinished(listing, now))
	requireNew(t, dir, want)

	check(t, folder.RemoveUnfinished(listing, now)) // what is gone meanwhile is no failure
}
