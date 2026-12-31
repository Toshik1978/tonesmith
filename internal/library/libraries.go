// Package library keeps the libraries: the folders of the server that administrators connect, and what is found in
// them. It writes to a connected folder only what scan adds to one for which an administrator allowed it. Paths and
// names of files are private to the owner of a library, so its errors hold none and may be logged.
package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
	"github.com/Toshik1978/tonesmith/internal/names"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// ownerKey is the foreign key by which a library names its owner.
const ownerKey = "libraries_owner_id_fkey"

// acceptsFilesCheck is the constraint that lets only the plain folder of one user accept files.
const acceptsFilesCheck = "libraries_accepts_files_check"

// The kinds of a library.
const (
	// KindFolder is a folder with files.
	KindFolder = "folder"
	// KindCalibre is a library of the e-book program Calibre, of which the books with one tag are taken.
	KindCalibre = "calibre"
)

var (
	// ErrInvalidName is returned for a name that breaks the rule of [names.Normalize].
	ErrInvalidName = errors.New("library: invalid name")
	// ErrInvalidTag is returned for a library of Calibre without a tag that one of its books has, and for a tag for any
	// other folder.
	ErrInvalidTag = errors.New("library: no such tag of books in Calibre")
	// ErrCalibreUnreadable is returned when the database of Calibre is not there, in use, damaged or takes too long.
	ErrCalibreUnreadable = errors.New("library: the Calibre library cannot be read")
	// ErrSharingUnconfirmed is returned for a library that everyone would see while nobody has confirmed the right to
	// share it.
	ErrSharingUnconfirmed = errors.New("library: the right to share is not confirmed")
	// ErrLibraryOfOther is returned to an administrator who would show the library of another user to somebody else.
	ErrLibraryOfOther = errors.New("library: only its user decides who sees a library")
	// ErrLibraryNotEligible is returned for a library to which no files may be added: one of Calibre, of everyone, or
	// that got another audience while that was asked for.
	ErrLibraryNotEligible = errors.New("library: files can be added only to the folder of one user")
	// ErrLibraryNotWritable is returned when no file can be made in the folder of a library, also when it is out of
	// reach.
	ErrLibraryNotWritable = errors.New("library: no file can be made in the folder")
	// ErrNoHardLinks is returned when the file system of the folder knows no hard links, without which no file is
	// added.
	ErrNoHardLinks = errors.New("library: the file system of the folder has no hard links")
	// ErrOwnerNotFound is returned for an owner who has no account.
	ErrOwnerNotFound = errors.New("library: no such owner")
	// ErrFolderNotFound is returned for a path that leads to no folder, and likewise for one outside the roots, so that
	// the answer does not tell what is there.
	ErrFolderNotFound = errors.New("library: no such folder below the roots")
	// ErrFolderUnreadable is returned for a folder within the roots that is there, but that the service has no right to
	// list.
	ErrFolderUnreadable = errors.New("library: no right to list the folder")
	// ErrFolderTaken is returned for a folder that is connected already, or lies inside or around one that is.
	ErrFolderTaken = errors.New("library: the folder is, or is inside or around, a connected one")
	// ErrLibraryNotFound is returned for an ID that names no library.
	ErrLibraryNotFound = errors.New("library: no such library")
)

// Library is a connected folder as administrators see it. It tells no names of files.
type Library struct {
	// ID identifies the library.
	ID uuid.UUID
	// OwnerID is the user whose library it is; [uuid.Nil] for one of everyone.
	OwnerID uuid.UUID
	// SharedBy is who confirmed the right to share a library of everyone; [uuid.Nil] when that user is no more, and for
	// the library of a user.
	SharedBy uuid.UUID
	// SharedAt is when that was, in UTC; nil for the library of a user.
	SharedAt *time.Time
	// Name is the name the administrator gave it.
	Name string
	// Kind is [KindFolder] or [KindCalibre].
	Kind string
	// Tag is the tag of the books that are taken from a library of Calibre; empty for any other.
	Tag string
	// AcceptsFiles says that the owner may add files to the folder.
	AcceptsFiles bool
	// Path is the folder, with every symbolic link resolved.
	Path string
	// State is new, reading, ready, unreachable, no_tagged_books or failed.
	State string
	// LastReadAt is when the last complete reading ended, in UTC; nil before the first.
	LastReadAt *time.Time
	// Files is the number of files that are there and known.
	Files int64
	// UnreadableFiles is the number of files that could not be read. It includes files that are not among Files, as
	// the last complete reading could not open them, and counts a folder that it could not open as one.
	UnreadableFiles int64
}

