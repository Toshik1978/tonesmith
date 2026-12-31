package follow_test

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/songs/follow"
)

// firstMade is the number of the first song that apply makes. The tests number their own songs from 1.
const firstMade = 100

func id(number int) uuid.UUID {
	var made uuid.UUID

	binary.BigEndian.PutUint64(made[8:], uint64(number))

	return made
}

func number(of uuid.UUID) int { return int(binary.BigEndian.Uint64(of[8:])) }

// named reads "Artist/Title", or "Title" alone.
func named(name string) layout.SongPlace {
	if artist, title, ok := strings.Cut(name, "/"); ok {
		return layout.SongPlace{Artist: artist, Title: title}
	}

	return layout.SongPlace{Title: name}
}

func written(name layout.SongPlace) string {
	if name.Artist == "" {
		return name.Title
	}

	return name.Artist + "/" + name.Title
}

func auto(entry int) follow.Attachment { return follow.Attachment{Entry: id(entry), Automatic: true} }

func byUser(entry int) follow.Attachment { return follow.Attachment{Entry: id(entry)} }

func detached(entry int) follow.Attachment {
	return follow.Attachment{Entry: id(entry), Automatic: true, Detached: true}
}

func noted(entry int, note string) follow.Attachment {
	return follow.Attachment{Entry: id(entry), Automatic: true, Note: note}
}

// placed is a song that shows the names of its place.
func placed(song int, place string, attachments ...follow.Attachment) follow.Song {
	return follow.Song{ID: id(song), Shown: named(place), Place: named(place), Attachments: attachments}
}

// corrected is a song to which the user gave its name; an empty place is none.
func corrected(song int, shown, place string, attachments ...follow.Attachment) follow.Song {
	made := placed(song, place, attachments...)
	made.Shown, made.Corrected = named(shown), true

	return made
}

func linked(song follow.Song) follow.Song {
	song.HasLinks = true

	return song
}

func deleted(song follow.Song) follow.Song {
	song.Deleted = true

	return song
}

// file is a file of an entry, below the folder Songs.
func file(entry int, below string) follow.File {
	path := "Songs/" + below
	place, _ := layout.PlaceOfSong(path, nil)

	return follow.File{Path: path, Entry: id(entry), Place: place}
}

// saying is a file of an entry whose tab says these names, below the folder Songs.
func saying(entry int, below, name string) follow.File {
	made := file(entry, below)
	made.Said = named(name)

	return made
}

// showing is a song that shows the name of its tab.
func showing(song int, shown, place string, attachments ...follow.Attachment) follow.Song {
	made := placed(song, place, attachments...)
	made.Shown = named(shown)

	return made
}

// apply stores changes as the database would, one by one, and fails where that would refuse one.
func apply(t *testing.T, songs []follow.Song, changes follow.Changes) []follow.Song {
	t.Helper()

	songs = slices.Clone(songs)
	next := firstMade

	for i := range songs {
		songs[i].Attachments = slices.Clone(songs[i].Attachments)
		next = max(next, number(songs[i].ID)+1)
	}

	at := func(song uuid.UUID) *follow.Song {
		i := slices.IndexFunc(songs, func(one follow.Song) bool { return one.ID == song })
		if i < 0 {
			t.Fatalf("song %d is not there: %+v", number(song), changes)
		}

		return &songs[i]
	}

	for _, change := range changes.Changed {
		song := at(change.ID)
		song.Shown, song.Place = change.Shown, change.Place
		checkNames(t, songs)
	}

	for _, made := range changes.Made {
		made.ID, made.Attachments = id(next), slices.Clone(made.Attachments)
		songs = append(songs, made)
		next++

		checkNames(t, songs)
	}

	for _, removed := range changes.Removed {
		song := at(removed.Song)
		song.Attachments = slices.DeleteFunc(song.Attachments, func(one follow.Attachment) bool {
			return one.Entry == removed.Attachment.Entry
		})
	}

	for _, added := range changes.Added {
		song := at(added.Song)
		song.Attachments = append(song.Attachments, added.Attachment)
	}

	for _, gone := range changes.Gone {
		at(gone)

		songs = slices.DeleteFunc(songs, func(one follow.Song) bool { return one.ID == gone })
	}

	return songs
}

// checkNames is the unique key and the check of the table of songs.
func checkNames(t *testing.T, songs []follow.Song) {
	t.Helper()

	seen := map[[2]string]bool{}

	for _, song := range songs {
		key := [2]string{layout.NameKey(song.Shown.Artist), layout.NameKey(song.Shown.Title)}
		if seen[key] {
			t.Fatalf("two songs show %q", key)
		}

		seen[key] = true

		if song.Deleted && song.Place.Title == "" {
			t.Fatalf("the deleted song %d has no place", number(song.ID))
		}
	}
}

