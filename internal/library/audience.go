package library

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ChangeInput is what to change of a library; what is nil stays as it is.
type ChangeInput struct {
	// Name is as in [ConnectInput].
	Name *string
	// OwnerID and ConfirmRight are as in [ConnectInput].
	OwnerID      *uuid.UUID
	ConfirmRight bool
}

// Change changes the library id on behalf of the administrator actor, who acts from client. Another audience files the
// library anew, so that nothing private comes to others with it: its corrections and decisions go, but an entry that
// also has files of another library, or was made by hand, stays with its owner, without the files of this one. Files
// that are missing are forgotten, so that nobody learns their names. That is recorded as library_shared or
// library_unshared; a library that goes from the actor to another user is disconnected for the one and connected for
// the other. The audience that the library has already is no change and needs no confirmation.
//
// It returns [ErrInvalidName], [ErrLibraryNotFound], [ErrLibraryOfOther] for the audience of a library of another user
// than the actor, [ErrSharingUnconfirmed] or [ErrOwnerNotFound] for what it refuses, and changes nothing then.
func (l *Libraries) Change(
	ctx context.Context, actor, id uuid.UUID, change ChangeInput, client auth.ClientInfo,
) error {
	var name string

	if change.Name != nil {
		var err error
		if name, err = normalizeName(*change.Name); err != nil {
			return err
		}
	}

	err := l.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// A reading files under the same lock, for the owner that it finds then.
		row, txErr := lockLibrary(ctx, queries, id)
		if txErr != nil {
			return txErr
		}

		if change.Name != nil {
			_, txErr = queries.UpdateLibraryOfAnyOwner(ctx, dbq.UpdateLibraryOfAnyOwnerParams{
				ID: id, Name: name, Tag: row.Tag,
			})
			if txErr != nil {
				return fmt.Errorf("storing the name: %w", txErr)
			}
		}

		if change.OwnerID == nil || *change.OwnerID == libraryOf(row).OwnerID {
			return nil
		}

		return l.changeAudience(ctx, tx, actor, row, change, client)
	})
	if err != nil {
		return fmt.Errorf("changing a library: %w", err)
	}

	return nil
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

	err = fileAnew(ctx, queries, changed)
	if err != nil {
		return err
	}

	return l.recordAudience(ctx, tx, actor, row, changed, client)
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
