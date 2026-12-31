package library_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove that files can be added only where an administrator allowed it, to a plain folder of one
// user that can be written to, until it gets another audience (004/FR-017), and that this is recorded (004/FR-024).

// allowAdding says, as the administrator f.admin, whether files may be added to the library id.
func (f *fixture) allowAdding(id uuid.UUID, allowed bool) error {
	err := f.libraries.Change(
		context.Background(), f.admin, id, library.ChangeInput{AcceptsFiles: &allowed}, adminClient(),
	)
	if err != nil {
		return fmt.Errorf("Change: %w", err)
	}

	return nil
}

func (f *fixture) allow(t *testing.T, id uuid.UUID) {
	t.Helper()

	if err := f.allowAdding(id, true); err != nil {
		t.Fatalf("allowing: %v", err)
	}
}

// requireAccepts checks whether files may be added to the only library.
func (f *fixture) requireAccepts(t *testing.T, want bool) {
	t.Helper()

	if list := f.list(t); len(list) != 1 || list[0].AcceptsFiles != want {
		t.Errorf("libraries = %+v, want one that accepts files: %t", list, want)
	}
}

func TestAddingIsAllowedAndEnded(t *testing.T) {
	t.Parallel()

	f, id := newReadFixture(t)
	f.requireAccepts(t, false)

	before := snapshot(t, f.path("Ada"))

	f.allow(t, id)
	f.allow(t, id) // which is so already
	f.requireAccepts(t, true)

	after := snapshot(t, f.path("Ada"))
	delete(before, f.path("Ada")) // whose time is another after the trial
	delete(after, f.path("Ada"))

	if !maps.Equal(before, after) {
		t.Errorf("the trial changed the folder: %v, want %v", after, before)
	}

	// Out of reach, so that nothing can be tried.
	if err := os.Rename(f.path("Ada"), f.path("Away")); err != nil {
		t.Fatalf("moving the folder: %v", err)
	}

	for range 2 {
		if err := f.allowAdding(id, false); err != nil {
			t.Fatalf("ending: %v", err)
		}
	}

	f.requireAccepts(t, false)

	who := " " + f.admin.String() + " " + f.owner.String() + " 192.0.2.7 {}"
	requireNames(t, "events", f.events(t)[1:], "library_adding_allowed"+who, "library_adding_ended"+who)
}

func TestAddingIsRefusedWhereNoFileCanBeMade(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root may write to every folder")
	}

	f, id := newReadFixture(t)

	if err := os.Chmod(f.path("Ada"), 0o500); err != nil {
		t.Fatalf("taking the right to write away: %v", err)
	}

	if err := f.allowAdding(id, true); !errors.Is(err, library.ErrLibraryNotWritable) {
		t.Errorf("without the right to write: %v, want ErrLibraryNotWritable", err)
	}

	f.read(t, id, "ready") // 004/FR-024: the right to write is needed for nothing else

	if err := os.Chmod(f.path("Ada"), 0o700); err != nil {
		t.Fatalf("giving the right back: %v", err)
	}

	if err := os.Rename(f.path("Ada"), f.path("Away")); err != nil {
		t.Fatalf("moving the folder: %v", err)
	}

	if err := f.allowAdding(id, true); !errors.Is(err, library.ErrLibraryNotWritable) {
		t.Errorf("out of reach: %v, want ErrLibraryNotWritable", err)
	}

	f.requireAccepts(t, false)

	if events := f.events(t); len(events) != 1 {
		t.Errorf("events = %q, want only that it was connected", events)
	}
}