// Folder is a folder of the server that can be connected or looked into.
type Folder struct {
	// Name is the name of the folder; for a root its path.
	Name string
	// Path is what [Libraries.Folders] and [Libraries.Connect] take.
	Path string
	// Calibre says that it holds a library of Calibre.
	Calibre bool
}

// ConnectInput says what to connect, and for whom.
type ConnectInput struct {
	// OwnerID is the user whose library it will be; [uuid.Nil] shares it with everyone.
	OwnerID uuid.UUID
	// ConfirmRight says that the administrator has the right to share everything in it. Only sharing needs it.
	ConfirmRight bool
	// Name is trimmed and must then have 1 to 80 characters.
	Name string
	// Path is the absolute path of the folder. One that holds a library of Calibre is connected as that.
	Path string
	// Tag is the tag of the books to take, exactly as Calibre has it, for a library of Calibre and no other.
	Tag string
}

// Config holds what a [Libraries] service needs.
type Config struct {
	// DB is the database; each change runs in one transaction on it.
	DB *store.DB
	// Roots are the folders, as absolute paths, that the operator opened. Only they and what is below them can be
	// connected.
	Roots []string
	// Clock times the libraries and the security events.
	Clock clock.Clock
	// EnqueueReading asks for a reading of a library, unless one waits or runs already. It works in the given
	// transaction, so that a library is not connected without its first reading.
	EnqueueReading func(ctx context.Context, tx store.Tx, id uuid.UUID) error
}

// Libraries carries out what an administrator does to libraries: choose a folder, connect, list, change, have it read
// and disconnect. It does not ask who calls: that the actor is a signed-in administrator is established by the caller.
// It is safe for concurrent use.
type Libraries struct {
	db             *store.DB
	roots          []string
	clock          clock.Clock
	enqueueReading func(ctx context.Context, tx store.Tx, id uuid.UUID) error
}

// NewLibraries returns a Libraries service built from cfg.
func NewLibraries(cfg Config) *Libraries {
	return &Libraries{db: cfg.DB, roots: cfg.Roots, clock: cfg.Clock, enqueueReading: cfg.EnqueueReading}
}

// Folders returns the folders directly below parent that can be connected or looked into, by name; for an empty parent
// the roots that are there. Left out are links, names that begin with an underscore or a dot, which a reading ignores,
// and connected folders with what is below them. It returns [ErrFolderNotFound] for a parent that is not there, is
// outside the roots or belongs to a library, and [ErrFolderUnreadable] for one that the service has no right to list.
func (l *Libraries) Folders(ctx context.Context, parent string) ([]Folder, error) {
	connected, err := dbq.New(l.db).ListLibraryPathsOfAnyOwner(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the connected folders: %w", err)
	}

	inLibrary := func(path string) bool {
		return slices.ContainsFunc(connected, func(folder string) bool { return within(path, folder) })
	}

	var candidates []Folder

	if parent == "" {
		candidates = l.rootFolders()
	} else {
		// Before anything else is said about the parent: what is in a library is its owner's.
		if path, resolveErr := resolve(parent); resolveErr != nil || inLibrary(path) {
			return nil, ErrFolderNotFound
		}

		if candidates, err = l.foldersIn(parent); err != nil {
			return nil, err
		}
	}

	folders := slices.DeleteFunc(candidates, func(candidate Folder) bool { return inLibrary(candidate.Path) })
	for i := range folders {
		folders[i].Calibre = holdsCalibre(folders[i].Path)
	}

	return folders, nil
}