// told writes a song in one line: its number, what it shows, its place when that is another, and its entries, those of
// the user with "+" and detached ones with "-".
func told(song follow.Song) string {
	var line strings.Builder

	fmt.Fprintf(&line, "%d %s", number(song.ID), written(song.Shown))

	if song.Place != song.Shown {
		line.WriteString(" at [" + written(song.Place) + "]")
	}

	if song.Deleted {
		line.WriteString(" deleted")
	}

	line.WriteString(":")

	entries := slices.SortedFunc(slices.Values(song.Attachments), func(a, b follow.Attachment) int {
		return cmp.Compare(number(a.Entry), number(b.Entry))
	})

	for _, one := range entries {
		sign, note := "", ""

		switch {
		case one.Detached:
			sign = "-"
		case !one.Automatic:
			sign = "+"
		}

		if one.Note != "" {
			note = "(" + one.Note + ")"
		}

		fmt.Fprintf(&line, " %s%d%s", sign, number(one.Entry), note)
	}

	return line.String()
}

func tell(songs []follow.Song) []string {
	lines := make([]string, 0, len(songs))
	for _, song := range songs {
		lines = append(lines, told(song))
	}

	return lines
}

// followed applies what Follow says and checks what holds for every input: the same answer in whatever order the input
// is, and nothing to change afterwards.
func followed(t *testing.T, files []follow.File, songs []follow.Song) []follow.Song {
	t.Helper()

	changes := follow.Follow(files, songs, layout.NameKey)

	turnedFiles, turnedSongs := slices.Clone(files), slices.Clone(songs)
	slices.Reverse(turnedFiles)
	slices.Reverse(turnedSongs)

	for i := range turnedSongs {
		turnedSongs[i].Attachments = slices.Clone(turnedSongs[i].Attachments)
		slices.Reverse(turnedSongs[i].Attachments)
	}

	if turned := follow.Follow(turnedFiles, turnedSongs, layout.NameKey); !reflect.DeepEqual(turned, changes) {
		t.Errorf("in another order: %+v, want %+v", turned, changes)
	}

	after := apply(t, songs, changes)
	if again := follow.Follow(files, after, layout.NameKey); !again.Empty() {
		t.Errorf("a second time: %+v, want nothing, songs are %q", again, tell(after))
	}

	return after
}

type example struct {
	files []follow.File
	songs []follow.Song
	want  []string
}

func check(t *testing.T, examples map[string]example) {
	t.Helper()

	for name, one := range examples {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := tell(followed(t, one.files, one.songs)); !slices.Equal(got, one.want) {
				t.Errorf("songs are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(one.want, "\n"))
			}
		})
	}
}

// 004/FR-002, 004/FR-003.
func TestEachPlaceHasASong(t *testing.T) {
	t.Parallel()

	check(t, map[string]example{
		"nothing": {want: []string{}},
		"new places": {
			files: []follow.File{
				file(1, "Band/Blue Door/lead.gp"), file(2, "Band/Blue Door/track.mp3"),
				file(3, "Band/Long Road.gp"), file(4, "Riff.gp"),
			},
			want: []string{"100 Band/Blue Door: 1 2", "101 Band/Long Road: 3", "102 Riff: 4"},
		},
		"all as it should be": {
			files: []follow.File{file(1, "Band/Blue Door/lead.gp")},
			songs: []follow.Song{placed(1, "Band/Blue Door", auto(1)), corrected(2, "Other/Song", "")},
			want:  []string{"1 Band/Blue Door: 1", "2 Other/Song at []:"},
		},
		"a new file": {
			files: []follow.File{file(1, "Band/Blue Door/lead.gp"), file(2, "Band/Blue Door/track.mp3")},
			songs: []follow.Song{placed(1, "Band/Blue Door", auto(1))},
			want:  []string{"1 Band/Blue Door: 1 2"},
		},
		"spellings, the first by path is shown": {
			files: []follow.File{
				file(1, "band/cafe\u0301.gp"), file(2, "BAND/CAF\u00c9/lead.gp"), file(3, "Band/Caf\u00e9/x.mp3"),
			},
			want: []string{"100 BAND/CAF\u00c9: 1 2 3"},
		},
		"another spelling comes first now": {
			files: []follow.File{file(1, "band/blue door.gp"), file(2, "Band/Blue Door/a.gp")},
			songs: []follow.Song{placed(1, "band/blue door", auto(1))},
			want:  []string{"1 Band/Blue Door: 1 2"},
		},
		"another spelling of a corrected song": {
			files: []follow.File{file(1, "BAND/Blue Door/a.gp")},
			songs: []follow.Song{corrected(1, "Band/The Blue Door", "Band/Blue Door", auto(1))},
			want:  []string{"1 Band/The Blue Door at [BAND/Blue Door]: 1"},
		},
		"the same title without an artist is another song": {
			files: []follow.File{file(1, "Blue Door.gp"), file(2, "Band/Blue Door.gp")},
			songs: []follow.Song{placed(1, "Band/Blue Door", auto(2))},
			want:  []string{"1 Band/Blue Door: 2", "100 Blue Door: 1"},
		},
		"an entry with equal files in two places": {
			files: []follow.File{file(1, "Band/Blue Door/noise.mp3"), file(1, "Band/Long Road/noise.mp3")},
			songs: []follow.Song{placed(1, "Band/Blue Door", auto(1))},
			want:  []string{"1 Band/Blue Door: 1", "100 Band/Long Road: 1"},
		},
		"a song of the user shows the name": {
			files: []follow.File{file(1, "band/blue door/a.gp")},
			songs: []follow.Song{corrected(1, "Band/Blue Door", "", byUser(7))},
			want:  []string{"1 Band/Blue Door at [band/blue door]: 1 +7"},
		},
		"a song with another place shows the name": {
			files: []follow.File{file(1, "Band/Blue Door/a.gp"), file(2, "Band/Old/a.gp")},
			songs: []follow.Song{corrected(1, "Band/Blue Door", "Band/Old", auto(2))},
			want:  []string{"1 Band/Blue Door at [Band/Old]: 1 2"},
		},
		"the song of the place comes before the one that shows it": {
			files: []follow.File{file(1, "Band/Old/a.gp"), file(2, "Band/Old/b.gp")},
			songs: []follow.Song{
				corrected(1, "Band/Old", "", byUser(7)), corrected(2, "Band/Blue Door", "Band/Old", auto(1)),
			},
			want: []string{"1 Band/Old at []: +7", "2 Band/Blue Door at [Band/Old]: 1 2"},
		},
	})
}

