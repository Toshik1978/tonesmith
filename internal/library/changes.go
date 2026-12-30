package library

import (
	"context"
	"database/sql"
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
	// ErrEntryNotChangeable is returned for a change or a deletion that the entry cannot have.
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
	// Kind corrects the kind of an entry that was not added by hand.
	Kind *string
	// Title, Person and Description are as in [PaperBook]. They correct what was read; a book that was added by hand is
	// changed itself.
	Title, Person, Description *string
	// TakeBack names the fields whose correction goes, so that what was read is shown again.
	TakeBack []string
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

// Change changes the entry id for user, who may be an administrator, and returns it as it is then. What was read is
// corrected: the correction is kept apart from it and stays when it is read again. A book that was added by hand has
// nothing to correct, as what its user wrote is all that is known of it: its texts are changed in place. An entry with
// more than one file can only be a book or a course. It returns [ErrEntryNotFound], [ErrEntryShared],
// [ErrEntryNotChangeable] or an [InvalidEntryError] for what it refuses, and changes nothing then.
func (e *Entries) Change(
	ctx context.Context, user uuid.UUID, isAdmin bool, id uuid.UUID, change EntryChange,
) (Entry, error) {
	err := e.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// Files are joined to it under the same lock.
		row, txErr := changeable(ctx, queries, user, isAdmin, id)
		if txErr != nil {
			return txErr
		}

		txErr = requireChangeable(ctx, queries, row, change)
		if txErr != nil {
			return txErr
		}

		change, txErr = normalized(change)
		if txErr != nil {
			return txErr
		}

		if row.ByHand {
			_, txErr = queries.ChangeEntry(ctx, dbq.ChangeEntryParams{
				ID: id, UserID: user, IsAdmin: isAdmin,
				Title: change.Title, Person: change.Person, Description: change.Description, Paper: change.OwnPaper,
			})
		} else {
			_, txErr = queries.SetEntryCorrections(ctx, correctionsOf(row, user, isAdmin, change))
		}

		if txErr != nil {
			return fmt.Errorf("storing the change: %w", txErr)
		}

		return nil
	})
	if err != nil {
		return Entry{}, fmt.Errorf("changing an entry: %w", err)
	}

	return e.Entry(ctx, user, id)
}

// requireChangeable returns [ErrEntryNotChangeable] for a change that the entry row cannot have.
func requireChangeable(ctx context.Context, queries *dbq.Queries, row dbq.GetEntryRow, change EntryChange) error {
	if row.ByHand && (change.Kind != nil || len(change.TakeBack) > 0) {
		return ErrEntryNotChangeable
	}

	kind := corrected(correctionAfter(row.OwnKind, change.Kind, change, FieldKind), row.Kind)
	if change.OwnPaper != nil && kind != string(layout.Book) {
		return ErrEntryNotChangeable
	}

	if kind == corrected(row.OwnKind, row.Kind) || isNew(kind) {
		return nil
	}

	count, err := queries.CountFilesOfEntry(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("counting the files of the entry: %w", err)
	}

	if count.Files > 1 {
		return ErrEntryNotChangeable
	}

	return nil
}

// correctionsOf returns all corrections of the entry row after change.
func correctionsOf(
	row dbq.GetEntryRow, user uuid.UUID, isAdmin bool, change EntryChange,
) dbq.SetEntryCorrectionsParams {
	corrections := dbq.SetEntryCorrectionsParams{
		ID: row.ID, UserID: user, IsAdmin: isAdmin, Paper: row.Paper,
		OwnKind:        correctionAfter(row.OwnKind, change.Kind, change, FieldKind),
		OwnTitle:       correctionAfter(row.OwnTitle, change.Title, change, FieldTitle),
		OwnPerson:      correctionAfter(row.OwnPerson, change.Person, change, FieldPerson),
		OwnDescription: correctionAfter(row.OwnDescription, change.Description, change, FieldDescription),
	}

	if change.OwnPaper != nil {
		corrections.Paper = *change.OwnPaper
	}

	return corrections
}

