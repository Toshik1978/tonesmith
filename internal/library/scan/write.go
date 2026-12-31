package scan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

var (
	// ErrNotWritable means that a file cannot be added: there is no right to, the disk is mounted for reading only, or
	// it is full.
	ErrNotWritable = errors.New("folder cannot be written to")

	// ErrNoHardLinks means that the file system knows no hard links, without which a file cannot be added safely.
	ErrNoHardLinks = errors.New("file system has no hard links")

	// ErrNotAFolder means that a link, a file or the like is in the place of a folder that a new file is to go to.
	ErrNotAFolder = errors.New("not a folder")
)

const (
	unfinishedStart = ".tonesmith-"
	unfinishedEnd   = ".part"
	unfinishedFor   = 24 * time.Hour // after it nobody writes to such a file any more
)

// Add stores content as a new file in the folder at place, and returns the path of the file. It never changes or
// replaces what is there.
//
// place is relative to the connected folder, with forward slashes, and names a folder: for a song that is a single
// file, the caller gives the folder that is to hold the files of the song. Of each name on the way the folder that is
// there is used, also when its name differs only as [layout.NameKey] ignores it, and otherwise a new one is made. So
// the caller gives names that [layout.KnownFolderName] or [layout.SafeFolderName] returned. The file gets the name that
// [layout.SafeFileName] makes of name, with the first number that is free.
//
// The file has another name, which a walk ignores, until it is complete. When content fails or ctx ends before that,
// the file and the folders that were made for it are removed again, and the error wraps that of content or ctx. The
// caller limits the length of content, and ends a Read that waits when ctx ends.
//
// Another program can move the folder of the file at any moment, also before Add returns. So the caller looks the file
// up with [Folder.Stat] before it stores the path, and leaves one that is not there to the next reading.
//
// The error is ErrNotWritable, ErrNoHardLinks, ErrNotAFolder, [layout.ErrNoName] or [fs.ErrInvalid] for a place that is
// none, or another one.
func (f *Folder) Add(ctx context.Context, place, name string, content io.Reader) (string, error) {
	if !fs.ValidPath(place) || place == "." {
		return "", fmt.Errorf("place of a new file: %w", fs.ErrInvalid)
	}

	// Before anything is made.
	if _, err := layout.SafeFileName(name, 1); err != nil {
		return "", fmt.Errorf("name of a new file: %w", err)
	}

	way := way{folder: f.root}
	defer way.close()

	err := way.enter(place)
	if err == nil {
		name, err = add(ctx, way.folder, name, content)
	}

	if err != nil {
		return "", errors.Join(refusal(err), way.removeMade())
	}

	return path.Join(way.path, name), nil
}

// TryAdding tells whether files can be added to the top of the folder, by making and naming one, of which nothing
// stays. The error is ErrNotWritable, ErrNoHardLinks or another one.
func (f *Folder) TryAdding() error {
	first, second := unfinishedName(), unfinishedName()

	file, err := f.root.OpenFile(first, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return refusal(fmt.Errorf("make a file: %w", err))
	}

	// Named before it gets its rights: a file system without hard links can refuse those, too.
	err = linkRefusal(f.root.Link(first, second))
	if err == nil {
		err = errors.Join(giveRights(file, f.root), f.root.Remove(second))
	}

	return refusal(errors.Join(err, file.Close(), f.root.Remove(first)))
}

// RemoveUnfinished removes the unfinished files of listing that are older than a day: a service that was stopped left
// them. It is for a folder that accepts files, where nobody but ToneSmith makes files with such names. One that cannot
// be removed does not keep the others.
func (f *Folder) RemoveUnfinished(listing Listing, now time.Time) error {
	var failed []error

	for _, name := range listing.Unfinished {
		file, err := f.Stat(name)
		if err == nil && now.Sub(file.ModTime) > unfinishedFor {
			err = f.root.Remove(name)
		}

		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, fmt.Errorf("remove unfinished file: %w", err))
		}
	}

	return errors.Join(failed...)
}

