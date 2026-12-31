package songs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/songs/follow"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// maxEntries is how many entries a user can attach to a song. What the places of files bring does not count.
const maxEntries = 200

var (
	// ErrEntryNotFound is returned for an entry of the Library that is not there or that the user may not see, and for
	// one to be taken off a song that does not have it.
	ErrEntryNotFound = errors.New("songs: entry not found")
	// ErrTooManyEntries is returned for one more entry of a song to which its user attached 200.
	ErrTooManyEntries = errors.New("songs: the song has the most entries allowed")
)

// Attach attaches entry, which user may see, to the song id of theirs with a note of at most 200 characters, and
// returns the song. One that the song has already, whoever brought it, only gets the note; without one, nothing
// changes. It returns [ErrSongNotFound], [ErrEntryNotFound], [ErrTooManyEntries] or an [InvalidError] for what it
// refuses, and changes nothing then.
func (s *Songs) Attach(ctx context.Context, user, id, entry uuid.UUID, note *string) (Details, error) {
	if note != nil {
		invalid := InvalidError{}
		note = new(invalid.check(fieldNote, *note, 0, maxNote))

		if len(invalid) > 0 {
			return Details{}, invalid
		}
	}

	return s.change(ctx, user, id, func(queries *dbq.Queries, _ *dbq.GetSongRow) error {
		attached, err := findEntry(ctx, queries, user, id, entry)

		switch {
		case err != nil:
			return err
		case !attached:
			return attachByUser(ctx, queries, user, id, entry, note)
		case note == nil:
			return nil
		}

		err = queries.NoteSongEntry(ctx, dbq.NoteSongEntryParams{
			SongID: id, EntryID: entry, UserID: user, Note: *note,
		})
		if err != nil {
			return fmt.Errorf("storing the note: %w", err)
		}

		return nil
	})
}

// Detach takes entry off the song id of user and returns the song. The entry stays in the Library, and its place does
// not bring it to this song again. It returns [ErrSongNotFound] or [ErrEntryNotFound] when there is nothing to do.
func (s *Songs) Detach(ctx context.Context, user, id, entry uuid.UUID) (Details, error) {
	return s.change(ctx, user, id, func(queries *dbq.Queries, _ *dbq.GetSongRow) error {
		attached, err := findEntry(ctx, queries, user, id, entry)
		if err != nil {
			return err
		}

		if !attached {
			return ErrEntryNotFound
		}

		brought, err := broughtTo(ctx, queries, user, id)
		if err != nil {
			return err
		}

		// An attachment that is shown here because its entry was joined to this one stays as detached: it would come
		// back when the join is taken back, or its place bring it.
		err = queries.DetachSongEntry(ctx, dbq.DetachSongEntryParams{SongID: id, EntryID: entry, UserID: user})
		if err != nil {
			return fmt.Errorf("taking the entry off: %w", err)
		}

		if slices.Contains(brought, entry) {
			return nil
		}

		return detach(ctx, queries, user, []follow.SongEntry{{
			Song: id, Attachment: follow.Attachment{Entry: entry},
		}})
	})
}

// findEntry reports whether entry is attached to the song id of user. It returns [ErrEntryNotFound] for one that they
// may not see, and else keeps it from being deleted until the transaction ends.
func findEntry(ctx context.Context, queries *dbq.Queries, user, id, entry uuid.UUID) (bool, error) {
	attached, err := queries.FindEntryForSong(ctx, dbq.FindEntryForSongParams{
		SongID: id, UserID: user, EntryID: entry,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrEntryNotFound
	}

	if err != nil {
		return false, fmt.Errorf("looking up the entry: %w", err)
	}

	return attached, nil
}

// attachByUser attaches entry, which the song id of user does not have, unless that has the most entries allowed.
func attachByUser(ctx context.Context, queries *dbq.Queries, user, id, entry uuid.UUID, note *string) error {
	if err := checkRoom(ctx, queries, user, id); err != nil {
		return err
	}

	params := dbq.AttachEntryToSongParams{SongID: id, EntryID: entry, UserID: user}
	if note != nil {
		params.Note = *note
	}

	if err := queries.AttachEntryToSong(ctx, params); err != nil {
		return fmt.Errorf("attaching the entry: %w", err)
	}

	return nil
}

// checkRoom returns [ErrTooManyEntries] when user can attach nothing more to the song id of theirs.
func checkRoom(ctx context.Context, queries *dbq.Queries, user, id uuid.UUID) error {
	count, err := queries.CountSongEntriesOfUser(ctx, dbq.CountSongEntriesOfUserParams{SongID: id, UserID: user})
	if err != nil {
		return fmt.Errorf("counting the entries: %w", err)
	}

	if count >= maxEntries {
		return ErrTooManyEntries
	}

	return nil
}

// broughtTo returns the entries that the places of files bring to the song id of user, whatever they did with them. The
// caller has locked the songs of user, which follow the files.
func broughtTo(ctx context.Context, queries *dbq.Queries, user, id uuid.UUID) ([]uuid.UUID, error) {
	files, songs, err := read(ctx, queries, user)
	if err != nil {
		return nil, err
	}

	key, err := keysOfDatabase(ctx, queries, files, songs)
	if err != nil {
		return nil, err
	}

	return follow.Brought(files, songs, key, id), nil
}
