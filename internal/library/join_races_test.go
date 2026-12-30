package library_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove that what a user writes about a book while a reading joins it is never lost out of sight
// (003/FR-016).

// held is a transaction that keeps others waiting until it is let go.
type held struct{ letGo func() }

// hold does query in a transaction of its own.
func (f *fixture) hold(t *testing.T, query string, args ...any) held {
	t.Helper()

	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })

	if _, err = tx.Exec(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return held{letGo: func() {
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}}
}

// startWaiting starts do and returns its result, once it waits for a lock with a query like the given one or has ended.
func (f *fixture) startWaiting(t *testing.T, query string, do func() error) <-chan error {
	t.Helper()

	result := make(chan error, 1)
	ended := make(chan struct{})

	go func() {
		result <- do()

		close(ended)
	}()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		select {
		case <-ended:
			return result
		default:
		}

		if len(f.rows(t, `SELECT pid::text FROM pg_stat_activity WHERE datname = current_database()
			AND wait_event_type = 'Lock' AND query LIKE '`+query+`'`)) > 0 {
			return result
		}
	}

	t.Fatalf("nothing ever waited with %q", query)

	return nil
}

// equalPair is a joinedPair whose join was taken back and forgotten, so that the next reading joins the two.
func equalPair(t *testing.T) (f *fixture, book uuid.UUID) {
	t.Helper()

	f, book, tracks := joinedPair(t)
	f.undo(t, tracks, evenFolder)
	f.undo(t, tracks, evenFolder)
	requireNames(t, "decisions", f.joins(t))

	return f, book
}

func TestAChangeWhileItsBookIsJoinedStaysInSight(t *testing.T) {
	t.Parallel()

	const (
		lockedEntries = "%FROM entries%FOR UPDATE%"
		// hidden are the changes that no page shows.
		hidden = `SELECT id::text FROM entries WHERE (own_description IS NOT NULL OR paper)
			AND id IN (SELECT id FROM entries_set_aside)`
	)

	apart := []string{"Ann Example|Chords|" + evenBook, "Ann Example|Chords|" + evenTrack}

	for _, change := range []string{`own_description = 'Mine'`, `paper = true`} {
		t.Run("the change first, "+change, func(t *testing.T) {
			t.Parallel()

			f, book := equalPair(t)
			changing := f.hold(t, `UPDATE entries SET `+change+` WHERE id = $1`, f.entryOfFile(t, evenTrack))
			read := f.startWaiting(t, lockedEntries, func() error { return f.readings.Read(t.Context(), book) })
			changing.letGo()

			if err := <-read; err != nil {
				t.Fatalf("Read: %v", err)
			}

			requireNames(t, "changes out of sight", f.rows(t, hidden))
			f.requireEntriesNow(t, "after both", apart...)
		})
	}

	mine := "Mine"

	for name, tc := range map[string]struct {
		file string
		want error
	}{
		"the join first, a change of the book that is taken": {evenTrack, library.ErrEntryNotFound},
		"the join first, a change of the one that takes it":  {evenBook, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, book := equalPair(t)
			entry := f.entryOfFile(t, tc.file)

			// The join is decided then, but not yet stored.
			storing := f.hold(t, `LOCK TABLE placements IN SHARE MODE`)
			read := f.startWaiting(t, "%INSERT INTO placements%", func() error {
				return f.readings.Read(t.Context(), book)
			})
			changed := f.startWaiting(t, lockedEntries, func() error {
				_, err := library.NewEntries(store.NewDB(f.pool)).Change(
					t.Context(), f.owner, false, entry, library.EntryChange{Description: &mine},
				)

				return err //nolint:wrapcheck // the test compares it
			})
			storing.letGo()

			if err := <-read; err != nil {
				t.Fatalf("Read: %v", err)
			}

			if err := <-changed; !errors.Is(err, tc.want) {
				t.Errorf("Change() = %v, want %v", err, tc.want)
			}

			requireNames(t, "changes out of sight", f.rows(t, hidden))
			f.requireEntriesNow(t, "after both", evenJoined)
		})
	}
}

// Who shares a library no more, or disconnects it, gives its entries a place in another shared library. They hold the
// lock of the first one then and refer to the other, so a join that waits for the first must not keep them from that.
func TestALibraryCanBeReferredToDuringAJoin(t *testing.T) {
	t.Parallel()

	f, book := equalPair(t)
	storing := f.hold(t, `LOCK TABLE placements IN SHARE MODE`)
	read := f.startWaiting(t, "%INSERT INTO placements%", func() error { return f.readings.Read(t.Context(), book) })

	if _, err := f.pool.Exec(t.Context(), `SELECT 1 FROM libraries FOR KEY SHARE NOWAIT`); err != nil {
		t.Errorf("referring to the libraries: %v", err)
	}

	storing.letGo()

	if err := <-read; err != nil {
		t.Fatalf("Read: %v", err)
	}

	f.requireEntriesNow(t, "after the join", evenJoined)
}
