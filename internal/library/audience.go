package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ChangeInput is what to change of a library; what is nil stays as it is.
type ChangeInput struct {
	// Name and Tag are as in [ConnectInput].
	Name, Tag *string
	// OwnerID and ConfirmRight are as in [ConnectInput].
	OwnerID      *uuid.UUID
	ConfirmRight bool
	// AcceptsFiles says whether the owner may add files to the folder.
	AcceptsFiles *bool

	// triedFor is the owner of the library when a file could be made in its folder, if files are to be accepted.
	triedFor uuid.UUID
}

// Change changes the library id on behalf of the administrator actor, who acts from client. Another audience files the
// library anew, so that nothing private comes to others with it: its corrections and decisions go, but an entry that
// also has files of another library, or was made by hand, stays with its owner, without the files of this one. If it is
// shared and its place is in this library, it gets another one. Files that are missing are forgotten, so that nobody
// learns their names. That is recorded as library_shared or library_unshared; a library that goes from the actor to
// another user is disconnected for the one and connected for the other. The audience that the library has already is no
// change and needs no confirmation.
//
// A library of Calibre has all of its books go then, and is read anew. So it is with another tag, for which the books
// stay until the reading.
//
// Files may be added only to a folder of one user, and once one could be made there; another audience ends that. It is
// recorded as library_adding_allowed or library_adding_ended when it changes, but not beside a change of the audience
// that ended it.
//
// It returns [ErrInvalidName], [ErrInvalidTag], [ErrCalibreUnreadable], [ErrLibraryNotFound], [ErrLibraryOfOther] for
// the audience of a library of another user than the actor, [ErrSharingUnconfirmed], [ErrOwnerNotFound],
// [ErrLibraryNotEligible], [ErrLibraryNotWritable] or [ErrNoHardLinks] for what it refuses, and changes nothing then.
func (l *Libraries) Change(
	ctx context.Context, actor, id uuid.UUID, change ChangeInput, client auth.ClientInfo,
) error {
	change, err := l.checked(ctx, id, change)
	if err != nil {
		return err
	}

	err = l.db.InTx(ctx, func(tx store.Tx) error {
		// A reading files under the same lock, for the owner that it finds then.
		row, txErr := lockLibrary(ctx, dbq.New(tx), id)
		if txErr != nil {
			return txErr
		}

		return l.change(ctx, tx, actor, row, change, client)
	})
	if err != nil {
		return fmt.Errorf("changing a library: %w", err)
	}

	return nil
}

// change does what [Libraries.Change] says to the library row, which is locked. What is to change was checked.
func (l *Libraries) change(
	ctx context.Context, tx store.Tx, actor uuid.UUID, row dbq.Library, change ChangeInput, client auth.ClientInfo,
) error {
	owner := libraryOf(row).OwnerID
	if change.acceptsFiles() && owner != change.triedFor {
		return ErrLibraryNotEligible
	}

	_, err := dbq.New(tx).UpdateLibraryOfAnyOwner(ctx, dbq.UpdateLibraryOfAnyOwnerParams{
		ID: row.ID, Name: valueOr(change.Name, row.Name), Tag: valueOr(change.Tag, row.Tag),
	})
	if err != nil {
		return fmt.Errorf("storing the name and the tag: %w", err)
	}

	switch {
	case change.OwnerID != nil && *change.OwnerID != owner:
		err = l.changeAudience(ctx, tx, actor, row, change, client)
	case valueOr(change.Tag, row.Tag) != row.Tag:
		err = l.enqueueReading(ctx, tx, row.ID)
	}

	if err != nil || change.AcceptsFiles == nil {
		return err
	}

	return l.setAccepting(ctx, tx, actor, row.ID, *change.AcceptsFiles, client)
}

// acceptsFiles reports whether files are to be accepted from now on.
func (c ChangeInput) acceptsFiles() bool { return c.AcceptsFiles != nil && *c.AcceptsFiles }

// tryAdding tries whether a file can be made in the folder of the library id, and returns the owner of the library. It
// returns [ErrLibraryNotEligible] without a try for a library that is none of a user or not a plain folder.
func (l *Libraries) tryAdding(ctx context.Context, id uuid.UUID) (uuid.UUID, error) {
	row, err := dbq.New(l.db).GetLibraryOfAnyOwner(ctx, id)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return uuid.Nil(), ErrLibraryNotFound
	case err != nil:
		return uuid.Nil(), fmt.Errorf("looking the library up: %w", err)
	case row.Kind != KindFolder || row.OwnerID == nil:
		return uuid.Nil(), ErrLibraryNotEligible
	}

	folder, err := openFolder(l.roots, row.Path)
	if err != nil {
		return uuid.Nil(), ErrLibraryNotWritable
	}
	defer folder.Close()

	return *row.OwnerID, refusalOfAdding(folder.TryAdding())
}

// refusalOfAdding returns what err says of a folder to which no file could be added, without the cause.
func refusalOfAdding(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, scan.ErrNoHardLinks):
		return ErrNoHardLinks
	default:
		return ErrLibraryNotWritable
	}
}

