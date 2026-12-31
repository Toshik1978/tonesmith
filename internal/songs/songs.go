// Package songs keeps the songs of the users: what each has for a song, in one place. A song belongs to one user and is
// seen by nobody else. Names of songs and files are private, so its errors hold none and may be logged.
package songs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/songs/follow"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// Songs keeps the songs of the users. It is safe for concurrent use.
type Songs struct {
	db    *store.DB
	clock clock.Clock
	// library knows the words that a user can mean, so that a word is the same in both.
	library *library.Search
	// additions writes the files that users add to their songs.
	additions *library.Additions
	// reading has room for as many values as files may be read at once.
	reading chan struct{}
}

// NewSongs returns a Songs service that works on db, times new songs by clk and adds files with additions.
func NewSongs(db *store.DB, clk clock.Clock, additions *library.Additions) *Songs {
	return &Songs{
		db: db, clock: clk, library: library.NewSearch(db), additions: additions,
		reading: make(chan struct{}, factsAtOnce),
	}
}

// Create returns the song of user with this title and artist, and whether it is new to them. Artist may be empty. When
// a song of theirs has the name, that one is returned as it is. One that they deleted comes back with its files and the
// name as it is given now. A name that a user gave is theirs, so no renamed folder changes it. It returns an
// [InvalidError] for a title without 1 to 300 characters, an artist with more than 300 and a control character in
// either.
func (s *Songs) Create(ctx context.Context, user uuid.UUID, title, artist string) (Details, bool, error) {
	invalid := InvalidError{}
	title = invalid.check(fieldTitle, title, 1, maxName)
	artist = invalid.check(fieldArtist, artist, 0, maxName)

	if len(invalid) > 0 {
		return Details{}, false, invalid
	}

	// A file that is there already can have brought the song.
	if err := s.Follow(ctx, user); err != nil {
		return Details{}, false, err
	}

	var (
		song    Details
		created bool
	)

	err := s.db.InTx(ctx, func(tx store.Tx) error {
		var txErr error

		song, created, txErr = s.createLocked(ctx, dbq.New(tx), user, title, artist)

		return txErr
	})
	if err != nil {
		return Details{}, false, fmt.Errorf("making a song: %w", err)
	}

	song, err = s.details(ctx, user, song)

	return song, created, err
}

// Follow makes the songs of user those of the files that they may see now. Whoever reads songs calls it before.
//
// Nearly always nothing is different; then nothing is locked or written. It may be called at the same time as anything
// else: what changes in the libraries meanwhile is followed by the next call.
func (s *Songs) Follow(ctx context.Context, user uuid.UUID) error {
	files, songs, err := read(ctx, dbq.New(s.db), user)
	if err != nil {
		return err
	}

	// The keys that need no query. Where the database takes other names for the same, this can find a difference that
	// is none, which the comparison below then settles.
	if follow.Follow(files, songs, layout.NameKey).Empty() {
		return nil
	}

	err = s.db.InTx(ctx, func(tx store.Tx) error { return s.followLocked(ctx, dbq.New(tx), user) })
	if err != nil {
		return fmt.Errorf("following the files: %w", err)
	}

	return nil
}

// createLocked finds, brings back or stores the song of [Songs.Create], of which it returns ID and names.
func (s *Songs) createLocked(
	ctx context.Context, queries *dbq.Queries, user uuid.UUID, title, artist string,
) (Details, bool, error) {
	if err := queries.LockSongs(ctx, user); err != nil {
		return Details{}, false, fmt.Errorf("locking the songs: %w", err)
	}

	row, err := queries.FindSongByName(ctx, dbq.FindSongByNameParams{UserID: user, Title: title, Artist: artist})

	switch {
	case errors.Is(err, sql.ErrNoRows):
		row.ID = uuid.NewV7()
		err = queries.CreateSong(ctx, dbq.CreateSongParams{
			ID: row.ID, CreatedAt: s.clock.Now(), UserID: user, Title: title, Artist: artist,
		})
	case err != nil:
		return Details{}, false, fmt.Errorf("looking for a song of this name: %w", err)
	case !row.Deleted:
		return Details{ID: row.ID, Title: row.Title, Artist: row.Artist}, false, nil
	default:
		err = queries.BringSongBack(ctx, dbq.BringSongBackParams{
			ID: row.ID, UserID: user, Title: title, Artist: artist,
		})
	}

	if err != nil {
		return Details{}, false, fmt.Errorf("storing the song: %w", err)
	}

	return Details{ID: row.ID, Title: title, Artist: artist}, true, nil
}

