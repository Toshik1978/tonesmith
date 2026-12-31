package library

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// Description is an entry as [Search.Find] returns it without a text, with what its file says besides.
type Description struct {
	SearchResult

	// FileName is the name, without a folder, of the file of a tab, track, video or document: of several equal ones the
	// first that is there, or else the first that is missing. It is empty for a book, a course and without a file.
	FileName string
	// Tuning is that of the file of a tab, track, video or document; empty when it says none.
	Tuning string
}

// Describe returns those of the entries ids that user may see, by the name of their file, or by title for a book, a
// course and what has no file. The numbers in names count as numbers. With them it returns the libraries with their
// files that could not be reached, by name.
func (s *Search) Describe(
	ctx context.Context, user uuid.UUID, ids []uuid.UUID,
) ([]Description, []UnreachableLibrary, error) {
	if len(ids) == 0 {
		return nil, nil, nil
	}

	page, err := s.Find(ctx, user, SearchQuery{ids: ids, Size: len(ids)})
	if err != nil {
		return nil, nil, err
	}

	files, err := s.queries.ListFilesOfEntries(ctx, dbq.ListFilesOfEntriesParams{Ids: ids, UserID: user})
	if err != nil {
		return nil, nil, fmt.Errorf("listing the files of the entries: %w", err)
	}

	unreachable, err := unreachableLibraries(ctx, s.queries, user)
	if err != nil {
		return nil, nil, err
	}

	unreachable = slices.DeleteFunc(unreachable, func(one UnreachableLibrary) bool {
		return !slices.ContainsFunc(
			files,
			func(file dbq.ListFilesOfEntriesRow) bool { return file.LibraryID == one.ID },
		)
	})

	return described(page.Results, files), unreachable, nil
}

// described adds to entries what their files say, and orders them as [Search.Describe] returns them. It sorts files.
func described(entries []SearchResult, files []dbq.ListFilesOfEntriesRow) []Description {
	slices.SortFunc(files, func(a, b dbq.ListFilesOfEntriesRow) int {
		if (a.MissingSince == nil) != (b.MissingSince == nil) {
			if a.MissingSince == nil {
				return -1
			}

			return 1
		}

		return comparePaths(a.Path, b.Path)
	})

	// Equal files are one entry. The first one that is there stands for them, or else the first that is missing.
	first := make(map[uuid.UUID]*dbq.ListFilesOfEntriesRow, len(entries))
	for i := range files {
		if first[files[i].EntryID] == nil {
			first[files[i].EntryID] = &files[i]
		}
	}

	all := make([]Description, len(entries))
	for i, entry := range entries {
		all[i].SearchResult = entry

		file := first[entry.EntryID]
		if file != nil && entry.Kind != string(layout.Book) && entry.Kind != string(layout.Course) {
			all[i].FileName, all[i].Tuning = path.Base(file.Path), file.Tuning
		}
	}

	slices.SortFunc(all, func(a, b Description) int {
		return cmp.Or(
			compareNames(cmp.Or(a.FileName, a.Title), cmp.Or(b.FileName, b.Title)),
			a.EntryID.Compare(b.EntryID),
		)
	})

	return all
}
