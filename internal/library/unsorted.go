package library

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// UnsortedItem is a folder or a file that waits for a decision of the user.
type UnsortedItem struct {
	Library     uuid.UUID
	LibraryName string
	// Shared says that every user sees what is in the library.
	Shared bool
	// Path is relative to the folder of the library.
	Path string
	// IsFolder says that it is a folder with everything below it, and not a single file.
	IsFolder bool
	// Files counts those of its files that wait, by their kind.
	Files map[string]int
	// Names are those of the first few of these files, without their folders.
	Names []string
}

// UnsortedPage is one page of what waits.
type UnsortedPage struct {
	Items []UnsortedItem
	// NextCursor returns the items after this page; empty when this is the last page.
	NextCursor string
	// Total is the number of items on all pages.
	Total int
	// Libraries is the number of libraries that the user sorts, also those in which nothing waits.
	Libraries int
}

// unsortedNames is how many names of files an item shows.
const unsortedNames = 3

// Unsorted returns a page of what waits in the libraries of user, and for an administrator in the shared ones, too: by
// library and then by path. It returns [ErrInvalidCursor] for a cursor it did not issue.
func (p *Placements) Unsorted(
	ctx context.Context, user uuid.UUID, isAdmin bool, cursor string, size int,
) (UnsortedPage, error) {
	queries := dbq.New(p.db)

	files, err := queries.ListUnfiledFiles(ctx, dbq.ListUnfiledFilesParams{UserID: user, IsAdmin: isAdmin})
	if err != nil {
		return UnsortedPage{}, fmt.Errorf("listing the files without an entry: %w", err)
	}

	placements, err := queries.ListPlacements(ctx, dbq.ListPlacementsParams{UserID: user, IsAdmin: isAdmin})
	if err != nil {
		return UnsortedPage{}, fmt.Errorf("listing the decisions: %w", err)
	}

	choices := make(map[uuid.UUID]map[string]layout.Choice)
	for i := range placements {
		placement := &placements[i]
		if choices[placement.LibraryID] == nil {
			choices[placement.LibraryID] = make(map[string]layout.Choice)
		}

		choices[placement.LibraryID][placement.Path] = layout.Choice(placement.Choice)
	}

	libraries, err := queries.CountLibrariesToSort(
		ctx, dbq.CountLibrariesToSortParams{UserID: user, IsAdmin: isAdmin},
	)
	if err != nil {
		return UnsortedPage{}, fmt.Errorf("counting the libraries: %w", err)
	}

	items := itemsOf(files, choices)
	total := len(items)

	page, next, err := pageOfPlaces(items, cursor, size, parsePlace, func(item *UnsortedItem) libraryPlace {
		return libraryPlace{library: item.Library, path: item.Path}
	})

	return UnsortedPage{Items: page, NextCursor: next, Total: total, Libraries: int(libraries)}, err
}

// itemsOf returns what waits of the files, in no order, by what was chosen in each library.
func itemsOf(files []dbq.ListUnfiledFilesRow, choices map[uuid.UUID]map[string]layout.Choice) []UnsortedItem {
	slices.SortFunc(files, func(a, b dbq.ListUnfiledFilesRow) int { return comparePaths(a.Path, b.Path) })

	var items []UnsortedItem

	at := make(map[libraryPlace]int) // the place of each item

	for i := range files {
		file := &files[i]

		waiting := layout.File([]string{file.Path}, choices[file.LibraryID]).Waiting
		if len(waiting) == 0 {
			continue
		}

		place := libraryPlace{library: file.LibraryID, path: waiting[0]}

		if _, known := at[place]; !known {
			at[place] = len(items)
			items = append(items, UnsortedItem{
				Library: file.LibraryID, LibraryName: file.LibraryName, Shared: file.Shared, Path: place.path,
				IsFolder: place.path != file.Path, Files: make(map[string]int),
			})
		}

		item := &items[at[place]]
		item.Files[file.Kind]++

		if len(item.Names) < unsortedNames {
			item.Names = append(item.Names, path.Base(file.Path))
		}
	}

	return items
}

// libraryPlace is a folder or file of a library. Lists of them are ordered by library, which is the order in which
// these were connected, and then by path.
type libraryPlace struct {
	library uuid.UUID
	path    string
}

func (p libraryPlace) compare(other libraryPlace) int {
	return cmp.Or(
		p.library.Compare(other.library),
		slices.CompareFunc(strings.Split(p.path, "/"), strings.Split(other.path, "/"), compareNames),
	)
}

// cursor encodes p, the last place of a page, as an opaque string.
func (p libraryPlace) cursor() string {
	return base64.RawURLEncoding.EncodeToString([]byte(p.library.String() + "/" + p.path))
}

// parsePlace decodes a cursor made by [libraryPlace.cursor], or returns [ErrInvalidCursor].
func parsePlace(cursor string) (libraryPlace, error) {
	raw, decodeErr := base64.RawURLEncoding.DecodeString(cursor)
	library, name, _ := strings.Cut(string(raw), "/")
	id, idErr := uuid.Parse(library)

	place := libraryPlace{library: id, path: name}
	if errors.Join(decodeErr, idErr) != nil || place.cursor() != cursor {
		return libraryPlace{}, ErrInvalidCursor
	}

	return place, nil
}

// place is where an item stands in a list that is ordered by it.
type place[P any] interface {
	compare(other P) int
	// cursor encodes it, as the last place of a page.
	cursor() string
}

// pageOfPlaces sorts items and returns those that come after cursor, at most size, and the cursor of the next page,
// which is empty on the last one. parse reads a cursor.
func pageOfPlaces[T any, P place[P]](
	items []T, cursor string, size int, parse func(cursor string) (P, error), placeOf func(*T) P,
) ([]T, string, error) {
	slices.SortFunc(items, func(a, b T) int { return placeOf(&a).compare(placeOf(&b)) })

	if cursor != "" {
		after, err := parse(cursor)
		if err != nil {
			return nil, "", err
		}

		items = slices.DeleteFunc(items, func(item T) bool { return placeOf(&item).compare(after) <= 0 })
	}

	if len(items) <= size {
		return items, "", nil
	}

	return items[:size], placeOf(&items[size-1]).cursor(), nil
}