// followLocked compares once more, when no other call can change the songs of user, and stores the difference. Names
// are the same here when the database says so, as its unique key would refuse the second of two songs otherwise.
//
// The lock comes first and the statements see what was committed before each of them, so what a call before this one
// stored is no difference any more.
func (s *Songs) followLocked(ctx context.Context, queries *dbq.Queries, user uuid.UUID) error {
	if err := queries.LockSongs(ctx, user); err != nil {
		return fmt.Errorf("locking the songs: %w", err)
	}

	files, songs, err := read(ctx, queries, user)
	if err != nil {
		return err
	}

	key, err := keysOfDatabase(ctx, queries, files, songs)
	if err != nil {
		return err
	}

	return s.store(ctx, queries, user, follow.Follow(files, songs, key))
}

// read returns what is compared: the files that user may see and the songs that they have.
func read(ctx context.Context, queries *dbq.Queries, user uuid.UUID) ([]follow.File, []follow.Song, error) {
	songRows, err := queries.ListSongsToFollow(ctx, user)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the songs: %w", err)
	}

	entryRows, err := queries.ListSongEntriesToFollow(ctx, user)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the attachments: %w", err)
	}

	fileRows, err := queries.ListFilesOfSongs(ctx, user)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the files: %w", err)
	}

	attachments := map[uuid.UUID][]follow.Attachment{}
	for _, row := range entryRows {
		attachments[row.SongID] = append(attachments[row.SongID], follow.Attachment{
			Entry: row.EntryID, Automatic: row.Automatic, Detached: row.Detached, Note: row.Note,
		})
	}

	songs := make([]follow.Song, len(songRows))
	for i, row := range songRows {
		songs[i] = follow.Song{
			ID:          row.ID,
			Shown:       layout.SongPlace{Artist: row.Artist, Title: row.Title},
			Place:       layout.SongPlace{Artist: row.PlaceArtist, Title: row.PlaceTitle},
			Corrected:   row.Corrected,
			Deleted:     row.Deleted,
			HasLinks:    row.HasLinks,
			Attachments: attachments[row.ID],
		}
	}

	files := make([]follow.File, len(fileRows))
	for i, row := range fileRows {
		files[i] = follow.File{Path: row.Path, Entry: row.EntryID}
	}

	return files, songs, nil
}

// keysOfDatabase asks the database for the keys of all names that a comparison of files and songs meets.
func keysOfDatabase(
	ctx context.Context, queries *dbq.Queries, files []follow.File, songs []follow.Song,
) (func(name string) string, error) {
	keys := map[string]string{}
	add := func(name layout.SongPlace) { keys[name.Artist], keys[name.Title] = "", "" }

	for _, file := range files {
		if at, ok := layout.PlaceOfSong(file.Path); ok {
			add(at)
		}
	}

	for _, song := range songs {
		add(song.Shown)
		add(song.Place)
	}

	names := make([]string, 0, len(keys))
	for name := range keys {
		names = append(names, name)
	}

	rows, err := queries.ListNameKeys(ctx, names)
	if err != nil {
		return nil, fmt.Errorf("asking for the keys of the names: %w", err)
	}

	for _, row := range rows {
		keys[row.Name] = row.Key
	}

	return func(name string) string { return keys[name] }, nil
}

