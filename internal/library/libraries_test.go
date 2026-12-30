package library_test

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what an administrator does to libraries: connecting a folder below the roots and no
// other, listing, renaming and disconnecting (003/FR-001, 003/FR-002, 003/FR-005).

func connectedAt() time.Time { return time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC) }

func adminClient() auth.ClientInfo { return auth.ClientInfo{IP: netip.MustParseAddr("192.0.2.7")} }

type fixture struct {
	pool      *pgxpool.Pool
	libraries *library.Libraries
	readings  *library.Readings
	clock     *clock.FakeClock
	capture   *testutil.LogCapture
	enqueued  chan uuid.UUID // the libraries whose first reading was asked for
	root      string         // the only root that is there, without links in its path
	outside   string         // a folder next to the root
	admin     uuid.UUID
	owner     uuid.UUID
}

// newFixture returns the service on a database of its own, with a root that holds the given folders.
func newFixture(t *testing.T, folders ...string) *fixture {
	t.Helper()

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolving the folder of the test: %v", err)
	}

	pool := testutil.MigratedPool(t)
	f := &fixture{
		pool: pool, root: filepath.Join(base, "music"), outside: filepath.Join(base, "music-private"),
		clock: clock.NewFakeClock(connectedAt()), capture: testutil.NewLogCapture(t),
		enqueued: make(chan uuid.UUID, 10),
	}
	db, roots := store.NewDB(pool), []string{f.root, filepath.Join(base, "unmounted")}
	f.libraries = library.NewLibraries(library.Config{
		DB: db, Roots: roots, Clock: f.clock,
		EnqueueReading: func(_ context.Context, _ store.Tx, id uuid.UUID) error {
			f.enqueued <- id

			return nil
		},
	})
	f.readings = library.NewReadings(library.ReadingsConfig{
		DB: db, Roots: roots, Clock: f.clock, Facts: facts.NewReaders(), Logger: f.capture.Logger(),
	})
	f.admin, f.owner = f.newUser(t), f.newUser(t)

	mkdir(t, f.root)
	mkdir(t, f.outside)

	for _, folder := range folders {
		mkdir(t, f.path(folder))
	}

	return f
}

func (f *fixture) path(name string) string { return filepath.Join(f.root, name) }

func (f *fixture) newUser(t *testing.T) uuid.UUID {
	t.Helper()

	id := uuid.NewV7()

	err := dbq.New(f.pool).CreateUser(t.Context(), dbq.CreateUserParams{
		ID: id, Email: id.String() + "@example.com", DisplayName: "Ada", CreatedAt: connectedAt(),
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	return id
}

func (f *fixture) tryConnect(path string) (library.Library, error) {
	connected, err := f.libraries.Connect(context.Background(), f.admin, library.ConnectInput{
		OwnerID: f.owner, Name: "Guitar", Path: path,
	}, adminClient())
	if err != nil {
		return library.Library{}, fmt.Errorf("Connect: %w", err)
	}

	return connected, nil
}

func (f *fixture) connect(t *testing.T, path string) library.Library {
	t.Helper()

	connected, err := f.tryConnect(path)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	return connected
}

func (f *fixture) list(t *testing.T) []library.Library {
	t.Helper()

	list, err := f.libraries.List(t.Context())
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	return list
}

// folders returns the names below parent.
func (f *fixture) folders(t *testing.T, parent string) []string {
	t.Helper()

	folders, err := f.libraries.Folders(t.Context(), parent)
	if err != nil {
		t.Fatalf("Folders: %v", err)
	}

	names := make([]string, len(folders))
	for i, folder := range folders {
		names[i] = folder.Name
	}

	return names
}

// events returns the whole rows of the security events as text, oldest first.
func (f *fixture) events(t *testing.T) []string {
	t.Helper()

	var events []string

	err := f.pool.QueryRow(t.Context(), `SELECT coalesce(array_agg(concat_ws(' ', kind, actor_user_id, target_user_id,
		host(ip), detail) ORDER BY id), '{}') FROM security_events`).Scan(&events)
	if err != nil {
		t.Fatalf("reading the events: %v", err)
	}

	return events
}

func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()

	if _, err := f.pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(path, 0o750); err != nil {
		t.Fatalf("making a folder: %v", err)
	}
}

// lock takes every right to the folder at path away until the test ends.
func lock(t *testing.T, path string) {
	t.Helper()

	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("taking the rights away: %v", err)
	}

	t.Cleanup(func() {
		if err := os.Chmod(path, 0o700); err != nil {
			t.Errorf("giving the rights back: %v", err)
		}
	})
}

func symlink(t *testing.T, target, path string) {
	t.Helper()

	if err := os.Symlink(target, path); err != nil {
		t.Fatalf("making a link: %v", err)
	}
}