func TestAddingIsForAPlainFolderOfOneUserOnly(t *testing.T) {
	t.Parallel()

	calibre, calibreID := calibreOf(t, chords())
	shared, sharedID := ownRead(t, songFile)
	shared.share(t, sharedID)

	for name, one := range map[string]struct {
		*fixture

		id uuid.UUID
	}{"of Calibre": {calibre, calibreID}, "of everyone": {shared, sharedID}} {
		before, events := snapshot(t, one.root), len(one.events(t))

		if err := one.allowAdding(one.id, true); !errors.Is(err, library.ErrLibraryNotEligible) {
			t.Errorf("a library %s: %v, want ErrLibraryNotEligible", name, err)
		}

		if err := one.allowAdding(one.id, false); err != nil {
			t.Errorf("ending what is not allowed %s: %v", name, err)
		}

		one.requireAccepts(t, false)

		if len(one.events(t)) != events {
			t.Errorf("a library %s: a refusal was recorded", name)
		}

		if !maps.Equal(before, snapshot(t, one.root)) {
			t.Errorf("a library %s: the folder was written to", name)
		}
	}

	if err := shared.allowAdding(uuid.NewV7(), true); !errors.Is(err, library.ErrLibraryNotFound) {
		t.Errorf("an unknown library: %v, want ErrLibraryNotFound", err)
	}
}

func TestAnotherAudienceEndsAdding(t *testing.T) {
	t.Parallel()

	for name, toEveryone := range map[string]bool{"everyone": true, "another user": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := ownRead(t, songFile)
			f.allow(t, id)

			events, to, want := len(f.events(t)), f.newUser(t), 2 // disconnected and connected
			if toEveryone {
				to, want = uuid.Nil(), 1
			}

			if err := f.setAudience(id, to, toEveryone); err != nil {
				t.Fatalf("changing the audience: %v", err)
			}

			f.requireAccepts(t, false)

			if got := f.events(t)[events:]; len(got) != want {
				t.Errorf("events = %q, want only the change of the audience", got)
			}
		})
	}
}

// What is asked for at once is refused at once: nothing of it happens.
func TestSharingAndAllowingAtOnceIsRefused(t *testing.T) {
	t.Parallel()

	f, id := ownRead(t, songFile)
	allowed := true

	err := f.libraries.Change(t.Context(), f.admin, id,
		library.ChangeInput{OwnerID: new(uuid.UUID), ConfirmRight: true, AcceptsFiles: &allowed}, adminClient())
	if !errors.Is(err, library.ErrLibraryNotEligible) {
		t.Errorf("Change = %v, want ErrLibraryNotEligible", err)
	}

	if list := f.list(t); list[0].OwnerID != f.admin || len(f.events(t)) != 1 {
		t.Errorf("refused, but the library is %+v with the events %q", list[0], f.events(t))
	}
}

func TestALibraryThatGetsAnotherAudienceMeanwhileDoesNotAcceptFiles(t *testing.T) {
	t.Parallel()

	for name, toEveryone := range map[string]bool{"everyone": true, "another user": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f, id := ownRead(t, songFile)
			other := f.newUser(t)

			tx, err := f.pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()

			if _, err = dbq.New(tx).LockLibraryOfAnyOwner(t.Context(), id); err != nil {
				t.Fatalf("locking the library: %v", err)
			}

			allowed := make(chan error, 1)
			go func() { allowed <- f.allowAdding(id, true) }()

			testutil.AwaitLockWaiters(t, f.pool, 1) // the folder was tried by then

			at, to := connectedAt(), dbq.SetLibraryAudienceParams{ID: id, OwnerID: &other}
			if toEveryone {
				to = dbq.SetLibraryAudienceParams{ID: id, SharedBy: &f.admin, SharedAt: &at}
			}

			if _, err = dbq.New(tx).SetLibraryAudience(t.Context(), to); err != nil {
				t.Fatalf("SetLibraryAudience: %v", err)
			}

			if err = tx.Commit(t.Context()); err != nil {
				t.Fatalf("Commit: %v", err)
			}

			if err = <-allowed; !errors.Is(err, library.ErrLibraryNotEligible) {
				t.Errorf("Change = %v, want ErrLibraryNotEligible", err)
			}

			f.requireAccepts(t, false)
		})
	}
}