// store stores changes. Songs come in the order in which they are given, so that no two have one name at any moment.
//
// Entries are attached before any is taken off, for the order of the locks: first the songs of the user, then the rows
// of entries, then those of attachments. Before all of them comes the row of a library, for whoever needs that, too
// (LockSongs). Whoever deletes an entry has its row and then takes its attachments, so with an attachment taken first
// both would wait for each other. No entry is both added to a song and taken off it.
func (s *Songs) store(ctx context.Context, queries *dbq.Queries, user uuid.UUID, changes follow.Changes) error {
	for _, song := range changes.Changed {
		err := queries.NameSongToFollow(ctx, dbq.NameSongToFollowParams{
			ID: song.ID, UserID: user, Title: song.Shown.Title, Artist: song.Shown.Artist,
			PlaceTitle: song.Place.Title, PlaceArtist: song.Place.Artist,
		})
		if err != nil {
			return fmt.Errorf("storing the names of a song: %w", err)
		}
	}

	ofMade, err := s.create(ctx, queries, user, changes.Made)
	if err != nil {
		return err
	}

	if err := attach(ctx, queries, user, append(ofMade, changes.Added...)); err != nil {
		return err
	}

	if err := detach(ctx, queries, user, changes.Removed); err != nil {
		return err
	}

	if len(changes.Gone) > 0 {
		err := queries.DeleteSongsToFollow(ctx, dbq.DeleteSongsToFollowParams{UserID: user, Ids: changes.Gone})
		if err != nil {
			return fmt.Errorf("deleting songs: %w", err)
		}
	}

	return nil
}

// create stores new songs and returns their attachments, which are still to be stored.
func (s *Songs) create(
	ctx context.Context, queries *dbq.Queries, user uuid.UUID, made []follow.Song,
) ([]follow.SongEntry, error) {
	if len(made) == 0 {
		return nil, nil
	}

	var attachments []follow.SongEntry

	params := dbq.CreateSongsToFollowParams{UserID: user, CreatedAt: s.clock.Now()}
	for _, song := range made {
		id := uuid.NewV7()
		params.Ids = append(params.Ids, id)
		params.Titles = append(params.Titles, song.Place.Title)
		params.Artists = append(params.Artists, song.Place.Artist)

		for _, attached := range song.Attachments {
			attachments = append(attachments, follow.SongEntry{Song: id, Attachment: attached})
		}
	}

	if err := queries.CreateSongsToFollow(ctx, params); err != nil {
		return nil, fmt.Errorf("storing new songs: %w", err)
	}

	return attachments, nil
}

func detach(ctx context.Context, queries *dbq.Queries, user uuid.UUID, removed []follow.SongEntry) error {
	if len(removed) == 0 {
		return nil
	}

	params := dbq.DeleteSongEntriesToFollowParams{UserID: user}
	for _, one := range removed {
		params.SongIds = append(params.SongIds, one.Song)
		params.EntryIds = append(params.EntryIds, one.Attachment.Entry)
	}

	if err := queries.DeleteSongEntriesToFollow(ctx, params); err != nil {
		return fmt.Errorf("taking entries off songs: %w", err)
	}

	return nil
}

// attach stores attachments that places brought. An entry that was deleted since the files were read is left out; if
// that leaves a new song empty, the next comparison deletes it.
func attach(ctx context.Context, queries *dbq.Queries, user uuid.UUID, added []follow.SongEntry) error {
	if len(added) == 0 {
		return nil
	}

	params := dbq.CreateSongEntriesToFollowParams{UserID: user}
	for _, one := range added {
		params.SongIds = append(params.SongIds, one.Song)
		params.EntryIds = append(params.EntryIds, one.Attachment.Entry)
		params.Notes = append(params.Notes, one.Attachment.Note)
	}

	if err := queries.CreateSongEntriesToFollow(ctx, params); err != nil {
		return fmt.Errorf("attaching entries to songs: %w", err)
	}

	return nil
}