func TestASongFollowsItsFolder(t *testing.T) {
	t.Parallel()

	check(t, map[string]example{
		"renamed": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/New/b.gp")},
			songs: []follow.Song{linked(placed(1, "Band/Old", noted(1, "solo"), auto(2)))},
			want:  []string{"1 Band/New: 1(solo) 2"},
		},
		"renamed, with a new file": {
			files: []follow.File{file(1, "Band/New/b.gp"), file(2, "Band/New/a.gp")},
			songs: []follow.Song{placed(1, "Band/Old", auto(1))},
			want:  []string{"1 Band/New: 1 2"},
		},
		"renamed, corrected": {
			files: []follow.File{file(1, "Band/New/a.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", auto(1))},
			want:  []string{"1 Band/Right at [Band/New]: 1"},
		},
		"renamed to what the user corrected it to": {
			files: []follow.File{file(1, "Band/Right/a.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", auto(1))},
			want:  []string{"1 Band/Right: 1"},
		},
		// 004/FR-006: the correction outlives the renaming, with the files of the folder.
		"renamed, corrected to the name of another folder": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/Right/b.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", auto(1), auto(2))},
			want:  []string{"1 Band/Right at [Band/New]: 1 2"},
		},
		"renamed, with a file that was added in the app, corrected to the name of another folder": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/Right/b.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", byUser(1), auto(2))},
			want:  []string{"1 Band/Right at [Band/New]: +1 2"},
		},
		"only the files of its name are left": {
			files: []follow.File{file(1, "Band/Right/a.gp"), file(2, "Band/Right/b.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", detached(1), auto(2))},
			want:  []string{"1 Band/Right: -1 2"},
		},
		"renamed, with what the user detached": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/New/b.gp")},
			songs: []follow.Song{placed(1, "Band/Old", auto(1), detached(2))},
			want:  []string{"1 Band/New: 1 -2"},
		},
		"renamed, with files that were added in the app only": {
			files: []follow.File{file(1, "Band/New/a.gp")},
			songs: []follow.Song{linked(placed(1, "Band/Old", byUser(1), byUser(7)))},
			want:  []string{"1 Band/New: +1 +7"},
		},
		// 004/FR-006: what the user attached from the folder of another song does not hold the song back.
		"renamed, with a file that was added in the app and one of another song": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/Road/b.gp")},
			songs: []follow.Song{placed(1, "Band/Old", byUser(1), byUser(2)), placed(2, "Band/Road", auto(2))},
			want:  []string{"1 Band/New: +1 +2", "2 Band/Road: 2"},
		},
		"renamed, and an entry of it lies in the folder of another song, too": {
			files: []follow.File{file(1, "Band/New/a.mp3"), file(1, "Band/Road/a.mp3"), file(2, "Band/New/b.gp")},
			songs: []follow.Song{linked(placed(1, "Band/Old", auto(1), auto(2))), placed(2, "Band/Road", auto(1))},
			want:  []string{"1 Band/New: 1 2", "2 Band/Road: 1"},
		},
		"renamed, and another one takes the old name": {
			files: []follow.File{file(1, "Band/B/a.gp"), file(2, "Band/C/a.gp")},
			songs: []follow.Song{linked(placed(1, "Band/A", auto(1))), linked(placed(2, "Band/B", auto(2)))},
			want:  []string{"1 Band/B: 1", "2 Band/C: 2"},
		},
		// The first goes to the folder of its detached file, leaves its name to the second, and then takes that of the
		// second.
		"one moves twice, and another one takes its name in between": {
			files: []follow.File{file(5, "Band/A/a.gp"), file(3, "Band/D.gp"), file(6, "Band/C/a.gp")},
			songs: []follow.Song{
				placed(1, "Band/C", detached(3), byUser(5)), placed(2, "Band/A", detached(5), auto(6)),
			},
			want: []string{"1 Band/A: -3 +5", "2 Band/C: -5 6", "100 Band/D: 3"},
		},
		"a deleted one renamed": {
			files: []follow.File{file(1, "Band/New/a.gp")},
			songs: []follow.Song{deleted(placed(1, "Band/Old", auto(1)))},
			want:  []string{"1 Band/New deleted: 1"},
		},
		"two folders swapped": {
			files: []follow.File{file(1, "Band/B/a.gp"), file(2, "Band/A/a.gp")},
			songs: []follow.Song{linked(placed(1, "Band/A", noted(1, "solo"))), placed(2, "Band/B", auto(2))},
			want:  []string{"1 Band/A: 2", "2 Band/B: 1(solo)"},
		},
		"split, one part stays": {
			files: []follow.File{file(1, "Band/A/a.gp"), file(2, "Band/B/a.gp")},
			songs: []follow.Song{placed(1, "Band/A", auto(1), auto(2))},
			want:  []string{"1 Band/A: 1", "100 Band/B: 2"},
		},
		"split into two new ones": {
			files: []follow.File{file(1, "Band/B/a.gp"), file(2, "Band/C/a.gp")},
			songs: []follow.Song{linked(placed(1, "Band/A", auto(1), auto(2)))},
			want:  []string{"1 Band/A:", "100 Band/B: 1", "101 Band/C: 2"},
		},
		"a file of the user stays in the folder": {
			files: []follow.File{file(1, "Band/A/a.gp"), file(2, "Band/B/a.gp")},
			songs: []follow.Song{placed(1, "Band/A", byUser(1), auto(2))},
			want:  []string{"1 Band/A: +1", "100 Band/B: 2"},
		},
		"two become one new one": {
			files: []follow.File{file(1, "Band/C/a.gp"), file(2, "Band/C/b.gp")},
			songs: []follow.Song{placed(1, "Band/A", auto(1)), linked(placed(2, "Band/B", auto(2)))},
			want:  []string{"1 Band/C: 1 2", "2 Band/B:"},
		},
	})
}