// Connect connects a folder on behalf of the administrator actor, who acts from client, and records library_connected.
// For one of everyone it records library_shared as well, and who confirmed the right to share. The library is new until
// its first reading, which is enqueued with it. It returns [ErrSharingUnconfirmed], [ErrInvalidName],
// [ErrFolderNotFound], [ErrFolderUnreadable], [ErrCalibreUnreadable], [ErrInvalidTag], [ErrFolderTaken] or
// [ErrOwnerNotFound] for what it refuses.
func (l *Libraries) Connect(
	ctx context.Context,
	actor uuid.UUID,
	input ConnectInput,
	client auth.ClientInfo,
) (Library, error) {
	name, err := nameToConnect(input)
	if err != nil {
		return Library{}, err
	}

	path, kind, err := l.folderToConnect(ctx, input)
	if err != nil {
		return Library{}, err
	}

	var row dbq.Library

	to := audienceOf(input.OwnerID, actor, l.clock.Now())

	err = l.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		if txErr := requireFree(ctx, queries, path); txErr != nil {
			return txErr
		}

		var txErr error

		row, txErr = queries.CreateLibrary(ctx, dbq.CreateLibraryParams{
			ID: uuid.NewV7(), CreatedAt: l.clock.Now(), Name: name, Kind: kind, Path: path, Tag: input.Tag,
			OwnerID: to.OwnerID, SharedBy: to.SharedBy, SharedAt: to.SharedAt,
		})
		if store.IsForeignKeyViolation(txErr, ownerKey) {
			return ErrOwnerNotFound
		}

		if txErr != nil {
			return fmt.Errorf("storing the library: %w", txErr)
		}

		if txErr = l.enqueueReading(ctx, tx, row.ID); txErr != nil {
			return fmt.Errorf("enqueuing the first reading: %w", txErr)
		}

		txErr = l.record(ctx, tx, securitylog.LibraryConnected, actor, row, client)
		if txErr != nil || row.OwnerID != nil {
			return txErr
		}

		return l.record(ctx, tx, securitylog.LibraryShared, actor, row, client)
	})
	if err != nil {
		return Library{}, fmt.Errorf("connecting a library: %w", err)
	}

	return libraryOf(row), nil
}

// Tags returns the tags that books have in the library of Calibre in the folder at path, by name. The folder is one
// that can be connected, or a library of Calibre that is, whoever it belongs to; any other is [ErrFolderNotFound]. It
// returns [ErrFolderUnreadable], or [ErrCalibreUnreadable] also when there is no such library.
func (l *Libraries) Tags(ctx context.Context, path string) ([]Tag, error) {
	resolved, err := resolve(path)
	if err != nil {
		return nil, err
	}

	queries := dbq.New(l.db)

	isConnected, err := queries.HasCalibreLibraryAt(ctx, resolved)
	if err != nil {
		return nil, fmt.Errorf("looking for the library: %w", err)
	}

	connected, err := queries.ListLibraryPathsOfAnyOwner(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the connected folders: %w", err)
	}

	// Before anything else is said about the folder: what is in a library is its owner's.
	if !isConnected && !isFree(resolved, connected) {
		return nil, ErrFolderNotFound
	}

	if resolved, err = resolveInRoots(l.roots, path); err != nil {
		return nil, err
	}

	return tagsIn(ctx, resolved)
}

// List returns every library, whoever owns it, by name.
func (l *Libraries) List(ctx context.Context) ([]Library, error) {
	rows, err := dbq.New(l.db).ListLibrariesOfAnyOwner(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the libraries: %w", err)
	}

	list := make([]Library, len(rows))
	for i := range rows {
		list[i] = libraryOf(rows[i].Library)
		list[i].Files, list[i].UnreadableFiles = rows[i].Files, rows[i].UnreadableFiles
	}

	return list, nil
}

// ReadNow asks for a reading of the library id, unless one waits or runs already. It returns [ErrLibraryNotFound] for
// an unknown library.
func (l *Libraries) ReadNow(ctx context.Context, id uuid.UUID) error {
	err := l.db.InTx(ctx, func(tx store.Tx) error {
		// Without a lock, which a reading holds while it stores what it found: a library that is disconnected at this
		// moment is nothing to the reading.
		_, txErr := dbq.New(tx).GetLibraryOfAnyOwner(ctx, id)
		if errors.Is(txErr, sql.ErrNoRows) {
			return ErrLibraryNotFound
		}

		if txErr != nil {
			return fmt.Errorf("looking the library up: %w", txErr)
		}

		return l.enqueueReading(ctx, tx, id)
	})
	if err != nil {
		return fmt.Errorf("asking for a reading: %w", err)
	}

	return nil
}

