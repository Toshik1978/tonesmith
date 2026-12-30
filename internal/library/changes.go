package library

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The most characters of the texts that a user writes about a book.
const (
	maxTitle       = 300
	maxPerson      = 300
	maxDescription = 5000
)

var (
	// ErrEntryShared is returned to a user who is no administrator for a change of an entry that everyone sees.
	ErrEntryShared = errors.New("library: only administrators change a shared entry")
	// ErrEntryNotChangeable is returned for a change that is only for a book, or for one that was added by hand.
	ErrEntryNotChangeable = errors.New("library: this entry cannot be changed so")
	// ErrInvalidEntry is matched by every [InvalidEntryError].
	ErrInvalidEntry = errors.New("library: invalid entry")
)

// InvalidEntryError is returned for texts that cannot be stored. It maps the name of each of these fields in the API to
// what is wrong with it, for the user to read; a message never repeats the text. It matches [ErrInvalidEntry].
type InvalidEntryError map[string]string

func (e InvalidEntryError) Error() string {
	return ErrInvalidEntry.Error() + ": " + strings.Join(e.Fields(), ", ")
}

// Is reports whether target is [ErrInvalidEntry].
func (InvalidEntryError) Is(target error) bool { return target == ErrInvalidEntry }

// Fields returns the names of the invalid fields, sorted.
func (e InvalidEntryError) Fields() []string { return slices.Sorted(maps.Keys(e)) }

// PaperBook is what a user says about a book that they have on paper. White space around the texts is dropped.
type PaperBook struct {
	// Title has 1 to 300 characters, none of them a control character.
	Title string
	// Person is the author, of at most 300 characters like those of Title; empty when not said.
	Person string
	// Description is plain text of at most 5000 characters, in which line breaks and tabs are allowed.
	Description string
}

// EntryChange is what to change of an entry; what is nil stays as it is.
type EntryChange struct {
	// Title, Person and Description are as in [PaperBook], and only for a book that was added by hand.
	Title, Person, Description *string
	// OwnPaper says whether the user owns a paper copy; only for a book.
	OwnPaper *bool
}

// AddPaperBook adds a book without a file, which belongs to user alone and needs no library. It may have the name of
// another one. It returns an [InvalidEntryError] for texts that cannot be stored.
func (e *Entries) AddPaperBook(ctx context.Context, user uuid.UUID, book PaperBook) (Entry, error) {
	texts, err := normalized(EntryChange{Title: &book.Title, Person: &book.Person, Description: &book.Description})
	if err != nil {
		return Entry{}, err
	}

	id := uuid.NewV7()

	// In a transaction, which tells when the user is no more.
	err = e.db.InTx(ctx, func(tx store.Tx) error {
		return dbq.New(tx).CreateEntry(ctx, dbq.CreateEntryParams{
			ID: id, OwnerID: &user, Kind: string(layout.Book), Title: *texts.Title, Person: *texts.Person,
			Description: *texts.Description, Paper: true, ByHand: true,
		})
	})
	if err != nil {
		return Entry{}, fmt.Errorf("adding a paper book: %w", err)
	}

	return e.Entry(ctx, user, id)
}

// Change changes the entry id for user, who may be an administrator, and returns it as it is then. The texts of a book
// that was added by hand are changed in place: what its user wrote is all that is known of it, so there is nothing to
// correct. It returns [ErrEntryNotFound], [ErrEntryShared], [ErrEntryNotChangeable] or an [InvalidEntryError] for what
// it refuses, and changes nothing then.
func (e *Entries) Change(
	ctx context.Context, user uuid.UUID, isAdmin bool, id uuid.UUID, change EntryChange,
) (Entry, error) {
	row, err := e.changeable(ctx, user, isAdmin, id)
	if err != nil {
		return Entry{}, err
	}

	writes := change.Title != nil || change.Person != nil || change.Description != nil
	isBook := corrected(row.OwnKind, row.Kind) == string(layout.Book)

	if (writes && !row.ByHand) || (change.OwnPaper != nil && !isBook) {
		return Entry{}, ErrEntryNotChangeable
	}

	change, err = normalized(change)
	if err != nil {
		return Entry{}, err
	}

	// An entry that is gone by now is not found below.
	_, err = e.queries.ChangeEntry(ctx, dbq.ChangeEntryParams{
		ID: id, UserID: user, IsAdmin: isAdmin,
		Title: change.Title, Person: change.Person, Description: change.Description, Paper: change.OwnPaper,
	})
	if err != nil {
		return Entry{}, fmt.Errorf("changing an entry: %w", err)
	}

	return e.Entry(ctx, user, id)
}

// Delete deletes the book id, which must have been added by hand, for user, who may be an administrator. It returns
// [ErrEntryNotFound], [ErrEntryShared] or [ErrEntryNotChangeable] for what it refuses.
func (e *Entries) Delete(ctx context.Context, user uuid.UUID, isAdmin bool, id uuid.UUID) error {
	row, err := e.changeable(ctx, user, isAdmin, id)
	if err != nil {
		return err
	}

	if !row.ByHand {
		return ErrEntryNotChangeable
	}

	_, err = e.queries.DeleteEntry(ctx, dbq.DeleteEntryParams{ID: id, UserID: user, IsAdmin: isAdmin})
	if err != nil {
		return fmt.Errorf("deleting an entry: %w", err)
	}

	return nil
}

// changeable is lookUp for a change: a shared entry is [ErrEntryShared] unless the user is an administrator.
func (e *Entries) changeable(ctx context.Context, user uuid.UUID, isAdmin bool, id uuid.UUID) (dbq.GetEntryRow, error) {
	row, err := e.lookUp(ctx, user, id)
	if err == nil && row.OwnerID == nil && !isAdmin {
		return dbq.GetEntryRow{}, ErrEntryShared
	}

	return row, err
}

// normalized returns change with its texts as they are stored, or an [InvalidEntryError] that names every one that
// cannot be.
func normalized(change EntryChange) (EntryChange, error) {
	invalid := InvalidEntryError{}

	for _, rule := range []struct {
		text           **string
		least, most    int
		allowed        string // control characters
		field, message string
	}{
		{
			&change.Title, 1, maxTitle, "", "title",
			fmt.Sprintf("Enter a title of 1 to %d characters without control characters.", maxTitle),
		},
		{
			&change.Person, 0, maxPerson, "", "person",
			fmt.Sprintf("Use at most %d characters, without control characters.", maxPerson),
		},
		{
			&change.Description, 0, maxDescription, "\n\t", "description",
			fmt.Sprintf("Use at most %d characters, without control characters.", maxDescription),
		},
	} {
		if *rule.text == nil {
			continue
		}

		text := strings.TrimSpace(strings.ReplaceAll(**rule.text, "\r\n", "\n"))
		length := utf8.RuneCountInString(text)
		forbidden := func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune(rule.allowed, r) }

		if length < rule.least || length > rule.most || !utf8.ValidString(text) ||
			strings.ContainsFunc(text, forbidden) {
			invalid[rule.field] = rule.message
		}

		*rule.text = &text
	}

	if len(invalid) > 0 {
		return EntryChange{}, invalid
	}

	return change, nil
}
