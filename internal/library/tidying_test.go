package library_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// tidier tidies a small folder and decides about it at random, and keeps what it did to tell of it.
type tidier struct {
	*fixture

	id    uuid.UUID
	rand  *rand.Rand
	made  int // files that were made, each of a size of its own
	steps []string
}

func pick(u *tidier, from ...string) string { return from[u.rand.IntN(len(from))] }

func (u *tidier) folder() string {
	return pick(
		u,
		"Books/A",
		"Books/A/CD",
		"Books/B",
		"Courses/C",
		"Tracks",
		"Tracks/New",
		"Songs/Ann",
		"Old",
		"Old/CD",
		"Mine",
	)
}

func (u *tidier) name() string { return pick(u, "1.mp3", "2.mp3", "3.gp", "a.pdf", "b.zip") }

func (u *tidier) isThere(name string) bool {
	_, err := os.Stat(u.file(name))

	return err == nil
}

func (u *tidier) files(t *testing.T) []string {
	t.Helper()

	var files []string

	err := filepath.WalkDir(u.file(""), func(name string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, strings.TrimPrefix(name, u.file("")+"/"))
		}

		return err
	})
	if err != nil {
		t.Fatalf("listing the files: %v", err)
	}

	return files
}

// step does one thing and notes it.
func (u *tidier) step(t *testing.T) {
	t.Helper()

	line := ""

	switch u.rand.IntN(13) {
	case 0, 1, 2:
		line = u.createOrDelete(t)
	case 3, 4, 5, 6, 7:
		line = u.moveAtRandom(t)
	case 8, 9:
		line = u.decideAtRandom(t)
	case 10:
		if made := u.rows(t, `SELECT path FROM placements`); len(made) > 0 {
			decided := pick(u, made...)
			err := u.placements().Undo(t.Context(), u.owner, false, u.id, decided, false)
			line = "undo " + decided + u.refused(t, err)
		}
	case 11:
		line = u.joinPaperBook(t)
	default:
		entries := u.rows(t, `SELECT id::text FROM entries WHERE own_title IS NULL AND paper = false
			AND id NOT IN (SELECT id FROM entries_set_aside)`)
		if len(entries) > 0 {
			entry := pick(u, entries...)
			u.exec(t, `UPDATE entries SET `+pick(u, `own_title = 'Mine'`, `paper = true`)+` WHERE id = $1`, entry)
			line = "correct " + entry
		}
	}

	if line != "" {
		u.steps = append(u.steps, line)
	}
}

func (u *tidier) createOrDelete(t *testing.T) string {
	t.Helper()

	files, name := u.files(t), path.Join(u.folder(), u.name())

	if u.rand.IntN(3) == 0 && len(files) > 3 { // Never empty, which would be out of reach.
		name = pick(u, files...)
		u.remove(t, name)

		return "delete " + name
	}

	if u.isThere(name) {
		return ""
	}

	u.made++
	u.write(t, name, strings.Repeat("x", u.made))

	return "create " + name
}

// moveAtRandom moves a file, also onto another one, which is gone then, or exchanges two, or renames a folder.
func (u *tidier) moveAtRandom(t *testing.T) string {
	t.Helper()

	file := pick(u, u.files(t)...)

	switch u.rand.IntN(5) {
	case 0:
		if other := pick(u, u.files(t)...); other != file {
			u.tidy(t, file, other, other, file)

			return "swap " + file + " and " + other
		}
	case 1:
		from, to := u.folder(), u.folder()
		if u.isThere(from) && !u.isThere(to) && !strings.HasPrefix(to, from+"/") {
			u.tidy(t, from, to)

			return "rename " + from + " to " + to
		}
	default:
		if to := path.Join(u.folder(), u.name()); to != file {
			u.tidy(t, file, to)

			return "move " + file + " to " + to
		}
	}

	return ""
}

func (u *tidier) decideAtRandom(t *testing.T) string {
	t.Helper()

	place := u.folder()
	if u.rand.IntN(3) == 0 {
		place = path.Join(place, u.name())
	}

	decision := library.Decision{Library: u.id, Path: place, Choice: pick(u, library.ChoiceBook, library.ChoiceCourse,
		library.ChoiceEntry, library.ChoiceSingle, library.ChoiceLeftOut, library.ChoiceLeftOut)}

	if decision.Choice == library.ChoiceEntry {
		books := u.rows(t, `SELECT id::text FROM entries WHERE kind IN ('book', 'course')`)
		if len(books) == 0 {
			return ""
		}

		decision.Entry = uuid.MustParse(pick(u, books...))
	}

	_, err := u.placements().Decide(t.Context(), u.owner, false, decision)

	return fmt.Sprintf("decide that %s is %s %v", place, decision.Choice, decision.Entry) + u.refused(t, err)
}

// joinPaperBook joins a folder to a book that was added by hand, of which there are two at most.
func (u *tidier) joinPaperBook(t *testing.T) string {
	t.Helper()

	if len(u.rows(t, byHand)) < 2 {
		_, err := library.NewEntries(store.NewDB(u.pool)).
			AddPaperBook(t.Context(), u.owner, library.PaperBook{Title: "On paper"})
		if err != nil {
			t.Fatalf("AddPaperBook: %v", err)
		}
	}

	place, book := u.folder(), pick(u, u.rows(t, byHand)...)
	_, err := u.placements().Decide(t.Context(), u.owner, false, library.Decision{
		Library: u.id, Path: place, Choice: library.ChoiceEntry, Entry: uuid.MustParse(book),
	})

	return "join " + place + " to the paper book " + book + u.refused(t, err)
}