// correctionAfter returns the correction of a field after change, which gives it the value given, if any.
func correctionAfter(before, given *string, change EntryChange, field string) *string {
	switch {
	case slices.Contains(change.TakeBack, field):
		return nil
	case given != nil:
		return given
	default:
		return before
	}
}

// Delete deletes the entry id for user, who may be an administrator: a book that was added by hand, or an entry whose
// files are all missing. What is known of its missing files goes with it, so that they do not wait to be sorted, and
// files that were joined to such a book and are there are filed anew. It returns [ErrEntryNotFound], [ErrEntryShared]
// or [ErrEntryNotChangeable] for what it refuses.
func (e *Entries) Delete(ctx context.Context, user uuid.UUID, isAdmin bool, id uuid.UUID) error {
	err := e.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		// Before the entry, as everywhere.
		libraries, txErr := queries.LockLibrariesOfEntry(ctx, dbq.LockLibrariesOfEntryParams{
			EntryID: id, UserID: user, IsAdmin: isAdmin,
		})
		if txErr != nil {
			return fmt.Errorf("locking the libraries of the entry: %w", txErr)
		}

		txErr = deleteEntry(ctx, queries, user, isAdmin, id)
		if txErr != nil {
			return txErr
		}

		for i := range libraries {
			txErr = withNames(ctx, queries, libraries[i].ID, func() error {
				_, err := fileUnfiled(ctx, queries, libraries[i])

				return err
			})
			if txErr != nil {
				return txErr
			}

			// The missing files that went can have been the last ones of an entry that was set aside.
			if txErr = queries.DeleteEmptyEntries(ctx, libraries[i].OwnerID); txErr != nil {
				return fmt.Errorf("deleting the empty entries: %w", txErr)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("deleting an entry: %w", err)
	}

	return nil
}

// deleteEntry deletes the entry id with its missing files, or refuses to, as [Entries.Delete] says.
func deleteEntry(ctx context.Context, queries *dbq.Queries, user uuid.UUID, isAdmin bool, id uuid.UUID) error {
	row, err := changeable(ctx, queries, user, isAdmin, id)
	if err != nil {
		return err
	}

	count, err := queries.CountFilesOfEntry(ctx, id)
	if err != nil {
		return fmt.Errorf("counting the files of the entry: %w", err)
	}

	// Calibre still has a book without files, and would bring it back.
	if !row.ByHand && count.Present > 0 || row.CalibreLibraryID != nil && count.Files == 0 {
		return ErrEntryNotChangeable
	}

	err = queries.DeleteMissingFilesOfEntry(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting the missing files of the entry: %w", err)
	}

	_, err = queries.DeleteEntry(ctx, dbq.DeleteEntryParams{ID: id, UserID: user, IsAdmin: isAdmin})
	if err != nil {
		return fmt.Errorf("deleting the row of the entry: %w", err)
	}

	return nil
}

// changeable returns the row of the entry id, locked until the transaction of queries ends, or [ErrEntryNotFound] for
// one that is neither the user's nor shared. A shared entry is [ErrEntryShared] unless the user is an administrator.
func changeable(
	ctx context.Context, queries *dbq.Queries, user uuid.UUID, isAdmin bool, id uuid.UUID,
) (dbq.GetEntryRow, error) {
	_, err := queries.LockEntry(ctx, dbq.LockEntryParams{ID: id, UserID: user})

	var row dbq.GetEntryRow
	if err == nil {
		// Once more, as a reading can have joined the entry to another one while this waited for the lock.
		row, err = queries.GetEntry(ctx, dbq.GetEntryParams{ID: id, UserID: user})
	}

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return dbq.GetEntryRow{}, ErrEntryNotFound
	case err != nil:
		return dbq.GetEntryRow{}, fmt.Errorf("looking the entry up: %w", err)
	case row.OwnerID == nil && !isAdmin:
		return dbq.GetEntryRow{}, ErrEntryShared
	}

	return row, nil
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
