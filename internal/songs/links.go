package songs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// maxLinks is how many links a song can have.
const maxLinks = 100

var (
	// ErrLinkNotFound is returned for a link that the song does not have.
	ErrLinkNotFound = errors.New("songs: link not found")
	// ErrTooManyLinks is returned for one more link of a song that has 100.
	ErrTooManyLinks = errors.New("songs: the song has the most links allowed")
)

// NewLink is a link that a user adds to a song. White space around URL and Name is dropped.
type NewLink struct {
	// URL is an http or https address with a host and without a user name, of at most 2000 characters.
	URL string
	// Kind is tab, track, lesson or page.
	Kind string
	// Name has at most 200 characters, none of them a control character; empty for none.
	Name string
}

// LinkChange is what to change of a link, each as in [NewLink]; what is nil stays as it is.
type LinkChange struct {
	URL, Kind, Name *string
}

// AddLink adds link to the song id of user and returns the song. Nothing asks the address whether it is there. It
// returns [ErrSongNotFound], [ErrTooManyLinks] or an [InvalidError] for what it refuses, and changes nothing then.
func (s *Songs) AddLink(ctx context.Context, user, id uuid.UUID, link NewLink) (Details, error) {
	invalid := InvalidError{}
	link.URL = invalid.checkAddress(fieldURL, link.URL)
	link.Name = invalid.check(fieldName, link.Name, 0, maxLinkName)

	if len(invalid) > 0 {
		return Details{}, invalid
	}

	return s.change(ctx, user, id, func(queries *dbq.Queries, _ *dbq.GetSongRow) error {
		count, err := queries.CountLinksOfSong(ctx, dbq.CountLinksOfSongParams{SongID: id, UserID: user})
		if err != nil {
			return fmt.Errorf("counting the links: %w", err)
		}

		if count >= maxLinks {
			return ErrTooManyLinks
		}

		err = queries.CreateSongLink(ctx, dbq.CreateSongLinkParams{
			ID: uuid.NewV7(), SongID: id, UserID: user, CreatedAt: s.clock.Now(),
			Url: link.URL, Kind: link.Kind, Name: link.Name,
		})
		if err != nil {
			return fmt.Errorf("storing the link: %w", err)
		}

		return nil
	})
}

// ChangeLink changes a link of the song id of user and returns the song. It returns [ErrSongNotFound],
// [ErrLinkNotFound] or an [InvalidError] for what it refuses, and changes nothing then.
func (s *Songs) ChangeLink(ctx context.Context, user, id, link uuid.UUID, change LinkChange) (Details, error) {
	invalid := InvalidError{}

	if change.URL != nil {
		change.URL = new(invalid.checkAddress(fieldURL, *change.URL))
	}

	if change.Name != nil {
		change.Name = new(invalid.check(fieldName, *change.Name, 0, maxLinkName))
	}

	if len(invalid) > 0 {
		return Details{}, invalid
	}

	return s.change(ctx, user, id, func(queries *dbq.Queries, _ *dbq.GetSongRow) error {
		return oneLink(queries.ChangeSongLink(ctx, dbq.ChangeSongLinkParams{
			ID: link, SongID: id, UserID: user, Url: change.URL, Kind: change.Kind, Name: change.Name,
		}))
	})
}

// DeleteLink deletes a link of the song id of user and returns the song. It returns [ErrSongNotFound] or
// [ErrLinkNotFound] when there is nothing to delete.
func (s *Songs) DeleteLink(ctx context.Context, user, id, link uuid.UUID) (Details, error) {
	return s.change(ctx, user, id, func(queries *dbq.Queries, _ *dbq.GetSongRow) error {
		return oneLink(queries.DeleteSongLink(ctx, dbq.DeleteSongLinkParams{ID: link, SongID: id, UserID: user}))
	})
}

// oneLink is the result of a query that changes one link and says how many it found.
func oneLink(found int64, err error) error {
	if err != nil {
		return fmt.Errorf("storing the change of the link: %w", err)
	}

	if found == 0 {
		return ErrLinkNotFound
	}

	return nil
}

// change runs fn, which changes something of the song id of user, and returns the song as it is then, with the names
// that fn leaves in song. The rest is as in [Songs.changeLocked].
func (s *Songs) change(
	ctx context.Context, user, id uuid.UUID, fn func(queries *dbq.Queries, song *dbq.GetSongRow) error,
) (Details, error) {
	song, err := s.changeLocked(ctx, user, id, fn)
	if err != nil {
		return Details{}, err
	}

	return s.details(ctx, user, Details{ID: song.ID, Title: song.Title, Artist: song.Artist})
}

// changeLocked runs fn for the song id of user while nobody else changes their songs, which follow the files then. It
// returns [ErrSongNotFound] for a song that is not theirs, was deleted or is not there.
//
// They follow before the transaction, too, so that nearly always nothing is left to be stored in it: entries are to be
// locked before attachments, and fn may lock an entry. They do not follow once more after fn: without its last link or
// entry a song can be one that goes, and the answer still is that song.
func (s *Songs) changeLocked(
	ctx context.Context, user, id uuid.UUID, fn func(queries *dbq.Queries, song *dbq.GetSongRow) error,
) (dbq.GetSongRow, error) {
	var song dbq.GetSongRow

	if err := s.Follow(ctx, user); err != nil {
		return song, err
	}

	err := s.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		txErr := s.followLocked(ctx, queries, user)
		if txErr != nil {
			return txErr
		}

		song, txErr = queries.GetSong(ctx, dbq.GetSongParams{ID: id, UserID: user})
		if errors.Is(txErr, sql.ErrNoRows) {
			return ErrSongNotFound
		}

		if txErr != nil {
			return fmt.Errorf("looking up the song: %w", txErr)
		}

		return fn(queries, &song)
	})
	if err != nil {
		return song, fmt.Errorf("changing a song: %w", err)
	}

	return song, nil
}
