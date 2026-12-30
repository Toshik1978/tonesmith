package library_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove who can open a file of a library (003/FR-025, 003/SC-008), and that nothing but a file
// that lies in it is opened.

// readFolder returns a fixture with a library in the folder Ada that holds the given files and was read. The content
// of each file is its name.
func readFolder(t *testing.T, names ...string) (*fixture, *library.Files) {
	t.Helper()

	f := newFixture(t, "Ada")
	for _, name := range names {
		f.write(t, name, name)
	}

	f.read(t, f.connect(t, f.path("Ada")).ID, "ready")

	return f, library.NewFiles(store.NewDB(f.pool), []string{f.root})
}

func (f *fixture) fileID(t *testing.T, name string) uuid.UUID {
	t.Helper()

	var id uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `SELECT id FROM files WHERE path = $1`, name).Scan(&id); err != nil {
		t.Fatalf("looking up %s: %v", name, err)
	}

	return id
}

// requireOpens opens the file for the user and compares its content with want.
func requireOpens(t *testing.T, files *library.Files, user, id uuid.UUID, want string) library.OpenFile {
	t.Helper()

	file, err := files.Open(t.Context(), user, id)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer file.Content.Close()

	content, err := io.ReadAll(file.Content)
	if err != nil || string(content) != want {
		t.Errorf("the content is %q, %v, want %q", content, err, want)
	}

	return file
}

func requireNotOpened(t *testing.T, files *library.Files, user, id uuid.UUID, want error) {
	t.Helper()

	file, err := files.Open(t.Context(), user, id)
	if err == nil {
		_ = file.Content.Close()
	}

	if !errors.Is(err, want) {
		t.Errorf("Open = %v, want %v", err, want)
	}
}

func TestAFileIsOpenedWithItsNameAndTime(t *testing.T) {
	t.Parallel()

	const song, waiting = "Songs/Ada/One.gp", "Old stuff/Zebra.epub"

	f, files := readFolder(t, song, waiting)
	changed := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	if err := os.Chtimes(f.file(song), changed, changed); err != nil {
		t.Fatal(err)
	}

	file := requireOpens(t, files, f.owner, f.fileID(t, song), song)
	if file.Name != "One.gp" || !file.ModTime.Equal(changed) {
		t.Errorf("the file is %q of %v, want One.gp of %v", file.Name, file.ModTime, changed)
	}

	requireOpens(t, files, f.owner, f.fileID(t, waiting), waiting) // It has no entry.
}

func TestAFileOfAnotherUserIsAsOneThatDoesNotExist(t *testing.T) {
	t.Parallel()

	const song = "Songs/Ada/One.gp"

	f, files := readFolder(t, song)
	id := f.fileID(t, song)

	requireNotOpened(t, files, f.admin, id, library.ErrFileNotFound)
	requireNotOpened(t, files, f.owner, uuid.NewV7(), library.ErrFileNotFound)

	f.exec(t, `UPDATE libraries SET owner_id = NULL, shared_at = now()`)
	requireOpens(t, files, f.admin, id, song)
}

// What the last reading saw does not count: the file is there again.
func TestAFileThatWasMissingIsOpenedWhenItIsThere(t *testing.T) {
	t.Parallel()

	const song = "Songs/Ada/One.gp"

	f, files := readFolder(t, song)
	f.exec(t, `UPDATE files SET missing_since = now()`)
	f.exec(t, `UPDATE libraries SET state = 'unreachable'`)

	requireOpens(t, files, f.owner, f.fileID(t, song), song)
}

func TestAFileThatIsNotThereIsMissing(t *testing.T) {
	t.Parallel()

	const song = "Songs/Ada/One.gp"

	// Each change is made with the file, the folder of the library and one outside the root that holds the same file.
	for name, change := range map[string]func(file, folder, outside string) error{
		"deleted":          func(file, _, _ string) error { return os.Remove(file) },
		"the library gone": func(_, folder, _ string) error { return os.RemoveAll(folder) },
		"a folder in its place": func(file, _, _ string) error {
			return errors.Join(os.Remove(file), os.Mkdir(file, 0o750))
		},
		// Opening one would wait for somebody who writes into it.
		"a pipe in its place": func(file, _, _ string) error {
			return errors.Join(os.Remove(file), syscall.Mkfifo(file, 0o600))
		},
		"a link out of the library": func(file, _, outside string) error {
			return errors.Join(os.Remove(file), os.Symlink(filepath.Join(outside, song), file))
		},
		"a folder that is a link out of the library": func(_, folder, outside string) error {
			songs := filepath.Join(folder, "Songs")

			return errors.Join(os.RemoveAll(songs), os.Symlink(filepath.Join(outside, "Songs"), songs))
		},
		"a library that is a link out of the roots": func(_, folder, outside string) error {
			return errors.Join(os.RemoveAll(folder), os.Symlink(outside, folder))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, files := readFolder(t, song)
			id := f.fileID(t, song)

			mkdir(t, filepath.Join(f.outside, "Songs", "Ada"))

			err := errors.Join(
				os.WriteFile(filepath.Join(f.outside, song), nil, 0o600),
				change(f.file(song), f.path("Ada"), f.outside),
			)
			if err != nil {
				t.Fatal(err)
			}

			requireNotOpened(t, files, f.owner, id, library.ErrFileMissing)
			requireNotOpened(t, files, f.admin, id, library.ErrFileNotFound)
		})
	}
}