// way is the way from the connected folder to that of a new file. Each folder on it stays open, so nothing that takes
// the place of one meanwhile, such as a link, leads elsewhere.
type way struct {
	folder *os.Root // the last one entered, at first the connected folder
	path   string   // of folder
	steps  []step
}

// step is a folder that was entered.
type step struct {
	parent, folder *os.Root
	name           string
	info           fs.FileInfo
	isMade         bool // for the new file
}

func (w *way) close() {
	for _, step := range w.steps {
		_ = step.folder.Close() // nothing was written through it that could be lost
	}
}

// enter goes to the folder at place, and makes what is not there.
func (w *way) enter(place string) error {
	for name := range strings.SplitSeq(place, "/") {
		there, err := findFolder(w.folder, name)
		if err != nil {
			return err
		}

		if there != "" {
			err = w.step(there, false)
		} else {
			err = w.makeFolder(name)
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// makeFolder makes the folder called name with the rights of the one that it lies in, and enters it.
func (w *way) makeFolder(name string) error {
	parent, err := w.folder.Stat(".")
	if err != nil {
		return fmt.Errorf("stat folder: %w", err)
	}

	err = w.folder.Mkdir(name, parent.Mode().Perm())
	if errors.Is(err, fs.ErrExist) { // another program was faster
		return w.step(name, false)
	}

	if err != nil {
		return fmt.Errorf("make folder: %w", err)
	}

	err = w.step(name, true)
	if err != nil {
		return err
	}

	// Making it left out what the umask forbids. The group of new files hangs on one of the other bits.
	rights := parent.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	if err = w.folder.Chmod(".", rights); err != nil {
		return fmt.Errorf("give folder its rights: %w", err)
	}

	return nil
}

// step enters the folder called name, but no link to one.
func (w *way) step(name string, isMade bool) error {
	info, err := w.folder.Lstat(name)
	if err != nil {
		return fmt.Errorf("stat folder: %w", err)
	}

	if !info.IsDir() {
		return ErrNotAFolder
	}

	folder, err := w.folder.OpenRoot(name)
	if err != nil {
		return fmt.Errorf("open folder: %w", err)
	}

	w.steps = append(w.steps, step{parent: w.folder, folder: folder, name: name, info: info, isMade: isMade})
	w.folder, w.path = folder, path.Join(w.path, name)

	opened, err := folder.Stat(".")
	if err != nil {
		return fmt.Errorf("stat folder: %w", err)
	}

	if !os.SameFile(info, opened) { // a link took its place in between
		return ErrNotAFolder
	}

	return nil
}

// removeMade removes the folders that were made on the way, as far as they are still in their place and empty.
func (w *way) removeMade() error {
	for i := len(w.steps) - 1; i >= 0 && w.steps[i].isMade; i-- {
		step := w.steps[i]

		if info, err := step.parent.Lstat(step.name); err != nil || !os.SameFile(info, step.info) {
			return nil //nolint:nilerr // it is no longer there
		}

		err := step.parent.Remove(step.name)
		if errors.Is(err, fs.ErrExist) { // it is not empty
			return nil
		}

		if err != nil {
			return fmt.Errorf("remove new folder: %w", err)
		}
	}

	return nil
}

// findFolder returns the name of the folder in parent that name means, or nothing when it is not there. The one with
// exactly this name goes first.
func findFolder(parent *os.Root, name string) (string, error) {
	entries, err := fs.ReadDir(parent.FS(), ".")
	if err != nil {
		return "", fmt.Errorf("list folder: %w", err)
	}

	found, isTaken, key := "", false, layout.NameKey(name)

	for _, entry := range entries {
		switch {
		case layout.NameKey(entry.Name()) != key:
		case !entry.IsDir():
			isTaken = true
		case found == "" || entry.Name() == name:
			found = entry.Name()
		}
	}

	if found == "" && isTaken {
		return "", ErrNotAFolder
	}

	return found, nil
}

// add stores content in folder under the first free name that name gives, which it returns.
func add(ctx context.Context, folder *os.Root, name string, content io.Reader) (string, error) {
	unfinished := unfinishedName()

	file, err := folder.OpenFile(unfinished, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("make a file: %w", err)
	}

	err = errors.Join(fill(ctx, file, folder, content), file.Close())
	if err == nil {
		name, err = giveName(ctx, folder, unfinished, name)
	}

	removeErr := folder.Remove(unfinished)
	if err != nil {
		return "", errors.Join(err, removeErr)
	}

	// The file is there and complete, so it is added, even if its first name could not be removed. A later reading does
	// that.
	return name, nil
}

// fill writes content into file, to the disk, and gives file the rights that it has in folder.
func fill(ctx context.Context, file *os.File, folder *os.Root, content io.Reader) error {
	_, err := io.Copy(file, readerFunc(func(into []byte) (int, error) {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}

		return content.Read(into)
	}))
	if err != nil {
		return fmt.Errorf("write file: %w", err)
	}

	if err = file.Sync(); err != nil {
		return fmt.Errorf("write file to the disk: %w", err)
	}

	return giveRights(file, folder)
}

// giveRights gives file the rights of folder, without that to execute. So who may change the folder may change the
// file.
func giveRights(file *os.File, folder *os.Root) error {
	info, err := folder.Stat(".")
	if err != nil {
		return fmt.Errorf("stat folder: %w", err)
	}

	if err = file.Chmod(info.Mode().Perm() &^ 0o111); err != nil {
		return fmt.Errorf("give file its rights: %w", err)
	}

	return nil
}

// giveName gives the unfinished file in folder the first free name that name gives, and returns that. A link and not a
// new name for the file, because that would replace a file which another program makes at this moment.
func giveName(ctx context.Context, folder *os.Root, unfinished, name string) (string, error) {
	for number := 1; ; number++ {
		if ctx.Err() != nil {
			return "", fmt.Errorf("name file: %w", ctx.Err())
		}

		free, err := layout.SafeFileName(name, number)
		if err != nil {
			return "", fmt.Errorf("name file: %w", err)
		}

		err = folder.Link(unfinished, free)
		if err == nil {
			return free, nil
		}

		if !errors.Is(err, fs.ErrExist) {
			return "", linkRefusal(err)
		}
	}
}

// unfinishedName is a new name for a file that is not complete. A walk ignores it, as it begins with a dot.
func unfinishedName() string { return unfinishedStart + uuid.New().String() + unfinishedEnd }

// isUnfinished tells whether name is one that unfinishedName gives.
func isUnfinished(name string) bool {
	id := strings.TrimSuffix(strings.TrimPrefix(name, unfinishedStart), unfinishedEnd)
	parsed, err := uuid.Parse(id)

	return err == nil && name == unfinishedStart+parsed.String()+unfinishedEnd
}

// linkRefusal makes err, with which a link failed, ErrNoHardLinks if it says that. The file to link was just made in
// the same folder, so a link that is not permitted is one that the file system does not know.
func linkRefusal(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.EPERM), errors.Is(err, errors.ErrUnsupported):
		return fmt.Errorf("%w: %w", ErrNoHardLinks, err)
	default:
		return fmt.Errorf("name file: %w", err)
	}
}

// refusal makes err ErrNotWritable if it says that.
func refusal(err error) error {
	if errors.Is(err, ErrNoHardLinks) {
		return err
	}

	for _, cause := range []error{fs.ErrPermission, syscall.EROFS, syscall.ENOSPC, syscall.EDQUOT} {
		if errors.Is(err, cause) {
			return fmt.Errorf("%w: %w", ErrNotWritable, err)
		}
	}

	return err
}

// readerFunc is a function that is an [io.Reader].
type readerFunc func(into []byte) (int, error)

func (r readerFunc) Read(into []byte) (int, error) { return r(into) }