// 004/FR-006.
func TestASongWithDetachedEntriesOnlyFollowsItsFolder(t *testing.T) {
	t.Parallel()

	renamed := []follow.File{file(1, "Band/New/a.gp")}

	check(t, map[string]example{
		"deleted": {
			files: renamed,
			songs: []follow.Song{deleted(placed(1, "Band/Old", detached(1)))},
			want:  []string{"1 Band/New deleted: -1"},
		},
		"with links": {
			files: renamed,
			songs: []follow.Song{linked(placed(1, "Band/Old", detached(1)))},
			want:  []string{"1 Band/New: -1"},
		},
		"corrected": {
			files: renamed,
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", detached(1))},
			want:  []string{"1 Band/Right at [Band/New]: -1"},
		},
		"with an entry of another song in its place": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/Road/b.gp")},
			songs: []follow.Song{placed(1, "Band/Old", detached(1), byUser(2)), placed(2, "Band/Road", auto(2))},
			want:  []string{"1 Band/New: -1 +2", "2 Band/Road: 2"},
		},
		"with files of another folder by its name": {
			files: []follow.File{file(1, "Band/Old/a.gp"), file(2, "Band/Right/b.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", detached(1), auto(2))},
			want:  []string{"1 Band/Right at [Band/Old]: -1 2"},
		},
		"with files of another folder by its name, renamed": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/Right/b.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", detached(1), auto(2))},
			want:  []string{"1 Band/Right at [Band/New]: -1 2"},
		},
		"with files of another folder by its name, which the user attached": {
			files: []follow.File{file(1, "Band/Old/a.gp"), file(2, "Band/Right/b.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", detached(1), byUser(2))},
			want:  []string{"1 Band/Right at [Band/Old]: -1 +2"},
		},
		"with files of another folder by its name, which the user attached, renamed": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/Right/b.gp")},
			songs: []follow.Song{corrected(1, "Band/Right", "Band/Old", detached(1), byUser(2))},
			want:  []string{"1 Band/Right at [Band/New]: -1 +2"},
		},
		"one lies in the folder of another song": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/Road/b.gp")},
			songs: []follow.Song{
				linked(placed(1, "Band/Old", detached(1), detached(2))),
				placed(2, "Band/Road", auto(2)),
			},
			want: []string{"1 Band/New: -1 -2", "2 Band/Road: 2"},
		},
		"one is still in the folder": {
			files: []follow.File{file(1, "Band/New/a.gp"), file(2, "Band/Old/b.gp")},
			songs: []follow.Song{linked(placed(1, "Band/Old", detached(1), detached(2)))},
			want:  []string{"1 Band/Old: -1 -2", "100 Band/New: 1"},
		},
		"the song of the folder goes first": {
			files: renamed,
			songs: []follow.Song{linked(placed(1, "Band/Other", detached(1))), placed(2, "Band/Old", auto(1))},
			want:  []string{"1 Band/Other: -1", "2 Band/New: 1"},
		},
	})
}