func requireNames(t *testing.T, what string, got []string, want ...string) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestAFolderIsConnectedForAUserAndListed(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	connected, err := f.libraries.Connect(t.Context(), f.admin, library.ConnectInput{
		OwnerID: f.owner, Name: "  Guitar ", Path: f.path("Ada"),
	}, adminClient())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	want := library.Library{
		ID: connected.ID, OwnerID: f.owner, Name: "Guitar", Kind: "folder", Path: f.path("Ada"), State: "new",
	}
	if connected != want {
		t.Errorf("Connect = %+v, want %+v", connected, want)
	}

	if list := f.list(t); len(list) != 1 || list[0] != want {
		t.Errorf("List = %+v, want only %+v", list, want)
	}

	if len(f.enqueued) != 1 || <-f.enqueued != connected.ID {
		t.Error("the first reading of the library was not asked for, once")
	}

	// The whole event: who, for whom and from where, and not the path.
	requireNames(t, "events", f.events(t),
		"library_connected "+f.admin.String()+" "+f.owner.String()+" 192.0.2.7 {}")
}

func TestConnectRefusesWhatItCannotConnect(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")

	for name, tc := range map[string]struct {
		change func(input *library.ConnectInput)
		want   error
	}{
		"a library of everyone, unconfirmed": {
			func(input *library.ConnectInput) { input.OwnerID = uuid.Nil() }, library.ErrSharingUnconfirmed,
		},
		"a plain folder with a tag": {
			func(input *library.ConnectInput) { input.Tag = "Guitar" }, library.ErrInvalidTag,
		},
		"an empty name": {
			func(input *library.ConnectInput) { input.Name = " " }, library.ErrInvalidName,
		},
		"a name of 81 characters": {
			func(input *library.ConnectInput) { input.Name = strings.Repeat("a", 81) }, library.ErrInvalidName,
		},
		"an owner who does not exist": {
			func(input *library.ConnectInput) { input.OwnerID = uuid.NewV7() }, library.ErrOwnerNotFound,
		},
	} {
		input := library.ConnectInput{OwnerID: f.owner, Name: "Guitar", Path: f.path("Ada")}
		tc.change(&input)

		if _, err := f.libraries.Connect(t.Context(), f.admin, input, adminClient()); !errors.Is(err, tc.want) {
			t.Errorf("%s: Connect = %v, want %v", name, err, tc.want)
		}
	}

	if list, events := f.list(t), f.events(t); len(list) != 0 || len(events) != 0 {
		t.Errorf("refused, but there are libraries %+v and events %q", list, events)
	}
}

// A folder outside the roots is refused like one that is not there, whichever way a path leads to it, and neither the
// refusal nor its text tells the path.
func TestOnlyFoldersWithinTheRootsAreReached(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	mkdir(t, filepath.Join(f.outside, "secret"))
	symlink(t, f.outside, f.path("way-out"))

	if err := os.WriteFile(f.path("song.gp"), nil, 0o600); err != nil {
		t.Fatalf("writing a file: %v", err)
	}

	for name, path := range map[string]string{
		"a folder next to the root":      f.outside,
		"a folder around the root":       filepath.Dir(f.root),
		"steps up":                       f.root + "/../music-private",
		"steps out and back in":          f.outside + "/../music/Ada",
		"a link that leads out":          f.path("way-out"),
		"a folder behind such a link":    f.path("way-out/secret"),
		"a folder that is not there":     f.path("Grace"),
		"a file":                         f.path("song.gp"),
		"a path that is not absolute":    "music/Ada",
		"a root that is not there":       filepath.Join(filepath.Dir(f.root), "unmounted"),
		"a folder outside, not there":    "/no-such-folder",
		"a path that no system can have": f.path("a\x00b"),
	} {
		_, connectErr := f.tryConnect(path)
		_, foldersErr := f.libraries.Folders(t.Context(), path)

		for operation, err := range map[string]error{"Connect": connectErr, "Folders": foldersErr} {
			if !errors.Is(err, library.ErrFolderNotFound) {
				t.Errorf("%s: %s = %v, want ErrFolderNotFound", name, operation, err)
			} else if strings.Contains(err.Error(), "music") {
				t.Errorf("%s: the error of %s tells the path: %v", name, operation, err)
			}
		}
	}

	if _, err := f.tryConnect(""); !errors.Is(err, library.ErrFolderNotFound) {
		t.Errorf("no path: Connect = %v, want ErrFolderNotFound", err)
	}
}