// Disconnect removes the library id on behalf of the administrator actor, who acts from client, and records
// library_disconnected. What is known of its files goes with it, and so does every entry of it, corrections included,
// unless it was made by hand, has a file of another library, or files of another library can go back to it. A shared
// entry that stays gets another place if its place was there. The files themselves stay. It returns
// [ErrLibraryNotFound] for an unknown library.
func (l *Libraries) Disconnect(ctx context.Context, actor, id uuid.UUID, client auth.ClientInfo) error {
	err := l.db.InTx(ctx, func(tx store.Tx) error {
		queries := dbq.New(tx)

		row, txErr := lockLibrary(ctx, queries, id)
		if txErr != nil {
			return txErr
		}

		// The books, before the library goes that tells which they are.
		if row.Kind == KindCalibre {
			txErr = letGoOfAll(ctx, queries, row)
			if txErr != nil {
				return txErr
			}
		}

		disconnect := func() error {
			if err := queries.DeleteEntriesOnlyInLibrary(ctx, id); err != nil {
				return fmt.Errorf("deleting the entries: %w", err)
			}

			if _, err := queries.DeleteLibraryOfAnyOwner(ctx, id); err != nil {
				return fmt.Errorf("deleting the library: %w", err)
			}

			return nil
		}

		txErr = hidingPlaces(ctx, queries, row, func() error { return withNames(ctx, queries, id, disconnect) })
		if txErr != nil {
			return txErr
		}

		return l.record(ctx, tx, securitylog.LibraryDisconnected, actor, row, client)
	})
	if err != nil {
		return fmt.Errorf("disconnecting a library: %w", err)
	}

	return nil
}

// record stores, in tx, the security event kind of what actor did to the library row from client.
func (l *Libraries) record(
	ctx context.Context,
	tx store.Tx,
	kind securitylog.Kind,
	actor uuid.UUID,
	row dbq.Library,
	client auth.ClientInfo,
) error {
	err := securitylog.NewRecorder(tx, l.clock).Record(ctx, securitylog.Event{
		Kind: kind, ActorUserID: actor, TargetUserID: libraryOf(row).OwnerID, IP: client.IP,
	})
	if err != nil {
		return fmt.Errorf("recording the %s event: %w", kind, err)
	}

	return nil
}

// rootFolders returns the roots that are there, under their resolved paths, also those that the service has no right to
// list: whoever looks into one is told so. The top of the file system cannot be a library and is left out.
func (l *Libraries) rootFolders() []Folder {
	folders := make([]Folder, 0, len(l.roots))

	for _, root := range l.roots {
		if path, err := resolve(root); err == nil && path != "/" {
			folders = append(folders, Folder{Name: root, Path: path})
		}
	}

	return folders
}

// foldersIn returns the folders directly in parent that a reading would not ignore, by name.
func (l *Libraries) foldersIn(parent string) ([]Folder, error) {
	path, err := resolveInRoots(l.roots, parent)
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, ErrFolderNotFound // without the cause, which names the path
	}

	folders := make([]Folder, 0, len(entries))

	for _, entry := range entries {
		if entry.IsDir() && offered(entry.Name()) {
			folders = append(folders, Folder{Name: entry.Name(), Path: filepath.Join(path, entry.Name())})
		}
	}

	return folders, nil
}

// resolveInRoots is [resolve] for a folder that must be one of roots or lie below one, which else is
// [ErrFolderNotFound], and that the service can list, which else is [ErrFolderUnreadable]. A path with steps up is not
// followed: it could pass through a folder outside the roots and so tell whether that is there.
func resolveInRoots(roots []string, path string) (string, error) {
	if filepath.Clean(path) != path {
		return "", ErrFolderNotFound
	}

	resolved, err := resolve(path)
	if err != nil {
		return "", err
	}

	// A root may itself be reached through a link. One that is not there has nothing below it.
	inRoots := slices.ContainsFunc(roots, func(root string) bool {
		folder, rootErr := resolve(root)

		return rootErr == nil && within(resolved, folder)
	})
	if !inRoots {
		return "", ErrFolderNotFound
	}

	folder, err := scan.Open(resolved)
	if errors.Is(err, fs.ErrPermission) {
		return "", ErrFolderUnreadable
	}

	if err != nil {
		return "", ErrFolderNotFound
	}

	if err = folder.Close(); err != nil {
		return "", ErrFolderNotFound
	}

	return resolved, nil
}