func TestAnEntryIsWhereItsPlaceIs(t *testing.T) {
	t.Parallel()

	check(t, map[string]example{
		"a file moved to another song": {
			files: []follow.File{file(1, "Band/A/a.gp"), file(2, "Band/B/a.gp"), file(3, "Band/B/b.gp")},
			songs: []follow.Song{placed(1, "Band/A", auto(1), noted(2, "solo")), placed(2, "Band/B", auto(3))},
			want:  []string{"1 Band/A: 1", "2 Band/B: 2(solo) 3"},
		},
		"moved to another song, attached by the user or detached": {
			files: []follow.File{file(1, "Band/A/a.gp"), file(2, "Band/B/a.gp"), file(3, "Band/B/b.gp")},
			songs: []follow.Song{placed(1, "Band/A", auto(1), byUser(2), detached(3)), linked(placed(2, "Band/B"))},
			want:  []string{"1 Band/A: 1 +2 -3", "2 Band/B: 2 3"},
		},
		"a folder merged into that of another song": {
			files: []follow.File{file(1, "Band/B/a.gp"), file(2, "Band/B/b.gp")},
			songs: []follow.Song{placed(1, "Band/A", auto(1)), placed(2, "Band/B", auto(2))},
			want:  []string{"2 Band/B: 1 2"},
		},
		"renamed to a name that another song shows": {
			files: []follow.File{file(1, "Band/Right/a.gp"), file(2, "Band/B/b.gp")},
			songs: []follow.Song{
				linked(placed(1, "Band/A", auto(1))), corrected(2, "Band/Right", "Band/B", auto(2)),
			},
			want: []string{"1 Band/A:", "2 Band/Right at [Band/B]: 1 2"},
		},
		"renamed to a name that a song without its folder shows": {
			files: []follow.File{file(1, "Band/Right/a.gp")},
			songs: []follow.Song{placed(1, "Band/A", auto(1)), corrected(2, "Band/Right", "Band/B")},
			want:  []string{"2 Band/Right: 1"},
		},
		"the user detached it": {
			files: []follow.File{file(1, "Band/A/a.gp"), file(2, "Band/A/b.gp")},
			songs: []follow.Song{placed(1, "Band/A", detached(1), detached(2))},
			want:  []string{"1 Band/A: -1 -2"},
		},
		"the user attached it, and it lies there": {
			files: []follow.File{file(1, "Band/A/a.gp")},
			songs: []follow.Song{placed(1, "Band/A", byUser(1))},
			want:  []string{"1 Band/A: +1"},
		},
		"one of two places of an entry is left": {
			files: []follow.File{file(1, "Band/A/a.gp")},
			songs: []follow.Song{placed(1, "Band/A", auto(1)), linked(placed(2, "Band/B", auto(1)))},
			want:  []string{"1 Band/A: 1", "2 Band/B:"},
		},
		"a deleted song shows the name of a new place": {
			files: []follow.File{file(1, "Band/Right/a.gp"), file(2, "Band/A/b.gp")},
			songs: []follow.Song{deleted(corrected(1, "Band/Right", "Band/A", auto(2)))},
			want:  []string{"1 Band/Right at [Band/A] deleted: 1 2"},
		},
		"a new file in the place of a deleted song": {
			files: []follow.File{file(1, "Band/A/a.gp"), file(2, "Band/A/b.gp")},
			songs: []follow.Song{deleted(placed(1, "Band/A", auto(1)))},
			want:  []string{"1 Band/A deleted: 1 2"},
		},
	})
}

func TestNothingEmptyIsLeft(t *testing.T) {
	t.Parallel()

	check(t, map[string]example{
		"the files are gone": {
			songs: []follow.Song{
				placed(1, "Band/A", auto(1)),
				linked(placed(2, "Band/B", auto(2))),
				corrected(3, "Band/Right", "Band/C", auto(3)),
				placed(4, "Band/D", byUser(4)),
				placed(5, "Band/E", detached(5)),
				corrected(6, "Band/F", ""),
				deleted(placed(7, "Band/G", auto(7))),
				deleted(corrected(8, "Band/Wrong", "Band/H")),
			},
			want: []string{
				"2 Band/B:", "3 Band/Right at [Band/C]:", "4 Band/D: +4", "6 Band/F at []:",
			},
		},
		"only detached entries, which are elsewhere": {
			files: []follow.File{file(1, "Band/B/a.gp"), file(9, "Band/B/b.gp")},
			songs: []follow.Song{
				placed(1, "Band/A", detached(1)),
				placed(2, "Band/B", auto(9)),
				linked(placed(3, "Band/C", detached(1))),
				corrected(4, "Band/Right", "Band/D", detached(1)),
				deleted(placed(5, "Band/E", detached(1))),
			},
			want: []string{
				"2 Band/B: 1 9", "3 Band/C: -1", "4 Band/Right at [Band/D]: -1", "5 Band/E deleted: -1",
			},
		},
		"only detached entries, one of them in the folder": {
			files: []follow.File{file(1, "Band/A/a.gp")},
			songs: []follow.Song{placed(1, "Band/A", detached(1), detached(2))},
			want:  []string{"1 Band/A: -1 -2"},
		},
		"only detached entries, and the folder was renamed": {
			files: []follow.File{file(1, "Band/New/a.gp")},
			songs: []follow.Song{placed(1, "Band/Old", detached(1), detached(2))},
			want:  []string{"1 Band/New: -1 -2"},
		},
		// A missing file keeps its last place, so it is in the input like any other.
		"a missing file": {
			files: []follow.File{file(1, "Band/A/a.gp")},
			songs: []follow.Song{placed(1, "Band/A", auto(1))},
			want:  []string{"1 Band/A: 1"},
		},
	})
}