// Missing rights are the usual mistake with a mount, so within the roots the administrator is told, for a root as well.
// Outside them the refusal does not tell that something is there.
func TestAFolderWithoutTheRightToListItIsNamedOnlyWithinTheRoots(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root may list every folder")
	}

	f := newFixture(t, "Ada")
	requireRefusal := func(path string, want error) {
		t.Helper()

		_, connectErr := f.tryConnect(path)
		_, foldersErr := f.libraries.Folders(t.Context(), path)

		for operation, err := range map[string]error{"Connect": connectErr, "Folders": foldersErr} {
			if !errors.Is(err, want) || strings.Contains(err.Error(), "music") {
				t.Errorf("%s = %v, want %v without the path", operation, err, want)
			}
		}
	}

	lock(t, f.path("Ada"))
	lock(t, f.outside)
	requireRefusal(f.path("Ada"), library.ErrFolderUnreadable)
	requireRefusal(f.outside, library.ErrFolderNotFound)

	lock(t, f.root)
	requireRefusal(f.root, library.ErrFolderUnreadable)
	requireNames(t, "roots", f.folders(t, ""), f.root)
}

// The whole file system cannot be a library, so it is not offered as one.
func TestTheTopOfTheFileSystemIsNotOffered(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.libraries = library.NewLibraries(library.Config{
		DB: store.NewDB(f.pool), Roots: []string{"/", f.root}, Clock: clock.NewFakeClock(connectedAt()),
	})

	requireNames(t, "roots", f.folders(t, ""), f.root)
}

// One folder is in one library at most, whoever owns it and under whatever name it is given.
func TestAFolderInsideOrAroundALibraryIsRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada/Books/Theory", "Ada/Books 2")
	symlink(t, f.path("Ada/Books"), f.path("alias"))
	f.connect(t, f.path("alias"))

	if got := f.list(t)[0].Path; got != f.path("Ada/Books") {
		t.Errorf("the stored path is %q, want the resolved one", got)
	}

	f.owner = f.newUser(t)

	for _, path := range []string{"Ada/Books", "alias", "Ada/Books/Theory", "Ada", ""} {
		if _, err := f.tryConnect(f.path(path)); !errors.Is(err, library.ErrFolderTaken) {
			t.Errorf("Connect(%q) = %v, want ErrFolderTaken", path, err)
		}
	}

	f.connect(t, f.path("Ada/Books 2")) // only its name begins alike
}

// Asking goes through the same queue as the first reading, which keeps one that waits or runs from being doubled.
func TestAReadingIsAskedForOnlyForALibraryThatIsThere(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	connected := f.connect(t, f.path("Ada"))
	<-f.enqueued

	if err := f.libraries.ReadNow(t.Context(), connected.ID); err != nil {
		t.Fatalf("ReadNow: %v", err)
	}

	if len(f.enqueued) != 1 || <-f.enqueued != connected.ID {
		t.Error("the reading of the library was not asked for, once")
	}

	if err := f.libraries.ReadNow(t.Context(), uuid.NewV7()); !errors.Is(err, library.ErrLibraryNotFound) {
		t.Errorf("ReadNow of an unknown library = %v, want ErrLibraryNotFound", err)
	}

	if len(f.enqueued) != 0 {
		t.Error("a reading of an unknown library was asked for")
	}
}

func TestOfTwoNestedFoldersConnectedAtOnceOneIsRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada/Books")

	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Held here, the lock lets both get as far as they can before either stores anything.
	if err = dbq.New(tx).LockLibraryPaths(t.Context()); err != nil {
		t.Fatalf("LockLibraryPaths: %v", err)
	}

	results := make(chan error, 2)

	for _, path := range []string{"Ada", "Ada/Books"} {
		go func() {
			_, connectErr := f.tryConnect(f.path(path))
			results <- connectErr
		}()
	}

	testutil.AwaitLockWaiters(t, f.pool, 2)

	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	first, second := <-results, <-results
	if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), library.ErrFolderTaken) {
		t.Errorf("Connect = %v and %v, want one ErrFolderTaken", first, second)
	}
}

func TestTheRootItselfCanBeConnected(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	f.connect(t, f.root)

	requireNames(t, "roots", f.folders(t, ""))
}

func TestFoldersAreOfferedOneLevelAtATime(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada/Books/Theory", "Ada/Tabs", "Grace", ".hidden", "_ignored")
	symlink(t, f.path("Grace"), f.path("link"))

	if err := os.WriteFile(f.path("song.gp"), nil, 0o600); err != nil {
		t.Fatalf("writing a file: %v", err)
	}

	requireNames(t, "roots", f.folders(t, ""), f.root)
	requireNames(t, "folders of the root", f.folders(t, f.root), "Ada", "Grace")

	below, err := f.libraries.Folders(t.Context(), f.path("Ada"))
	want := []library.Folder{{Name: "Books", Path: f.path("Ada/Books")}, {Name: "Tabs", Path: f.path("Ada/Tabs")}}

	if err != nil || !slices.Equal(below, want) {
		t.Errorf("Folders = %+v, %v; want %+v", below, err, want)
	}

	f.connect(t, f.path("Ada/Books"))

	requireNames(t, "folders around a connected one", f.folders(t, f.root), "Ada", "Grace")
	requireNames(t, "folders beside a connected one", f.folders(t, f.path("Ada")), "Tabs")
}