// setAccepting stores, in tx, whether files may be added to the library id, whose row is locked, and records it if that
// is a change.
func (l *Libraries) setAccepting(
	ctx context.Context, tx store.Tx, actor, id uuid.UUID, accepts bool, client auth.ClientInfo,
) error {
	row, err := dbq.New(tx).SetLibraryAcceptsFiles(ctx, dbq.SetLibraryAcceptsFilesParams{ID: id, AcceptsFiles: accepts})

	switch {
	case errors.Is(err, sql.ErrNoRows): // it is so already
		return nil
	case store.IsCheckViolation(err, acceptsFilesCheck):
		return ErrLibraryNotEligible
	case err != nil:
		return fmt.Errorf("storing whether files may be added: %w", err)
	}

	kind := securitylog.LibraryAddingEnded
	if accepts {
		kind = securitylog.LibraryAddingAllowed
	}

	return l.record(ctx, tx, kind, actor, row, client)
}

// checked returns change, of the library id, with the name as it is stored, or an error for a name or tag that cannot
// be and for a folder to which no file can be added. That is tried here, so that no transaction waits for a disk.
func (l *Libraries) checked(ctx context.Context, id uuid.UUID, change ChangeInput) (ChangeInput, error) {
	if change.Name != nil {
		name, err := normalizeName(*change.Name)
		if err != nil {
			return ChangeInput{}, err
		}

		change.Name = &name
	}

	if change.Tag != nil {
		if err := l.requireTagOf(ctx, id, *change.Tag); err != nil {
			return ChangeInput{}, err
		}
	}

	if change.acceptsFiles() {
		owner, err := l.tryAdding(ctx, id)
		if err != nil {
			return ChangeInput{}, err
		}

		change.triedFor = owner
	}

	return change, nil
}

// valueOr returns what changed points to, or value when it is nil.
func valueOr(changed *string, value string) string {
	if changed == nil {
		return value
	}

	return *changed
}

// requireTagOf returns [ErrInvalidTag] unless the library id is one of Calibre and has tag already or a book with it.
// It returns [ErrCalibreUnreadable] when that cannot be told, and [ErrLibraryNotFound] for an unknown library.
func (l *Libraries) requireTagOf(ctx context.Context, id uuid.UUID, tag string) error {
	row, err := dbq.New(l.db).GetLibraryOfAnyOwner(ctx, id)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrLibraryNotFound
	case err != nil:
		return fmt.Errorf("looking the library up: %w", err)
	case row.Kind != KindCalibre:
		return ErrInvalidTag
	case row.Tag == tag:
		return nil
	}

	if path, err := resolveInRoots(l.roots, row.Path); err != nil || path != row.Path {
		return ErrCalibreUnreadable
	}

	return requireTag(ctx, row.Path, tag)
}

// changeAudience does what [Libraries.Change] says to the library row, which is locked and has another audience.
func (l *Libraries) changeAudience(
	ctx context.Context, tx store.Tx, actor uuid.UUID, row dbq.Library, change ChangeInput, client auth.ClientInfo,
) error {
	switch {
	case row.OwnerID != nil && *row.OwnerID != actor:
		return ErrLibraryOfOther
	case *change.OwnerID == uuid.Nil() && !change.ConfirmRight:
		return ErrSharingUnconfirmed
	}

	queries := dbq.New(tx)

	to := audienceOf(*change.OwnerID, actor, l.clock.Now())
	to.ID = row.ID

	changed, err := queries.SetLibraryAudience(ctx, to)
	if store.IsForeignKeyViolation(err, ownerKey) {
		return ErrOwnerNotFound
	}

	if err != nil {
		return fmt.Errorf("storing the audience: %w", err)
	}

	if row.Kind == KindCalibre {
		err = l.forgetBooks(ctx, tx, row)
	} else {
		err = hidingPlaces(ctx, queries, row, func() error {
			return withNames(ctx, queries, row.ID, func() error { return fileAnew(ctx, queries, changed) })
		})
	}

	if err != nil {
		return err
	}

	return l.recordAudience(ctx, tx, actor, row, changed, client)
}

// forgetBooks makes a library of Calibre, which was row before its audience changed, one that was never read, and asks
// for a reading.
func (l *Libraries) forgetBooks(ctx context.Context, tx store.Tx, row dbq.Library) error {
	queries := dbq.New(tx)

	if err := letGoOfAll(ctx, queries, row); err != nil {
		return err
	}

	if err := queries.ResetLibraryOfAnyOwner(ctx, row.ID); err != nil {
		return fmt.Errorf("resetting the library: %w", err)
	}

	return l.enqueueReading(ctx, tx, row.ID)
}

// recordAudience stores, in tx, what actor did when the audience of the library before became that of after.
func (l *Libraries) recordAudience(
	ctx context.Context, tx store.Tx, actor uuid.UUID, before, after dbq.Library, client auth.ClientInfo,
) error {
	switch {
	case after.OwnerID == nil:
		return l.record(ctx, tx, securitylog.LibraryShared, actor, after, client)
	case before.OwnerID == nil:
		return l.record(ctx, tx, securitylog.LibraryUnshared, actor, after, client)
	}

	if err := l.record(ctx, tx, securitylog.LibraryDisconnected, actor, before, client); err != nil {
		return err
	}

	return l.record(ctx, tx, securitylog.LibraryConnected, actor, after, client)
}

// audienceOf returns the audience of a library of owner, or of everyone for [uuid.Nil], which actor confirms at now.
func audienceOf(owner, actor uuid.UUID, now time.Time) dbq.SetLibraryAudienceParams {
	if owner != uuid.Nil() {
		return dbq.SetLibraryAudienceParams{OwnerID: &owner}
	}

	return dbq.SetLibraryAudienceParams{SharedBy: &actor, SharedAt: &now}
}