// A database can find names equal that NameKey does not, such as the two forms of a small sigma. With what that
// database says, there is one song.
func TestNamesAreComparedAsTheCallerSays(t *testing.T) {
	t.Parallel()

	sigma := func(name string) string { return strings.ReplaceAll(layout.NameKey(name), "\u03c2", "\u03c3") }
	files := []follow.File{file(1, "Band/\u039f\u03a3.gp"), file(2, "Band/\u03bf\u03c2.gp")}

	changes := follow.Follow(files, nil, sigma)
	if len(changes.Made) != 1 || len(changes.Made[0].Attachments) != 2 {
		t.Errorf("made %+v, want one song with both", changes.Made)
	}

	if again := follow.Follow(files, apply(t, nil, changes), sigma); !again.Empty() {
		t.Errorf("a second time: %+v, want nothing", again)
	}
}

// The tab says how a song is called, and its place which song it is (004/FR-002).
func TestATabNamesASongAndDoesNotTellWhichItIs(t *testing.T) {
	t.Parallel()

	check(t, map[string]example{
		"a new song": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "The Band/Long Road"), file(2, "Band/LR/b.mp3")},
			want:  []string{"100 The Band/Long Road at [Band/LR]: 1 2"},
		},
		"a song that was there": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "The Band/Long Road")},
			songs: []follow.Song{linked(placed(1, "Band/LR", noted(1, "solo")))},
			want:  []string{"1 The Band/Long Road at [Band/LR]: 1(solo)"},
		},
		"a corrected song": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "The Band/Long Road")},
			songs: []follow.Song{corrected(1, "Band/Mine", "Band/LR", auto(1))},
			want:  []string{"1 Band/Mine at [Band/LR]: 1"},
		},
		"the tab says nothing any more": {
			files: []follow.File{file(1, "Band/LR/a.gp")},
			songs: []follow.Song{showing(1, "The Band/Long Road", "Band/LR", auto(1))},
			want:  []string{"1 Band/LR: 1"},
		},
		"the files are gone": {
			songs: []follow.Song{linked(showing(1, "The Band/Long Road", "Band/LR", auto(1)))},
			want:  []string{"1 Band/LR:"},
		},
		"the folder is renamed": {
			files: []follow.File{saying(1, "Band/New/a.gp", "The Band/Long Road")},
			songs: []follow.Song{showing(1, "The Band/Long Road", "Band/LR", noted(1, "solo"))},
			want:  []string{"1 The Band/Long Road at [Band/New]: 1(solo)"},
		},
		"a song made by hand has the name": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/Long Road")},
			songs: []follow.Song{placed(1, "Band/LR", noted(1, "solo")), corrected(2, "Band/Long Road", "")},
			want:  []string{"1 Band/LR: 1(solo)", "2 Band/Long Road at []:"},
		},
		"a corrected song has the name": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/Long Road"), file(2, "Band/Other/a.gp")},
			songs: []follow.Song{placed(1, "Band/LR", auto(1)), corrected(2, "Band/Long Road", "Band/Other", auto(2))},
			want:  []string{"1 Band/LR: 1", "2 Band/Long Road at [Band/Other]: 2"},
		},
		"a deleted song has the name": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/Long Road"), file(2, "Band/Other/a.gp")},
			songs: []follow.Song{
				placed(1, "Band/LR", auto(1)), deleted(corrected(2, "Band/Long Road", "Band/Other", auto(2))),
			},
			want: []string{"1 Band/LR: 1", "2 Band/Long Road at [Band/Other] deleted: 2"},
		},
		"a deleted song that goes now had the name": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/Long Road")},
			songs: []follow.Song{
				placed(1, "Band/LR", auto(1)), deleted(corrected(2, "Band/Long Road", "Band/Other", auto(2))),
			},
			want: []string{"1 Band/Long Road at [Band/LR]: 1"},
		},
		"a deleted song stays deleted under the new name of its tab": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/New")},
			songs: []follow.Song{deleted(showing(1, "Band/Long Road", "Band/LR", auto(1)))},
			want:  []string{"1 Band/New at [Band/LR] deleted: 1"},
		},
		"a folder that is called so comes": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/Long Road"), file(2, "Band/Long Road/a.gp")},
			songs: []follow.Song{showing(1, "Band/Long Road", "Band/LR", noted(1, "solo"))},
			want:  []string{"1 Band/LR: 1(solo)", "100 Band/Long Road: 2"},
		},
		"and it goes": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/Long Road")},
			songs: []follow.Song{placed(1, "Band/LR", noted(1, "solo")), placed(2, "Band/Long Road", auto(2))},
			want:  []string{"1 Band/Long Road at [Band/LR]: 1(solo)"},
		},
		"it goes, and its song has a link": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/Long Road")},
			songs: []follow.Song{placed(1, "Band/LR", auto(1)), linked(placed(2, "Band/Long Road", auto(2)))},
			want:  []string{"1 Band/LR: 1", "2 Band/Long Road:"},
		},
		"a song goes whose name a new one has": {
			files: []follow.File{saying(1, "Band/LR/a.gp", "Band/Long Road")},
			songs: []follow.Song{placed(1, "Band/Long Road", auto(2))},
			want:  []string{"100 Band/Long Road at [Band/LR]: 1"},
		},
		"two tabs swap their names": {
			files: []follow.File{saying(1, "Band/A/a.gp", "Band/Two"), saying(2, "Band/B/a.gp", "Band/One")},
			songs: []follow.Song{
				showing(1, "Band/One", "Band/A", auto(1)), showing(2, "Band/Two", "Band/B", auto(2)),
			},
			want: []string{"1 Band/Two at [Band/A]: 1", "2 Band/One at [Band/B]: 2"},
		},
		"three in a circle, and one that waits for them": {
			files: []follow.File{
				saying(1, "Band/A/a.gp", "Band/One"), saying(2, "Band/B/a.gp", "Band/Two"),
				saying(3, "Band/C/a.gp", "Band/Three"), saying(4, "Band/D/a.gp", "Band/Four"),
			},
			songs: []follow.Song{
				showing(1, "Band/Four", "Band/A", auto(1)), showing(2, "Band/Three", "Band/B", auto(2)),
				showing(3, "Band/One", "Band/C", auto(3)), showing(4, "Band/Two", "Band/D", auto(4)),
			},
			want: []string{
				"1 Band/One at [Band/A]: 1", "2 Band/Two at [Band/B]: 2", "3 Band/Three at [Band/C]: 3",
				"4 Band/Four at [Band/D]: 4",
			},
		},
		"a tab takes the name that another one gave up": {
			files: []follow.File{saying(1, "Band/A/a.gp", "Band/Two"), saying(2, "Band/B/a.gp", "Band/Three")},
			songs: []follow.Song{
				showing(1, "Band/One", "Band/A", auto(1)), showing(2, "Band/Two", "Band/B", auto(2)),
			},
			want: []string{"1 Band/Two at [Band/A]: 1", "2 Band/Three at [Band/B]: 2"},
		},
	})
}

