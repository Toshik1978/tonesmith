package library

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// What of a longer query is not looked at: more than anybody types to find something.
const (
	maxSearchText  = 200 // characters
	maxSearchWords = 12
)

// Why a result matched: where the last of its words was found.
const (
	// ReasonName says that the title and the person have all words.
	ReasonName = "name"
	// ReasonFile says that it took the path, or the title and person, of a file.
	ReasonFile = "file"
	// ReasonDescription says that it took the description.
	ReasonDescription = "description"
)

// SearchQuery is what a user looks for.
type SearchQuery struct {
	// Text is what the user typed; no character has a meaning of its own. An empty or blank one browses all entries.
	// Of a very long one only the beginning is looked at.
	Text string
	// Kind narrows the results to one kind; empty for all.
	Kind string
	// Shared narrows the results to entries that everyone sees, or for false to those of the user alone; nil for all. A
	// file without an entry is left out then.
	Shared *bool
	// Cursor is empty for the first page, or the NextCursor of the page before.
	Cursor string
	// Size is the largest number of results of the page, which is at least 1.
	Size int

	// ids narrows browsing to these entries; nil for all.
	ids []uuid.UUID
}

// SearchPage is one page of results.
type SearchPage struct {
	Results []SearchResult
	// NextCursor returns the results after this page; empty when this is the last page.
	NextCursor string
}

// SearchResult is an entry, or a file that has no entry.
type SearchResult struct {
	// EntryID identifies the entry; [uuid.Nil] for a file without one.
	EntryID uuid.UUID
	// Kind is that of an entry. A file without an entry has its own, which can also be other; an e-book is a book.
	Kind string
	// Title and Person are the corrections of the user, or else what was read. A file without an entry that says no
	// title has its name as the title.
	Title, Person string
	// Guessed says that some of Title and Person was only taken from a name.
	Guessed bool
	// Shared says that every user sees it.
	Shared bool
	// Missing says that it is an entry with files of which none is there. A book that its user added by hand or owns on
	// paper is not missing.
	Missing bool
	// Reason is [ReasonName], [ReasonFile] or [ReasonDescription]; empty when browsing.
	Reason string
	// File is the file that matches best, for [ReasonFile]; else nil.
	File *SearchFile
	// Single is the file that the result is: that of a tab, track, video or document of which exactly one file is
	// there, or the file without an entry; else nil.
	Single *SearchFile
}

// SearchFile is a file of a result.
type SearchFile struct {
	ID uuid.UUID
	// Path is relative to the folder of the library.
	Path string
	// Kind is that of the file.
	Kind string
}

// Search finds what a user may see: what is theirs and what is shared. It is safe for concurrent use.
type Search struct {
	queries *dbq.Queries
}

// NewSearch returns a Search service on db.
func NewSearch(db *store.DB) *Search {
	return &Search{queries: dbq.New(db)}
}

// HasLibraries tells whether there is a library that user may see, their own or a shared one.
func (s *Search) HasLibraries(ctx context.Context, user uuid.UUID) (bool, error) {
	has, err := s.queries.HasLibraries(ctx, user)
	if err != nil {
		return false, fmt.Errorf("looking for a library: %w", err)
	}

	return has, nil
}

// Find returns a page of what user may see and what has every word of the query: an entry has those of its files, too.
// A word finds what begins with it, and one that finds nothing at all is replaced by the closest words of titles,
// persons, names of files and the songs of user. Matches of the name come first, then those of files and then those of
// descriptions; in each group whole words before beginnings, then by title. Without a text it returns the entries by
// title. It returns [ErrInvalidCursor] for a cursor it did not issue.
func (s *Search) Find(ctx context.Context, user uuid.UUID, query SearchQuery) (SearchPage, error) {
	after, err := ParsePosition(query.Cursor)
	if err != nil {
		return SearchPage{}, err
	}

	var page SearchPage

	if strings.TrimSpace(query.Text) == "" {
		page, err = s.browse(ctx, user, query, after)
	} else {
		var words [][]string

		words, err = s.Words(ctx, user, query.Text)
		if err != nil || len(words) == 0 {
			return SearchPage{}, err
		}

		page, err = s.search(ctx, user, query, words, after)
	}

	if err != nil {
		return SearchPage{}, err
	}

	if err := s.addSingleFiles(ctx, user, page.Results); err != nil {
		return SearchPage{}, err
	}

	if err := s.markMissing(ctx, user, page.Results); err != nil {
		return SearchPage{}, err
	}

	return page, nil
}

