package library

import (
	"context"
	"encoding/base64"
	"path"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// CountsAsWaiting says that a folder or file waits for a decision of the user.
const CountsAsWaiting = "waiting"

// FolderItem is a folder or a file that lies directly in a folder.
type FolderItem struct {
	// Path is relative to the folder of the library.
	Path string
	// IsFolder says that it is a folder with everything below it, and not a single file.
	IsFolder bool
	// Files counts its files that are there, by their kind.
	Files map[string]int
	// CountsAs is what it is by the nearest decision or else by the layout: one of the choices of a user, or
	// [CountsAsWaiting]. It is empty for a folder of which nothing can be said as a whole: one that holds
	// several books, such as Books, or in which all was decided further down.
	CountsAs string
	// InParts says that a nearer decision makes something else of a part of it.
	InParts bool
	// Decided is the path of the decision that counts for it, which can be further up; empty when there is none.
	Decided string
	// Made are the kinds of the book or course that its own decision or the layout made of it, as that is shown and as
	// it was made. Empty for anything else, also for a part of a book, or for one that was moved out of the layout.
	Made []string
}

// FolderPage is one page of what lies directly in a folder.
type FolderPage struct {
	LibraryName string
	// Shared says that every user sees what is in the library.
	Shared bool
	// Self is the folder itself, the same on every page.
	Self  FolderItem
	Items []FolderItem
	// NextCursor returns the items after this page; empty when this is the last page.
	NextCursor string
}

// Folder returns a page of what lies directly in folder, a path in a library that user, who may be an administrator,
// decides about: folders first, then files. Missing files are left out, so a folder of missing files is empty. It
// refuses a path that is no folder, and a library, as [Placements.Decide] does, and returns [ErrInvalidCursor] for a
// cursor it did not issue.
func (p *Placements) Folder(
	ctx context.Context, user uuid.UUID, isAdmin bool, library uuid.UUID, folder, cursor string, size int,
) (FolderPage, error) {
	queries := dbq.New(p.db)

	row, files, err := filesToDecide(ctx, queries, user, isAdmin, library, folder)
	if err != nil {
		return FolderPage{}, err
	}

	placements, err := ListPlacements(ctx, queries, user, isAdmin)
	if err != nil {
		return FolderPage{}, err
	}

	made := make(map[string]Placement)

	for _, placement := range placements {
		if placement.Library == library {
			made[placement.Path] = placement
		}
	}

	self, items := lookInto(folder, files, made)
	page, next, err := pageOfPlaces(items, cursor, size, parseFolderPlace, placeInFolder)

	return FolderPage{
		LibraryName: row.Name, Shared: row.OwnerID == nil, Self: self, Items: page, NextCursor: next,
	}, err
}

// lookInto returns folder, below which files are, and what lies directly in it, in no order, by the decisions that were
// made.
func lookInto(
	folder string, files []dbq.ListFilesBelowFolderRow, made map[string]Placement,
) (self FolderItem, items []FolderItem) {
	// The layout only asks which paths were decided about.
	choices := make(map[string]layout.Choice, len(made))
	for decided, placement := range made {
		choices[decided] = layout.Choice(placement.Choice)
	}

	whole := newFolderPart(folder, true, choices)
	parts := make(map[string]*folderPart)

	for i := range files {
		file := &files[i]
		if file.Missing {
			continue
		}

		name, _, isFolder := strings.Cut(file.Path[len(folder)+1:], "/")
		direct := folder + "/" + name

		if parts[direct] == nil {
			parts[direct] = newFolderPart(direct, isFolder, choices)
		}

		nearest := layout.DecidedBy(file.Path, choices)
		parts[direct].add(file, nearest)
		whole.add(file, nearest)
	}

	items = make([]FolderItem, 0, len(parts))
	for _, part := range parts {
		items = append(items, part.settled(made))
	}

	return whole.settled(made), items
}

// folderPart is what is gathered about a folder or file from its files that are there, to tell then what it is.
type folderPart struct {
	FolderItem

	// nearer are the paths of the decisions about parts of it.
	nearer map[string]bool
	// entries are those of the files about which no nearer decision is.
	entries map[uuid.UUID]bool
	// holdsBook says that one of entries is shown as a book or course.
	holdsBook bool
	// shown and read are the kinds of the last of entries, as it is shown and as it was made.
	shown, read string
	// waits says that one of these files waits.
	waits bool
	// byLayout is what the layout says of all its files alike, and empty when it says different things of them.
	byLayout string
	// isBook says that the layout makes a book or course of it.
	isBook bool
}

func newFolderPart(name string, isFolder bool, choices map[string]layout.Choice) *folderPart {
	return &folderPart{
		Path: name, IsFolder: isFolder, Files: make(map[string]int), Decided: layout.DecidedBy(name, choices),
		nearer: make(map[string]bool), entries: make(map[uuid.UUID]bool),
	}
}

// add notes a file of the part, about which the decision at nearest is, or none.
func (p *folderPart) add(file *dbq.ListFilesBelowFolderRow, nearest string) {
	says, isBook := layoutOf(p.Path, file.Path)
	if len(p.Files) == 0 {
		p.byLayout, p.isBook = says, isBook
	} else if says != p.byLayout {
		p.byLayout = ""
	}

	p.Files[string(layout.KindOf(file.Path))]++

	switch {
	case nearest != p.Decided:
		p.nearer[nearest] = true
	case file.EntryID != nil:
		p.entries[*file.EntryID] = true
		p.holdsBook = p.holdsBook || isNew(file.EntryKind)
		p.shown, p.read = file.EntryKind, file.MadeKind
	case says == CountsAsWaiting:
		p.waits = true
	}
}

// settled returns the part with what it is once all its files are known.
func (p *folderPart) settled(made map[string]Placement) FolderItem {
	item, own := p.FolderItem, made[p.Decided]
	item.CountsAs = p.standing(own)

	if p.isMade(own) {
		for _, kind := range []string{p.shown, p.read} {
			if isNew(kind) && !slices.Contains(item.Made, kind) {
				item.Made = append(item.Made, kind)
			}
		}
	}

	for nearer := range p.nearer {
		item.InParts = item.InParts || isOther(made[nearer], own, item.CountsAs)
	}

	return item
}

// standing returns what the part counts as, by the decision own if there is one.
func (p *folderPart) standing(own Placement) string {
	switch {
	case p.Decided == "":
		return p.standingUndecided()
	case isNew(own.Choice) && own.Entry != nil:
		return choiceOf(own.Entry.Kind) // It can be corrected.
	case !p.IsFolder && own.Choice != ChoiceEntry && isNew(p.shown):
		return p.shown // A file that is found as a book.
	default:
		return own.Choice
	}
}

// standingUndecided returns what the part counts as when no decision is about it: by its entry, or else by the layout.
func (p *folderPart) standingUndecided() string {
	switch {
	case p.waits:
		return CountsAsWaiting
	case p.isOfLayout():
		return p.byLayout
	case len(p.entries) == 1:
		return p.standingOfEntry()
	case p.byLayout != CountsAsWaiting:
		return p.byLayout
	case len(p.entries) > 0 && !p.holdsBook:
		return ChoiceSingle // They were moved here together.
	default:
		return "" // Nothing waits in it: it has several books, or all was decided about further down.
	}
}

// isOfLayout reports whether the part is one of the folders at the top that the layout knows. They hold books and other
// entries, and are none.
func (p *folderPart) isOfLayout() bool {
	return !strings.Contains(p.Path, "/") && p.byLayout != CountsAsWaiting
}

// standingOfEntry returns what the part counts as when its files are of one entry, which it can have kept from another
// place. An entry that is no book or course is a song where the layout has songs.
func (p *folderPart) standingOfEntry() string {
	if !isNew(p.shown) && p.byLayout == ChoiceSongs {
		return ChoiceSongs
	}

	return choiceOf(p.shown)
}

// isMade reports whether a book or course was made of just this part, by the decision own about it or by the layout, so
// that another one would take its place.
func (p *folderPart) isMade(own Placement) bool {
	if p.Decided != "" {
		return p.Decided == p.Path && isNew(own.Choice)
	}

	return p.isBook
}

// layoutOf returns what the layout says of a folder or file because of file, which is that file or has it below it, in
// the words of a decision, and whether it makes a book or course of just that. It says nothing of the folders Books and
// Courses themselves. What it says of any other folder is the same for all files in it, whatever their kind.
func layoutOf(part, file string) (says string, isBook bool) {
	filing := layout.File([]string{file}, nil)

	switch {
	case len(filing.Waiting) > 0:
		if !within(part, filing.Waiting[0]) {
			return "", false
		}

		return CountsAsWaiting, false
	case layout.IsOfSong(file, nil):
		return ChoiceSongs, false
	case len(filing.Entries) > 0 && isNew(string(filing.Entries[0].Kind)):
		if key := filing.Entries[0].Key; within(part, key) {
			return string(filing.Entries[0].Kind), part == key
		}

		return "", false
	default:
		return ChoiceSingle, false // Also one that is found by its name only, as among single entries.
	}
}

// choiceOf returns the choice that makes an entry of this kind.
func choiceOf(kind string) string {
	if isNew(kind) {
		return kind
	}

	return ChoiceSingle
}

// isOther reports whether the decision near, about a part of a folder, makes something else of it than the folder is,
// which counts as countsAs by the decision own, if there is one.
func isOther(near, own Placement, countsAs string) bool {
	switch {
	case near.Choice != countsAs:
		return true
	case near.Choice == ChoiceSingle || near.Choice == ChoiceLeftOut:
		return false
	case near.Entry != nil && own.Entry != nil:
		return near.Entry.ID != own.Entry.ID
	default:
		return true // A book, a song or a folder of artists of its own.
	}
}

// folderPlace is the place of an item among those of its folder: folders first, then by name.
type folderPlace struct {
	isFolder bool
	name     string
}

func placeInFolder(item *FolderItem) folderPlace {
	return folderPlace{isFolder: item.IsFolder, name: path.Base(item.Path)}
}

func (p folderPlace) compare(other folderPlace) int {
	if p.isFolder != other.isFolder {
		if p.isFolder {
			return -1
		}

		return 1
	}

	return compareNames(p.name, other.name)
}

func (p folderPlace) cursor() string {
	kind := "file"
	if p.isFolder {
		kind = "folder"
	}

	return base64.RawURLEncoding.EncodeToString([]byte(kind + "/" + p.name))
}

// parseFolderPlace decodes a cursor made by [folderPlace.cursor], or returns [ErrInvalidCursor].
func parseFolderPlace(cursor string) (folderPlace, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	kind, name, _ := strings.Cut(string(raw), "/")

	place := folderPlace{isFolder: kind == "folder", name: name}
	if err != nil || place.cursor() != cursor {
		return folderPlace{}, ErrInvalidCursor
	}

	return place, nil
}