// refused notes a decision that is refused, and fails for any other error.
func (u *tidier) refused(t *testing.T, err error) string {
	t.Helper()

	switch {
	case err == nil:
		return ""
	case errors.Is(err, library.ErrPlaceNotFound), errors.Is(err, library.ErrCorrectionsLost):
		return " (refused)"
	default:
		t.Fatalf("after %s: %v", strings.Join(u.steps, "\n"), err)

		return ""
	}
}

// holding is a file with the entry that it has, the one that it can go back to, and its path.
type holding struct{ file, entry, former, path string }

func (h holding) has(entry string) bool { return h.entry == entry || h.former == entry }

// left reports whether the file, which is now as in now, left its entry, or would have if that needed no file.
func (h holding) left(now holding) bool {
	return now.entry != h.entry || h.former != "" && now.former == ""
}

func (u *tidier) holdings(t *testing.T) []holding {
	t.Helper()

	lines := u.rows(t, `SELECT concat(id, ' ', entry_id, ' ', former_entry_id, ' ', path) FROM files`)
	held := make([]holding, len(lines))

	for i, line := range lines {
		parts := strings.SplitN(line, " ", 4)
		held[i] = holding{parts[0], parts[1], parts[2], parts[3]}
	}

	return held
}

const (
	correctedEntries = `SELECT id::text FROM entries WHERE own_title IS NOT NULL OR paper`
	byHand           = `SELECT id::text FROM entries WHERE by_hand`
)

// requireSound requires after a reading what always holds, when the files and the corrected entries were these before.
func (u *tidier) requireSound(t *testing.T, before []holding, correctedBefore []string) {
	t.Helper()

	// A file is left out, has the entry of a decision, or remembers an entry as the nearest decision about it says.
	requireNames(t, "files that are not as decided", u.rows(t, `SELECT concat_ws(' ', files.path, choice, left_out)
		FROM files LEFT JOIN LATERAL (
			SELECT choice, entry_id FROM placements
			WHERE files.path = placements.path OR starts_with(files.path, placements.path || '/')
			ORDER BY length(placements.path) DESC LIMIT 1
		) AS decided ON true
		WHERE missing_since IS NULL AND (left_out <> (coalesce(choice, '') = 'left_out')
			OR choice IN ('new', 'entry') AND files.entry_id IS DISTINCT FROM decided.entry_id
			OR choice IS NULL AND former_entry_id IS NOT NULL)`))
	requireNames(t, "entries without a file", u.rows(t, `SELECT title FROM entries WHERE NOT by_hand
		AND NOT EXISTS (SELECT 1 FROM files WHERE entries.id IN (entry_id, former_entry_id))`))

	u.requireNoneLost(t, before, correctedBefore)
}

// requireNoneLost requires that a corrected entry is only gone where a move may cost it: with a file whose name another
// one took, or when its last file remembers a second corrected entry in its place, one that is deleted without files.
func (u *tidier) requireNoneLost(t *testing.T, before []holding, correctedBefore []string) {
	t.Helper()

	lost := without(correctedBefore, u.rows(t, correctedEntries))
	needFiles := without(correctedBefore, u.rows(t, byHand))
	after, taken := make(map[string]holding), make(map[string]bool)

	for _, held := range u.holdings(t) {
		after[held.file], taken[held.path] = held, true
	}

	for _, held := range before {
		current, isKnown := after[held.file]
		if !isKnown && taken[held.path] {
			continue
		}

		// What the last file remembers in place of another entry.
		isSecond := slices.Contains(needFiles, held.entry) && current.has(held.entry) &&
			allLeft(held.entry, before, after)

		for _, entry := range lost {
			if held.has(entry) && !isSecond {
				t.Errorf("the corrected entry %s is lost, of the file %+v, now %+v", entry, held, current)
			}
		}
	}
}

func without(entries, others []string) []string {
	return slices.DeleteFunc(slices.Clone(entries), func(entry string) bool { return slices.Contains(others, entry) })
}

// allLeft reports whether all files that had entry before left it. One that came to it in the same reading does not
// count, as when two files swap places: then the one that leaves forgets its earlier entry, though this one has a file.
func allLeft(entry string, before []holding, after map[string]holding) bool {
	return !slices.ContainsFunc(before, func(held holding) bool {
		current, isKnown := after[held.file]

		return isKnown && held.entry == entry && !held.left(current)
	})
}

// Whatever happens between two readings, the next one succeeds and what it leaves is sound (003/FR-008, 003/FR-009,
// 003/FR-016).
func TestAFolderThatIsTidiedAtRandomStaysSound(t *testing.T) {
	t.Parallel()

	for seed := range uint64(4) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()

			f, id := shelved(t, "Books/A/a.pdf", "Books/A/CD/1.mp3", "Tracks/1.mp3", "Tracks/2.mp3", "Old/1.mp3")
			u := &tidier{fixture: f, id: id, rand: rand.New(rand.NewPCG(seed, 25)), made: 10}

			for range 100 {
				for range 1 + u.rand.IntN(3) {
					u.step(t)
				}

				before, corrected := u.holdings(t), u.rows(t, correctedEntries)
				u.steps = append(u.steps, "read")

				if err := f.readings.Read(t.Context(), id); err != nil {
					t.Errorf("Read: %v", err)
				}

				u.requireSound(t, before, corrected)

				if t.Failed() {
					t.Fatalf("after these steps:\n%s", strings.Join(u.steps, "\n"))
				}
			}
		})
	}
}