// Words returns, for each word of text, the words to look for, of which one is enough: itself, or the closest ones when
// it is nowhere in the libraries and songs that user may see. Each is quoted as a tsquery has it. It returns none when
// text has no word, or one that is nowhere and has no close one, as then nothing has all words.
func (s *Search) Words(ctx context.Context, user uuid.UUID, text string) ([][]string, error) {
	typed, err := s.queries.SplitSearchText(ctx, dbq.SplitSearchTextParams{
		Query: storable(text), MaxWords: maxSearchWords,
	})
	if err != nil {
		return nil, fmt.Errorf("splitting the query: %w", err)
	}

	words, asked := make([][]string, len(typed)), make([]string, len(typed))
	for i, word := range typed {
		asked[i] = quoted(word)
		words[i] = []string{asked[i]}
	}

	unmatched, err := s.queries.ListUnmatchedSearchWords(ctx, dbq.ListUnmatchedSearchWordsParams{
		UserID: user, Words: asked,
	})
	if err != nil {
		return nil, fmt.Errorf("looking the words up: %w", err)
	}

	if len(unmatched) == 0 {
		return words, nil
	}

	vocabulary, err := s.queries.ListSearchVocabulary(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("listing the known words: %w", err)
	}

	for i, word := range typed {
		if !slices.Contains(unmatched, asked[i]) {
			continue
		}

		if words[i] = closest(word, vocabulary); len(words[i]) == 0 {
			return nil, nil
		}

		for j, other := range words[i] {
			words[i][j] = quoted(other)
		}
	}

	return words, nil
}

// addSingleFiles names the file of each of the results that is one file. A file without an entry was found by itself.
func (s *Search) addSingleFiles(ctx context.Context, user uuid.UUID, results []SearchResult) error {
	var ids []uuid.UUID

	for i := range results {
		result := &results[i]

		switch {
		case result.EntryID == uuid.Nil():
			result.Single = result.File
		case result.Kind != string(layout.Book) && result.Kind != string(layout.Course):
			ids = append(ids, result.EntryID)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	rows, err := s.queries.ListSingleFiles(ctx, dbq.ListSingleFilesParams{Ids: ids, UserID: user})
	if err != nil {
		return fmt.Errorf("looking up the files of the results: %w", err)
	}

	files := make(map[uuid.UUID]*SearchFile, len(rows))
	for _, row := range rows {
		files[row.EntryID] = &SearchFile{ID: row.FileID, Path: row.Path, Kind: row.Kind}
	}

	for i := range results {
		if file := files[results[i].EntryID]; file != nil {
			results[i].Single = file
		}
	}

	return nil
}

// markMissing marks the results that are missing, see [SearchResult]. A missing file without an entry is not found at
// all.
func (s *Search) markMissing(ctx context.Context, user uuid.UUID, results []SearchResult) error {
	ids := make([]uuid.UUID, len(results))
	for i := range results {
		ids[i] = results[i].EntryID
	}

	missing, err := s.queries.ListMissingEntries(ctx, dbq.ListMissingEntriesParams{Ids: ids, UserID: user})
	if err != nil {
		return fmt.Errorf("looking up which results are missing: %w", err)
	}

	for i := range results {
		results[i].Missing = slices.Contains(missing, results[i].EntryID)
	}

	return nil
}

func (s *Search) browse(
	ctx context.Context, user uuid.UUID, query SearchQuery, after Position,
) (SearchPage, error) {
	rows, err := s.queries.BrowseEntries(ctx, dbq.BrowseEntriesParams{
		UserID:     user,
		OnlyKind:   optional(query.Kind),
		OnlyShared: query.Shared,
		OnlyIds:    query.ids,
		AfterTitle: after.Title,
		AfterID:    after.ID,
		PageSize:   OneMore(query.Size),
	})
	if err != nil {
		return SearchPage{}, fmt.Errorf("listing the entries: %w", err)
	}

	results, next := PageOf(rows, query.Size, func(row *dbq.BrowseEntriesRow) (SearchResult, Position) {
		return SearchResult{
			EntryID: row.ID, Kind: row.Kind, Title: row.Title, Person: row.Person,
			Guessed: row.Guessed, Shared: row.Shared,
		}, Position{Title: row.SortTitle, ID: row.ID}
	})

	return SearchPage{Results: results, NextCursor: next}, nil
}

// search finds what has all words, as [Search.Words] returns them.
func (s *Search) search(
	ctx context.Context, user uuid.UUID, query SearchQuery, words [][]string, after Position,
) (SearchPage, error) {
	params := dbq.SearchLibraryParams{
		UserID:       user,
		WordCount:    int64(len(words)),
		OnlyKind:     optional(query.Kind),
		OnlyShared:   query.Shared,
		AfterPlace:   after.Place,
		AfterPartial: after.Partial,
		AfterTitle:   after.Title,
		AfterID:      after.ID,
		PageSize:     OneMore(query.Size),
	}

	var number int32
	for _, alternatives := range words {
		for _, word := range alternatives {
			params.Numbers = append(params.Numbers, number)
			params.Words = append(params.Words, word)
		}

		number++
	}

	rows, err := s.queries.SearchLibrary(ctx, params)
	if err != nil {
		return SearchPage{}, fmt.Errorf("searching: %w", err)
	}

	results, next := PageOf(rows, query.Size, func(row *dbq.SearchLibraryRow) (SearchResult, Position) {
		return resultOf(row), Position{Place: row.Place, Partial: row.Partial, Title: row.SortTitle, ID: row.ID}
	})

	return SearchPage{Results: results, NextCursor: next}, nil
}

// storable returns the beginning of text without what the database refuses in a text.
func storable(text string) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, " "), "\x00", " ")
	if runes := []rune(text); len(runes) > maxSearchText {
		return string(runes[:maxSearchText])
	}

	return text
}