// What is in a library is its owner's: an administrator who guesses a name learns nothing from the answer.
func TestNothingIsToldAboutWhatIsInAConnectedFolder(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada/Lessons", "Ada/Locked")
	symlink(t, f.path("Ada"), f.path("alias"))
	lock(t, f.path("Ada/Locked"))
	f.connect(t, f.path("Ada"))

	for _, folder := range []string{"Ada", "Ada/Lessons", "Ada/Locked", "Ada/Guess", "alias/Lessons", "alias/Guess"} {
		if _, err := f.libraries.Folders(t.Context(), f.path(folder)); !errors.Is(err, library.ErrFolderNotFound) {
			t.Errorf("Folders(%q) = %v, want ErrFolderNotFound", folder, err)
		}
	}
}

func TestALibraryGetsAnotherName(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	id := f.connect(t, f.path("Ada")).ID

	rename := func(id uuid.UUID, name string) error {
		return f.libraries.Change(t.Context(), f.admin, id, library.ChangeInput{Name: &name}, adminClient())
	}

	if err := rename(id, " Lessons "); err != nil {
		t.Fatalf("Change: %v", err)
	}

	if err := rename(id, ""); !errors.Is(err, library.ErrInvalidName) {
		t.Errorf("Change to no name = %v, want ErrInvalidName", err)
	}

	if err := rename(uuid.NewV7(), "Lessons"); !errors.Is(err, library.ErrLibraryNotFound) {
		t.Errorf("Change of an unknown library = %v, want ErrLibraryNotFound", err)
	}

	if got := f.list(t)[0].Name; got != "Lessons" {
		t.Errorf("name = %q, want Lessons", got)
	}
}

// The entries of a library go with it, corrected or not. What has a file elsewhere or was made by hand stays, and so
// does what never was in this library.
func TestDisconnectingRemovesTheLibraryAndItsEntries(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada", "Books")
	gone, other := f.connect(t, f.path("Ada")).ID, f.connect(t, f.path("Books")).ID

	entry := func(title string, byHand bool, libraries ...uuid.UUID) {
		id := uuid.NewV7()
		f.exec(t, `INSERT INTO entries (id, owner_id, kind, title, own_title, guessed, by_hand)
			VALUES ($1, $2, 'book', $3, 'Corrected', false, $4)`, id, f.owner, title, byHand)

		for _, libraryID := range libraries {
			f.exec(t, `INSERT INTO files
				(id, library_id, path, size, modified_at, identity, kind, facts_state, entry_id)
				VALUES ($1, $2, $3, 1, $4, sha256(''), 'document', 'waiting', $5)`,
				uuid.NewV7(), libraryID, title+".pdf", connectedAt(), id)
		}
	}

	entry("only here", false, gone)
	entry("in both", false, gone, other)
	entry("by hand", true, gone)
	entry("elsewhere", false, other)
	entry("without files", false)

	if err := f.libraries.Disconnect(t.Context(), f.admin, gone, adminClient()); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}

	var titles []string

	err := f.pool.QueryRow(t.Context(), `SELECT array_agg(title ORDER BY title) FROM entries`).Scan(&titles)
	if err != nil {
		t.Fatalf("reading the entries: %v", err)
	}

	requireNames(t, "entries", titles, "by hand", "elsewhere", "in both", "without files")

	list := f.list(t)
	if len(list) != 1 || list[0].ID != other || list[0].Files != 2 {
		t.Errorf("List = %+v, want only the other library with its 2 files", list)
	}

	if _, err = os.Stat(f.path("Ada")); err != nil {
		t.Errorf("the folder is gone: %v", err)
	}

	requireNames(t, "last event", f.events(t)[2:],
		"library_disconnected "+f.admin.String()+" "+f.owner.String()+" 192.0.2.7 {}")

	err = f.libraries.Disconnect(t.Context(), f.admin, gone, adminClient())
	if !errors.Is(err, library.ErrLibraryNotFound) || len(f.events(t)) != 3 {
		t.Errorf("Disconnect again = %v with %d events, want ErrLibraryNotFound and still 3", err, len(f.events(t)))
	}
}
