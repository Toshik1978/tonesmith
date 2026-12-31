package export

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// libraryData is library.json: what belongs to the user alone, also for an administrator, who decides about shared
// libraries. Where a library is on the server is not told, as nowhere to its user.
type libraryData struct {
	Libraries  []userLibrary `json:"libraries"`
	Entries    []entry       `json:"entries"`
	Placements []placement   `json:"placements"`
}

type userLibrary struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	ConnectedAt time.Time  `json:"connected_at"`
	LastReadAt  *time.Time `json:"last_read_at"`
	// AcceptsFiles says whether the user may add files to its folder.
	AcceptsFiles bool `json:"accepts_files"`
	// FilesWithoutEntry are those that no entry names in its files.
	FilesWithoutEntry []looseFile `json:"files_without_entry"`
}

// looseFile is a file without an entry, listed with its library.
type looseFile struct {
	Path         string     `json:"path"`
	Size         int64      `json:"size"`
	MissingSince *time.Time `json:"missing_since"`
	LeftOut      bool       `json:"left_out"`
}

type entry struct {
	ID          uuid.UUID   `json:"id"`
	Kind        string      `json:"kind"`
	Title       string      `json:"title"`
	Person      string      `json:"person"`
	Description string      `json:"description"`
	Corrected   []string    `json:"corrected"`
	OwnPaper    bool        `json:"own_paper"`
	ByHand      bool        `json:"by_hand"`
	Files       []entryFile `json:"files"`
	// ReturningFiles are elsewhere now and go back to the entry when no decision is about them any more. An entry
	// without files is kept for them.
	ReturningFiles []fileName `json:"returning_files"`
}

type entryFile struct {
	LibraryID    uuid.UUID  `json:"library_id"`
	Path         string     `json:"path"`
	Size         int64      `json:"size"`
	MissingSince *time.Time `json:"missing_since"`
}

type fileName struct {
	LibraryID uuid.UUID `json:"library_id"`
	Path      string    `json:"path"`
}

// placement is what was decided about a folder or a file.
type placement struct {
	LibraryID uuid.UUID  `json:"library_id"`
	Path      string     `json:"path"`
	Choice    string     `json:"choice"`
	EntryID   *uuid.UUID `json:"entry_id"`
	// Automatic says that a reading joined it to an equal book, and not the user.
	Automatic bool `json:"automatic"`
}

// readLibrary returns the user's own libraries, entries and decisions. The files are read once for all of them.
func readLibrary(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) (libraryData, error) {
	files, err := queries.ListFilesToExport(ctx, userID)
	if err != nil {
		return libraryData{}, fmt.Errorf("reading the files of the libraries: %w", err)
	}

	libraries, err := readLibraries(ctx, queries, userID, files)
	if err != nil {
		return libraryData{}, err
	}

	entries, err := readEntries(ctx, queries, userID, files)
	if err != nil {
		return libraryData{}, err
	}

	placements, err := readPlacements(ctx, queries, userID)
	if err != nil {
		return libraryData{}, err
	}

	return libraryData{Libraries: libraries, Entries: entries, Placements: placements}, nil
}

// readLibraries returns the user's libraries, the first connected first, each with those of files that have no entry.
func readLibraries(
	ctx context.Context, queries *dbq.Queries, userID uuid.UUID, files []dbq.ListFilesToExportRow,
) ([]userLibrary, error) {
	rows, err := queries.ListLibrariesToExport(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("reading the libraries: %w", err)
	}

	loose := make(map[uuid.UUID][]looseFile)

	for i := range files {
		if file := &files[i]; file.EntryID == nil {
			loose[file.LibraryID] = append(loose[file.LibraryID], looseFile{
				Path: file.Path, Size: file.Size, MissingSince: utc(file.MissingSince), LeftOut: file.LeftOut,
			})
		}
	}

	libraries := make([]userLibrary, len(rows))
	for i, row := range rows {
		libraries[i] = userLibrary{
			ID: row.ID, Name: row.Name, Kind: row.Kind, ConnectedAt: row.CreatedAt.UTC(),
			LastReadAt: utc(row.LastReadAt), AcceptsFiles: row.AcceptsFiles,
			FilesWithoutEntry: orEmpty(loose[row.ID]),
		}
	}

	return libraries, nil
}

// readEntries returns the user's entries as they are shown, the first made first, each with those of files that it has
// and those that would go back to it.
func readEntries(
	ctx context.Context, queries *dbq.Queries, userID uuid.UUID, files []dbq.ListFilesToExportRow,
) ([]entry, error) {
	rows, err := queries.ListEntriesToExport(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("reading the entries: %w", err)
	}

	held, returning := make(map[uuid.UUID][]entryFile), make(map[uuid.UUID][]fileName)

	for i := range files {
		file := &files[i]
		if id := file.EntryID; id != nil {
			held[*id] = append(held[*id], entryFile{
				LibraryID: file.LibraryID, Path: file.Path, Size: file.Size, MissingSince: utc(file.MissingSince),
			})
		}

		// A decision also remembers the entry of a file that it leaves there.
		if id := file.FormerEntryID; id != nil && (file.EntryID == nil || *file.EntryID != *id) {
			returning[*id] = append(returning[*id], fileName{LibraryID: file.LibraryID, Path: file.Path})
		}
	}

	entries := make([]entry, len(rows))
	for i := range rows {
		row := &rows[i]
		shown, corrected := library.EntryCorrections{
			Kind: row.OwnKind, Title: row.OwnTitle, Person: row.OwnPerson, Description: row.OwnDescription,
		}.Apply(library.EntryTexts{
			Kind: row.Kind, Title: row.Title, Person: row.Person, Description: row.Description,
		})

		entries[i] = entry{
			ID: row.ID, Kind: shown.Kind, Title: shown.Title, Person: shown.Person, Description: shown.Description,
			Corrected: orEmpty(corrected), OwnPaper: row.Paper, ByHand: row.ByHand,
			Files: orEmpty(held[row.ID]), ReturningFiles: orEmpty(returning[row.ID]),
		}
	}

	return entries, nil
}

// readPlacements returns what the user decided about their own libraries, in the order of these and then by path.
func readPlacements(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) ([]placement, error) {
	// Never as an administrator, who would get the decisions about shared libraries, too.
	rows, err := library.ListPlacements(ctx, queries, userID, false)
	if err != nil {
		return nil, fmt.Errorf("reading the decisions: %w", err)
	}

	placements := make([]placement, len(rows))
	for i := range rows {
		row := &rows[i]

		placements[i] = placement{LibraryID: row.Library, Path: row.Path, Choice: row.Choice, Automatic: row.Automatic}
		if row.Entry != nil {
			placements[i].EntryID = &row.Entry.ID
		}
	}

	slices.SortFunc(placements, func(a, b placement) int {
		return cmp.Or(a.LibraryID.Compare(b.LibraryID), strings.Compare(a.Path, b.Path))
	})

	return placements, nil
}

// orEmpty returns list, or an empty one for nil, so that the archive has a list where there is nothing.
func orEmpty[T any](list []T) []T {
	if list == nil {
		return []T{}
	}

	return list
}