// quoted returns word as a tsquery has it, so that none of its characters is an operator.
func quoted(word string) string {
	return "'" + strings.NewReplacer(`'`, `''`, `\`, `\\`).Replace(word) + "'"
}

// closest returns the words of vocabulary with the fewest typing errors between them and word, or none when these are
// too many for its length. A number, or a word with one, is never taken for another, and neither is a very short word.
func closest(word string, vocabulary []string) []string {
	letters := []rune(word)
	limit := allowedErrors(len(letters))

	if limit == 0 || strings.ContainsFunc(word, unicode.IsDigit) {
		return nil
	}

	var found []string

	for _, candidate := range vocabulary {
		other := []rune(candidate)
		if max(len(letters)-len(other), len(other)-len(letters)) > limit {
			continue
		}

		switch errs := typingErrors(letters, other); {
		case errs < limit:
			limit, found = errs, append(found[:0], candidate)
		case errs == limit:
			found = append(found, candidate)
		}
	}

	return found
}

// allowedErrors is how many typing errors a word of so many letters may have.
func allowedErrors(letters int) int {
	switch {
	case letters < 3:
		return 0
	case letters < 5:
		return 1
	case letters < 8:
		return 2
	default:
		return 3
	}
}

// typingErrors counts the letters to add, drop or change to get from one word to the other, where a swap of neighbours
// is one error, too (the optimal string alignment distance).
func typingErrors(from, to []rune) int {
	// Each row has the distances between a beginning of from and every beginning of to.
	beforeLast, last, row := make([]int, len(to)+1), make([]int, len(to)+1), make([]int, len(to)+1)
	for j := range last {
		last[j] = j
	}

	for i := range from {
		row[0] = i + 1

		for j := range to {
			change := last[j]
			if from[i] != to[j] {
				change++
			}

			row[j+1] = min(change, last[j+1]+1, row[j]+1)

			if i > 0 && j > 0 && from[i] == to[j-1] && from[i-1] == to[j] {
				row[j+1] = min(row[j+1], beforeLast[j-1]+1)
			}
		}

		beforeLast, last, row = last, row, beforeLast
	}

	return last[len(to)]
}

func resultOf(row *dbq.SearchLibraryRow) SearchResult {
	result := SearchResult{
		EntryID: row.ID, Kind: row.Kind, Title: row.Title, Person: row.Person,
		Guessed: row.Guessed, Shared: row.Shared, Reason: reasonOf(row.Place),
	}
	if row.Loose {
		result.EntryID = uuid.Nil()
	}

	if row.FileID != nil {
		result.File = &SearchFile{ID: *row.FileID, Path: *row.FilePath, Kind: *row.FileKind}
	}

	return result
}

// reasonOf names a place of the query SearchLibrary.
func reasonOf(place int32) string {
	switch place {
	case 1:
		return ReasonName
	case 2:
		return ReasonFile
	default:
		return ReasonDescription
	}
}

// optional returns nil for an empty text.
func optional(text string) *string {
	if text == "" {
		return nil
	}

	return &text
}
