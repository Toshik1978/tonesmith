package jobs_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/jobs"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that libraries are read by themselves (003/FR-007).

type librariesFixture struct {
	*fixture

	libraries *library.Libraries
	root      string
	owner     uuid.UUID
}

func newLibrariesFixture(t *testing.T) *librariesFixture {
	t.Helper()

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolving the folder of the test: %v", err)
	}

	pool, capture := testutil.MigratedPool(t), testutil.NewLogCapture(t, observability.WithCorrelation)
	db, registry, roots := store.NewDB(pool), jobs.NewRegistry(), []string{root}

	err = jobs.RegisterLibraries(registry, db, library.NewReadings(library.ReadingsConfig{
		DB: db, Roots: roots, Clock: clock.RealClock{}, Facts: facts.NewReaders(),
		Logger: capture.Logger(),
	}))
	if err != nil {
		t.Fatalf("RegisterLibraries: %v", err)
	}

	client, err := jobs.New(jobs.Config{
		Pool: pool, Logger: capture.Logger(), Random: clock.NewFakeRandom(), Registry: registry,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	f := &librariesFixture{
		fixture: &fixture{pool: pool, capture: capture, client: client}, root: root, owner: uuid.NewV7(),
		libraries: library.NewLibraries(library.Config{
			DB: db, Roots: roots, Clock: clock.RealClock{}, EnqueueReading: client.EnqueueReading,
		}),
	}

	_, err = pool.Exec(t.Context(), `INSERT INTO users (id, email, display_name, status, created_at)
		VALUES ($1, 'ada@example.com', 'Ada', 'active', now())`, f.owner)
	if err != nil {
		t.Fatalf("storing a user: %v", err)
	}

	return f
}

// connect connects a new folder with one tab.
func (f *librariesFixture) connect(t *testing.T, name string) uuid.UUID {
	t.Helper()

	folder := filepath.Join(f.root, name)
	if err := os.MkdirAll(filepath.Join(folder, "Exercises"), 0o750); err != nil {
		t.Fatalf("making a folder: %v", err)
	}

	if err := os.WriteFile(filepath.Join(folder, "Exercises", "Scales.gp"), []byte(name), 0o600); err != nil {
		t.Fatalf("writing a file: %v", err)
	}

	connected, err := f.libraries.Connect(t.Context(), f.owner, library.ConnectInput{
		OwnerID: f.owner, Name: name, Path: folder,
	}, auth.ClientInfo{})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	return connected.ID
}

func (f *librariesFixture) count(t *testing.T, query string) int {
	t.Helper()

	var n int
	if err := f.pool.QueryRow(t.Context(), query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return n
}

// waitFor waits until query counts want.
func (f *librariesFixture) waitFor(t *testing.T, want int, query string) {
	t.Helper()

	for deadline := time.Now().Add(waitTimeout); f.count(t, query) != want; {
		if time.Now().After(deadline) {
			t.Fatalf("%s is not %d\nlogs: %s", query, want, f.capture.String())
		}

		time.Sleep(20 * time.Millisecond)
	}
}

const readyLibraries = `SELECT count(*) FROM libraries WHERE state = 'ready'`

func TestLibrariesAreReadAtTheStartAndWhenTheyAreConnected(t *testing.T) {
	t.Parallel()

	f := newLibrariesFixture(t)
	f.connect(t, "Tabs")
	f.connect(t, "Lessons")

	// Without the jobs of the connections only the one that runs at the start can read them.
	if _, err := f.pool.Exec(t.Context(), `DELETE FROM river_job`); err != nil {
		t.Fatalf("emptying the queue: %v", err)
	}

	f.start(t)
	f.waitFor(t, 2, readyLibraries)

	f.connect(t, "Books")
	f.waitFor(t, 3, readyLibraries)

	if f.capture.Contains("Scales") || f.capture.Contains(f.root) {
		t.Errorf("the log holds the name of a file or folder:\n%s", f.capture.String())
	}
}

func TestALibraryHasAtMostOneReadingThatWaits(t *testing.T) {
	t.Parallel()

	f := newLibrariesFixture(t)
	id := f.connect(t, "Tabs")
	f.connect(t, "Lessons")

	err := store.NewDB(f.pool).InTx(t.Context(), func(tx store.Tx) error {
		return f.client.EnqueueReading(t.Context(), tx, id)
	})
	if err != nil {
		t.Fatalf("EnqueueReading: %v", err)
	}

	if got := f.count(t, `SELECT count(*) FROM river_job WHERE kind = 'read_library'`); got != 2 {
		t.Errorf("%d readings wait, want one for each of the 2 libraries", got)
	}

	// A finished one does not keep the next from being enqueued.
	f.start(t)
	f.waitFor(t, 2, readyLibraries)
	f.waitFor(t, 0, `SELECT count(*) FROM river_job WHERE state <> 'completed'`)

	before := f.count(t, `SELECT count(*) FROM river_job WHERE kind = 'read_library'`)

	err = store.NewDB(f.pool).InTx(context.Background(), func(tx store.Tx) error {
		return f.client.EnqueueReading(t.Context(), tx, id)
	})
	if err != nil {
		t.Fatalf("EnqueueReading: %v", err)
	}

	if got := f.count(t, `SELECT count(*) FROM river_job WHERE kind = 'read_library'`); got != before+1 {
		t.Errorf("%d readings after another was asked for, want %d", got, before+1)
	}
}
