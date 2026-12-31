package songs

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ErrSongWithoutArtist is returned for a file that is added to a song without an artist: the folder of a song lies in
// that of the artist.
var ErrSongWithoutArtist = errors.New("songs: the song has no artist")

// ErrFileNotRead is returned for a file of which [Songs.FileFacts] does not read what it says.
var ErrFileNotRead = errors.New("songs: the file is not read")

// factsAtOnce is how many files [Songs.FileFacts] takes in at the same time, whoever asks, as each is in memory
// while it comes in and is read.
const factsAtOnce = 4

// NewFile is a file that a user adds to a song, as [library.NewFile] describes its fields.
type NewFile struct {
	Library uuid.UUID
	Name    string
	Content io.Reader
}

// AddTo returns the libraries to which user may add files, by name.
func (s *Songs) AddTo(ctx context.Context, user uuid.UUID) ([]library.AcceptingLibrary, error) {
	libraries, err := s.additions.Libraries(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("looking up where files can be added: %w", err)
	}

	return libraries, nil
}

// AddFile adds file to the song id of user, attached as if the user had done it, and returns the song. It returns
// [ErrSongNotFound], [ErrSongWithoutArtist], [ErrTooManyEntries] or an error of [library.Additions.Add], which says
// when the file is in the folder all the same: also with [ErrSongNotFound], when the song was deleted meanwhile.
func (s *Songs) AddFile(ctx context.Context, user, id uuid.UUID, file NewFile) (Details, error) {
	if err := s.Follow(ctx, user); err != nil {
		return Details{}, err
	}

	row, err := dbq.New(s.db).GetSong(ctx, dbq.GetSongParams{ID: id, UserID: user})

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Details{}, ErrSongNotFound
	case err != nil:
		return Details{}, fmt.Errorf("looking up the song: %w", err)
	case row.Artist == "":
		return Details{}, ErrSongWithoutArtist
	}

	// Two files at the same moment can be one more than allowed, which harms nobody.
	err = checkRoom(ctx, dbq.New(s.db), user, id)
	if err != nil {
		return Details{}, err
	}

	to := file.Library

	err = s.additions.Add(ctx, user, library.NewFile{
		Library: file.Library, Name: file.Name, Content: file.Content,
		Place: layout.SongPlace{Artist: row.PlaceArtist, Title: row.PlaceTitle},
		Shown: layout.SongPlace{Artist: row.Artist, Title: row.Title},
	}, func(ctx context.Context, tx store.Tx, file uuid.UUID, path string) error {
		return attachFile(ctx, dbq.New(tx), user, id, attached{library: to, file: file, path: path})
	})
	if err != nil {
		return Details{}, fmt.Errorf("adding a file: %w", err)
	}

	song, err := s.details(ctx, user, Details{ID: row.ID, Title: row.Title, Artist: row.Artist})
	if err != nil {
		return Details{}, fmt.Errorf("%w: %w", library.ErrFileKept, err)
	}

	return song, nil
}

// attached is a new file at path in library.
type attached struct {
	library, file uuid.UUID
	path          string
}

// attachFile attaches the file one to the song id of user. A song without a place follows the folder of the file from
// now on. One that is a file directly in a folder of songs keeps its name, though it can be from a tab: no folder is
// its place, and the new one is found by that name. The caller has locked the songs of user.
func attachFile(ctx context.Context, queries *dbq.Queries, user, id uuid.UUID, one attached) error {
	rows, err := queries.AttachFileToSong(ctx, dbq.AttachFileToSongParams{SongID: id, UserID: user, FileID: one.file})
	if err != nil {
		return fmt.Errorf("attaching the file: %w", err)
	}

	if rows == 0 {
		return ErrSongNotFound
	}

	err = queries.KeepNameOfLooseSong(ctx, dbq.KeepNameOfLooseSongParams{ID: id, UserID: user})
	if err != nil {
		return fmt.Errorf("keeping the name of the song: %w", err)
	}

	at, err := library.PlaceOfFile(ctx, queries, one.library, one.path)
	if err != nil {
		return fmt.Errorf("looking up the song of the file: %w", err)
	}

	if at.Title == "" {
		return nil
	}

	err = queries.GivePlaceToSong(ctx, dbq.GivePlaceToSongParams{
		ID: id, UserID: user, PlaceTitle: at.Title, PlaceArtist: at.Artist,
	})
	if err != nil {
		return fmt.Errorf("storing the place of the song: %w", err)
	}

	return nil
}

// FileFacts returns the title and the artist that the file of this name says, each empty when it does not say it, and
// both when it is damaged or locked. Nothing is kept. It returns [ErrFileNotRead] before it reads anything, the error
// of content, or that of ctx when that ends while it waits for its turn.
func (s *Songs) FileFacts(ctx context.Context, name string, content io.Reader) (title, artist string, err error) {
	read := factsReaderOf(name)
	if read == nil {
		return "", "", ErrFileNotRead
	}

	select {
	case s.reading <- struct{}{}:
		defer func() { <-s.reading }()
	case <-ctx.Done():
		return "", "", fmt.Errorf("waiting to read a file: %w", ctx.Err())
	}

	// The readers go through a file back and forth, so it is taken into memory as a whole. The caller bounds its size.
	data, err := io.ReadAll(content)
	if err != nil {
		return "", "", fmt.Errorf("receiving a file: %w", err)
	}

	said, err := read(bytes.NewReader(data), int64(len(data)))

	switch {
	case errors.Is(err, facts.ErrUnreadable):
		return "", "", nil
	case err != nil:
		return "", "", fmt.Errorf("reading what a file says: %w", err)
	}

	return said.Title, said.Person, nil
}

// factsReaderOf returns the reader of the file of this name, by its ending in any case, or nil for any other than a tab
// of Guitar Pro and an MP3 file: only these two say the artist of a song reliably.
func factsReaderOf(name string) func(io.ReaderAt, int64) (facts.Facts, error) {
	switch strings.ToLower(path.Ext(name)) {
	case ".gp":
		return facts.Tab
	case ".mp3":
		return facts.Track
	default:
		return nil
	}
}