// player moves files and changes songs at random, as their user could.
type player struct {
	rand  *rand.Rand
	files []follow.File
	songs []follow.Song
}

func (p *player) place() string {
	from := []string{"Band/A", "band/a", "Band/B", "Band/C", "D"}

	return from[p.rand.IntN(len(from))]
}

func moved(from follow.File, below string) follow.File {
	made := file(number(from.Entry), below)
	made.Said = from.Said

	return made
}

func (p *player) moveFiles() {
	switch p.rand.IntN(4) {
	case 0: // a new file, sometimes one that is equal to another
		entry := 1 + p.rand.IntN(8)
		p.files = append(p.files, file(entry, fmt.Sprintf("%s/%d.gp", p.place(), p.rand.IntN(1000))))
	case 1: // a file is moved
		if len(p.files) > 0 {
			i := p.rand.IntN(len(p.files))
			p.files[i] = moved(p.files[i], p.place()+fmt.Sprintf("/%d.gp", p.rand.IntN(1000)))
		}
	case 2: // a folder is renamed
		from, to := "Songs/"+p.place()+"/", p.place()+"/"
		for i := range p.files {
			if below, isIn := strings.CutPrefix(p.files[i].Path, from); isIn {
				p.files[i] = moved(p.files[i], to+below)
			}
		}
	default:
		if len(p.files) > 0 {
			i := p.rand.IntN(len(p.files))
			p.files = slices.Delete(p.files, i, i+1)
		}
	}
}

// changeTab has a tab say other names, or none.
func (p *player) changeTab() {
	if len(p.files) > 0 {
		said := []string{"Band/A", "Band/B", "Band/T", "/T", "Band/", "/"}
		p.files[p.rand.IntN(len(p.files))].Said = named(said[p.rand.IntN(len(said))])
	}
}

// canBeCalled tells whether the user can give a song this name: not when another one shows it or has it from its place.
func (p *player) canBeCalled(song *follow.Song, name string) bool {
	return !slices.ContainsFunc(p.songs, func(one follow.Song) bool {
		return one.ID != song.ID && (strings.EqualFold(written(one.Shown), name) ||
			!one.Corrected && strings.EqualFold(written(one.Place), name))
	})
}

func (p *player) changeSong() {
	if len(p.songs) == 0 {
		return
	}

	song := &p.songs[p.rand.IntN(len(p.songs))]

	switch p.rand.IntN(5) {
	case 0:
		if name := []string{"Band/T", p.place()}[p.rand.IntN(2)]; p.canBeCalled(song, name) {
			song.Shown, song.Corrected = named(name), true
		}
	case 1:
		song.Deleted, song.HasLinks = song.Place.Title != "", false
	case 2:
		song.HasLinks = !song.Deleted
	case 3:
		if len(song.Attachments) > 0 {
			song.Attachments[p.rand.IntN(len(song.Attachments))].Detached = true
		}
	default:
		entry := byUser(1 + p.rand.IntN(8))
		song.Attachments = slices.DeleteFunc(song.Attachments, func(one follow.Attachment) bool {
			return one.Entry == entry.Entry
		})
		song.Attachments = append(song.Attachments, entry)
	}
}