// resolve returns the one spelling of the absolute path of a folder, with every link resolved, or [ErrFolderNotFound].
// The error does not hold the cause, which would name the path.
func resolve(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", ErrFolderNotFound
	}

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", ErrFolderNotFound
	}

	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return "", ErrFolderNotFound
	}

	return resolved, nil
}

// within reports whether path is folder or lies below it. Both are resolved.
func within(path, folder string) bool {
	return path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, "/")+"/")
}

// offered reports whether a folder of that name is offered: a reading ignores the others, or cannot store their names.
func offered(name string) bool {
	return !strings.HasPrefix(name, "_") && !strings.HasPrefix(name, ".") && utf8.ValidString(name)
}

// requireFree returns [ErrFolderTaken] when the folder at path is connected, or lies inside or around one that is. No
// other folder is connected until the transaction of queries ends.
func requireFree(ctx context.Context, queries *dbq.Queries, path string) error {
	if err := queries.LockLibraryPaths(ctx); err != nil {
		return fmt.Errorf("locking the connected folders: %w", err)
	}

	connected, err := queries.ListLibraryPathsOfAnyOwner(ctx)
	if err != nil {
		return fmt.Errorf("listing the connected folders: %w", err)
	}

	if !isFree(path, connected) {
		return ErrFolderTaken
	}

	return nil
}

// isFree reports whether the folder at path is none of the connected ones, and lies neither inside nor around one.
func isFree(path string, connected []string) bool {
	return !slices.ContainsFunc(connected, func(folder string) bool {
		return within(path, folder) || within(folder, path)
	})
}

// folderToConnect returns the path of the folder for what input says, with every link resolved, and the kind of library
// that it is, or an error when it cannot be connected with that tag.
func (l *Libraries) folderToConnect(ctx context.Context, input ConnectInput) (path, kind string, err error) {
	path, err = resolveInRoots(l.roots, input.Path)
	if err != nil {
		return "", "", err
	}

	kind, err = kindToConnect(ctx, path, input.Tag)

	return path, kind, err
}

// nameToConnect returns the name for what input says, or an error when a library of that audience or name cannot be.
func nameToConnect(input ConnectInput) (string, error) {
	if input.OwnerID == uuid.Nil() && !input.ConfirmRight {
		return "", ErrSharingUnconfirmed
	}

	return normalizeName(input.Name)
}

// lockLibrary returns the library id with its row locked until the transaction of queries ends, or
// [ErrLibraryNotFound].
func lockLibrary(ctx context.Context, queries *dbq.Queries, id uuid.UUID) (dbq.Library, error) {
	row, err := queries.LockLibraryOfAnyOwner(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return dbq.Library{}, ErrLibraryNotFound
	}

	if err != nil {
		return dbq.Library{}, fmt.Errorf("locking the library: %w", err)
	}

	return row, nil
}

// normalizeName applies the rule of [names.Normalize] to the name of a library.
func normalizeName(name string) (string, error) {
	normalized, err := names.Normalize(name)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidName, err)
	}

	return normalized, nil
}

// libraryOf describes a stored library, without the counts of its files.
func libraryOf(row dbq.Library) Library {
	described := Library{
		ID: row.ID, Name: row.Name, Kind: row.Kind, Tag: row.Tag, Path: row.Path, State: row.State,
		AcceptsFiles: row.AcceptsFiles, LastReadAt: inUTC(row.LastReadAt), SharedAt: inUTC(row.SharedAt),
	}

	if row.OwnerID != nil {
		described.OwnerID = *row.OwnerID
	}

	if row.SharedBy != nil {
		described.SharedBy = *row.SharedBy
	}

	return described
}