// Whatever the user does, every file is with the song of its place, unless they detached it there. followed checks the
// rest.
func TestAnySequenceOfChanges(t *testing.T) {
	t.Parallel()

	for seed := range uint64(200) {
		p := &player{rand: rand.New(rand.NewPCG(seed, 4))}

		for range 40 {
			for range 1 + p.rand.IntN(3) {
				p.moveFiles()
			}

			if p.rand.IntN(2) == 0 {
				p.changeSong()
			}

			if p.rand.IntN(2) == 0 {
				p.changeTab()
			}

			p.songs = followed(t, p.files, p.songs)
			p.checkFiles(t)
			p.checkChange(t)

			if t.Failed() {
				t.Fatalf("seed %d, files %+v", seed, p.files)
			}
		}
	}
}

// checkChange changes a song while no file moves. No new song comes of that, whatever was detached or deleted; only a
// song with another name can leave files behind that its old name had brought.
func (p *player) checkChange(t *testing.T) {
	t.Helper()

	before := slices.Clone(p.songs)
	p.changeSong()

	renamed := slices.ContainsFunc(p.songs, func(song follow.Song) bool {
		return slices.ContainsFunc(before, func(one follow.Song) bool {
			return one.ID == song.ID && one.Shown != song.Shown
		})
	})

	if made := follow.Follow(p.files, p.songs, layout.NameKey).Made; len(made) > 0 && !renamed {
		t.Errorf("a change of %q made %q", tell(p.songs), tell(made))
	}
}

func (p *player) checkFiles(t *testing.T) {
	t.Helper()

	for _, one := range p.files {
		has := func(name func(follow.Song) layout.SongPlace) bool {
			return slices.ContainsFunc(p.songs, func(song follow.Song) bool {
				holds := func(attached follow.Attachment) bool { return attached.Entry == one.Entry }

				return strings.EqualFold(written(name(song)), written(one.Place)) &&
					slices.ContainsFunc(song.Attachments, holds)
			})
		}

		if !has(func(song follow.Song) layout.SongPlace { return song.Place }) &&
			!has(func(song follow.Song) layout.SongPlace {
				if song.Corrected {
					return song.Shown
				}

				return layout.SongPlace{}
			}) {
			t.Errorf("no song has %s, songs are %q", one.Path, tell(p.songs))
		}
	}
}

// The entries that places bring are those that come again when they are taken off (004/FR-005).
func TestWhatPlacesBringToASong(t *testing.T) {
	t.Parallel()

	files := []follow.File{
		file(1, "Band/Old/a.gp"), file(2, "Band/Old/b.gp"), file(2, "Band/Road/b.gp"), file(3, "Band/Right/c.gp"),
		file(4, "Band/Road/d.gp"),
	}
	songs := []follow.Song{
		corrected(1, "Band/Right", "Band/Old", auto(1), byUser(2), detached(3), byUser(4), byUser(5)),
		placed(2, "Band/Road", auto(2), auto(4)), corrected(3, "Band/None", ""),
	}

	for song, want := range map[int][]uuid.UUID{1: {id(1), id(2), id(3)}, 2: {id(2), id(4)}, 3: nil, 9: nil} {
		if got := follow.Brought(files, songs, layout.NameKey, id(song)); !slices.Equal(got, want) {
			t.Errorf("places bring %v to song %d, want %v", got, song, want)
		}
	}
}

// The place is what the caller says, whatever the path is: that of a folder that is one song changes with what its tab
// says, 004/FR-002.
func TestTheCallerSaysThePlace(t *testing.T) {
	t.Parallel()

	in := func(entry int, path, place string) follow.File {
		return follow.File{Path: path, Entry: id(entry), Place: named(place)}
	}

	check(t, map[string]example{
		"the tab says an artist now": {
			files: []follow.File{in(1, "Pack/a.gp", "Band/Pack"), in(2, "Pack/b.mp3", "Band/Pack")},
			songs: []follow.Song{placed(1, "Pack", auto(1), noted(2, "slow"))},
			want:  []string{"1 Band/Pack: 1 2(slow)"},
		},
		"it says one whose song is there": {
			files: []follow.File{in(1, "Pack/a.gp", "Band/Pack"), file(2, "Band/Pack/b.gp")},
			songs: []follow.Song{placed(1, "Pack", auto(1)), placed(2, "Band/Pack", auto(2))},
			want:  []string{"2 Band/Pack: 1 2"},
		},
		"equal files in two libraries": {
			files: []follow.File{in(1, "Songs/Pack/a.gp", "Pack/a"), in(1, "Songs/Pack/a.gp", "Pack")},
			want:  []string{"100 Pack: 1", "101 Pack/a: 1"},
		},
	})
}
