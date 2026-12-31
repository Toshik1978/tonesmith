package layout_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

func TestKindOf(t *testing.T) {
	t.Parallel()

	endings := map[layout.Kind][]string{
		layout.Tab:   {"gp", "gpx", "gp5", "gp4", "gp3", "gtp", "ptb", "tg"},
		layout.Track: {"mp3", "wav", "flac", "ogg", "opus", "m4a", "aac", "wma", "aif", "aiff"},
		layout.Video: {"mp4", "m4v", "mov", "webm", "mkv", "avi", "wmv", "mpg"},
		layout.Document: {
			"pdf", "txt", "doc", "docx", "png", "jpg", "jpeg", "musicxml", "mxl",
		},
		layout.Ebook: {"epub", "mobi", "azw3", "fb2", "djvu"},
		layout.Other: {"iso", "zip", "gp55", ""},
	}

	for kind, list := range endings {
		for _, ending := range list {
			if got := layout.KindOf("Some.folder/A name." + ending); got != kind {
				t.Errorf("KindOf(%q) = %q, want %q", ending, got, kind)
			}
		}
	}

	for path, want := range map[string]layout.Kind{
		"Riff.GP5":      layout.Tab,
		"Riff.pdf.Mp3":  layout.Track,
		"pdf":           layout.Other,
		"Takes.mp3/one": layout.Other,
	} {
		if got := layout.KindOf(path); got != want {
			t.Errorf("KindOf(%q) = %q, want %q", path, got, want)
		}
	}
}

// single is the entry of one file, whose path is its key.
func single(kind layout.Kind, path, title, person string) layout.Entry {
	return layout.Entry{Key: path, Kind: kind, Title: title, Person: person, Files: []string{path}}
}

// The layout and the kinds of entries, 003/FR-012 and 003/FR-011.
func TestFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		paths   []string
		entries []layout.Entry
		waiting []string
	}{
		{name: "nothing"},
		{
			name: "songs by artist and title",
			paths: []string{
				"Songs/The Placeholders/Blue Door.gp",
				"Songs/The Placeholders/Long Road/backing/no guitar.mp3",
				"Songs/The Placeholders/Long Road/lead.gp5",
				"Songs/The Placeholders/Long Road/sheet.pdf",
				"Songs/The Placeholders/Long Road/take.mp4",
				"Songs/Nobody.gp",
			},
			entries: []layout.Entry{
				single(layout.Tab, "Songs/The Placeholders/Blue Door.gp", "Blue Door", "The Placeholders"),
				single(layout.Track, "Songs/The Placeholders/Long Road/backing/no guitar.mp3",
					"Long Road", "The Placeholders"),
				single(layout.Tab, "Songs/The Placeholders/Long Road/lead.gp5", "Long Road", "The Placeholders"),
				single(layout.Document, "Songs/The Placeholders/Long Road/sheet.pdf", "Long Road", "The Placeholders"),
				single(layout.Video, "Songs/The Placeholders/Long Road/take.mp4", "Long Road", "The Placeholders"),
				single(layout.Tab, "Songs/Nobody.gp", "Nobody", ""),
			},
		},
		{
			name: "tracks and exercises at any depth",
			paths: []string{
				"Exercises/Warm-up.gp",
				"Exercises/Week 1/Scales.pdf",
				"Tracks/Blues/Slow/01_Shuffle in A.mp3",
			},
			entries: []layout.Entry{
				single(layout.Tab, "Exercises/Warm-up.gp", "Warm-up", ""),
				single(layout.Document, "Exercises/Week 1/Scales.pdf", "Scales", ""),
				single(layout.Track, "Tracks/Blues/Slow/01_Shuffle in A.mp3", "01_Shuffle in A", ""),
			},
		},
		{
			name: "a book and a course hold everything below them",
			paths: []string{
				"Books/Ann Example - Chords/CD 1/Disc/01.mp3",
				"Books/Ann Example - Chords/CD.iso",
				"Books/Ann Example - Chords/book.epub",
				"Courses/Bob Sample - Rhythm/Week 1/one.mp4",
				"Courses/Bob Sample - Rhythm/notes.txt",
			},
			entries: []layout.Entry{
				{
					Key: "Books/Ann Example - Chords", Kind: layout.Book, Title: "Chords", Person: "Ann Example",
					Files: []string{
						"Books/Ann Example - Chords/CD 1/Disc/01.mp3",
						"Books/Ann Example - Chords/CD.iso",
						"Books/Ann Example - Chords/book.epub",
					},
				},
				{
					Key: "Courses/Bob Sample - Rhythm", Kind: layout.Course, Title: "Rhythm", Person: "Bob Sample",
					Files: []string{
						"Courses/Bob Sample - Rhythm/Week 1/one.mp4",
						"Courses/Bob Sample - Rhythm/notes.txt",
					},
				},
			},
		},
		{
			name:  "a book of one file",
			paths: []string{"Books/Ann Example - Chords.pdf", "Books/Scales.epub"},
			entries: []layout.Entry{
				single(layout.Book, "Books/Ann Example - Chords.pdf", "Chords", "Ann Example"),
				single(layout.Book, "Books/Scales.epub", "Scales", ""),
			},
		},
		{
			name: "odd names",
			paths: []string{
				"Books/Ann Example - Chords - Volume 2.5/a.pdf",
				"Books/Ann Example -/a.pdf",
				"Books/Ann-Example/a.pdf",
				"Books/Анна Пример - Аккорды/a.pdf",
				"Songs/Δείγμα/Μπλε πόρτα.gp",
				"Songs/A - B/C - D.gp",
				"Tracks/.mp3",
			},
			entries: []layout.Entry{
				{
					Key: "Books/Ann Example - Chords - Volume 2.5", Kind: layout.Book,
					Title: "Chords - Volume 2.5", Person: "Ann Example",
					Files: []string{"Books/Ann Example - Chords - Volume 2.5/a.pdf"},
				},
				{
					Key: "Books/Ann Example -", Kind: layout.Book, Title: "Ann Example -",
					Files: []string{"Books/Ann Example -/a.pdf"},
				},
				{
					Key: "Books/Ann-Example", Kind: layout.Book, Title: "Ann-Example",
					Files: []string{"Books/Ann-Example/a.pdf"},
				},
				{
					Key: "Books/Анна Пример - Аккорды", Kind: layout.Book, Title: "Аккорды", Person: "Анна Пример",
					Files: []string{"Books/Анна Пример - Аккорды/a.pdf"},
				},
				single(layout.Tab, "Songs/Δείγμα/Μπλε πόρτα.gp", "Μπλε πόρτα", "Δείγμα"),
				single(layout.Tab, "Songs/A - B/C - D.gp", "C - D", "A - B"),
				single(layout.Track, "Tracks/.mp3", ".mp3", ""),
			},
		},
		{
			name:  "top folders in any case",
			paths: []string{"BOOKS/Chords/a.pdf", "books/Chords/b.pdf", "tracks/One.mp3"},
			entries: []layout.Entry{
				{Key: "BOOKS/Chords", Kind: layout.Book, Title: "Chords", Files: []string{"BOOKS/Chords/a.pdf"}},
				{Key: "books/Chords", Kind: layout.Book, Title: "Chords", Files: []string{"books/Chords/b.pdf"}},
				single(layout.Track, "tracks/One.mp3", "One", ""),
			},
		},
		{
			name: "files that are nothing by themselves neither become entries nor wait",
			paths: []string{
				"Books/Thumbs.db", "Exercises/pack.zip", "Songs/The Placeholders/Long Road/session.xyz",
				"Tracks/a.epub",
			},
		},
		{
			name: "what is outside the layout waits, a folder as one item",
			paths: []string{
				"Books", "Books/Loose.mp3", "Books/Loose.txt", "Courses/Loose.epub", "Courses/Loose.mp4",
				"Courses/Loose.pdf", "Old stuff/a.gp", "Old stuff/Books/b.pdf", "Riff.gp", "Songs of mine/c.gp",
			},
			waiting: []string{
				"Books", "Books/Loose.mp3", "Books/Loose.txt", "Courses/Loose.epub", "Courses/Loose.mp4",
				"Courses/Loose.pdf", "Old stuff", "Riff.gp", "Songs of mine",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := layout.File(test.paths, nil)
			if !reflect.DeepEqual(got.Entries, test.entries) {
				t.Errorf("entries = %+v\nwant %+v", got.Entries, test.entries)
			}

			if !slices.Equal(got.Waiting, test.waiting) {
				t.Errorf("waiting = %q, want %q", got.Waiting, test.waiting)
			}
		})
	}
}

// A folder that follows the layout is filed whole, 003/SC-005.
func TestFileLeavesNothingToSort(t *testing.T) {
	t.Parallel()

	paths := make([]string, 0, 1400)

	for i := range 20 {
		song := fmt.Sprintf("Songs/Artist %d/Song %d", i%5, i)
		book := fmt.Sprintf("Books/Author %d - Book %d", i%7, i)
		course := fmt.Sprintf("Courses/Teacher %d - Course %d", i%3, i)

		paths = append(paths, song+".gp", song+"/tab.gp5", song+"/sheet.pdf", song+"/tracks/slow.mp3",
			book+"/book.pdf", book+"/disc.iso", book+".epub", course+"/notes.pdf",
			fmt.Sprintf("Tracks/Style %d/Track %d.flac", i%4, i), fmt.Sprintf("Exercises/Exercise %d.gp", i))

		for part := range 30 {
			paths = append(paths, fmt.Sprintf("%s/CD %d/%02d.mp3", book, part%2, part),
				fmt.Sprintf("%s/Week %d/%d.mp4", course, part%4, part))
		}
	}

	got := layout.File(paths, nil)
	if len(got.Waiting) != 0 {
		t.Errorf("waiting = %q, want nothing", got.Waiting)
	}

	var filed []string
	for _, entry := range got.Entries {
		filed = append(filed, entry.Files...)
	}

	slices.Sort(filed)
	slices.Sort(paths)

	if !slices.Equal(filed, paths) {
		t.Errorf("%d files are filed, want each of %d once", len(filed), len(paths))
	}

	// For each round: four of the song, two books, a course, a track and an exercise.
	if want := 20 * 9; len(got.Entries) != want {
		t.Errorf("%d entries, want %d", len(got.Entries), want)
	}
}

// What a user decided is stronger than the layout, and of several decisions the nearest one counts, 003/FR-016.
func TestFileByDecisions(t *testing.T) {
	t.Parallel()

	choices := map[string]layout.Choice{
		"Old":                          layout.New,
		"Old/CD":                       layout.Joined,
		"Old/CD/Extra":                 layout.LeftOut,
		"Old/CD/Extra/riff.gp":         layout.Single,
		"Loose.pdf":                    layout.Joined,
		"Books/Ann Example - Chords":   layout.Single,
		"Books/Bob Sample - Tones.pdf": layout.LeftOut,
		"100%":                         layout.LeftOut,
	}

	got := layout.File([]string{
		"Old/book.pdf",
		"Old/Text/notes.txt",
		"Old/CD/01.mp3",
		"Old/CD/Extra/readme.txt",
		"Old/CD/Extra/riff.gp",
		"Older/a.gp",
		"Loose.pdf",
		"Books/Ann Example - Chords/CD/02_Slow.mp3",
		"Books/Ann Example - Chords/book.epub",
		"Books/Ann Example - Chords/disc.iso",
		"Books/Bob Sample - Tones.pdf",
		"Books/Bob Sample - Tones.pdf.txt",
		"100%/a.gp",
		"100 songs/a.gp",
	}, choices)

	want := layout.Filing{
		Entries: []layout.Entry{
			single(layout.Tab, "Old/CD/Extra/riff.gp", "riff", ""),
			single(layout.Track, "Books/Ann Example - Chords/CD/02_Slow.mp3", "02_Slow", ""),
		},
		Placed: map[string][]string{
			"Old": {"Old/book.pdf", "Old/Text/notes.txt"}, "Old/CD": {"Old/CD/01.mp3"}, "Loose.pdf": {"Loose.pdf"},
		},
		LeftOut: []string{"Old/CD/Extra/readme.txt", "Books/Bob Sample - Tones.pdf", "100%/a.gp"},
		Waiting: []string{"Older", "Books/Bob Sample - Tones.pdf.txt", "100 songs"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("filing = %+v\nwant %+v", got, want)
	}

	for file, by := range map[string]string{
		"Old/CD/Extra/riff.gp": "Old/CD/Extra/riff.gp", "Old/CD/Extra/b.gp": "Old/CD/Extra", "Old/a/b/c.gp": "Old",
		"Older/a.gp": "", "a.gp": "",
	} {
		if got := layout.DecidedBy(file, choices); got != by {
			t.Errorf("DecidedBy(%q) = %q, want %q", file, got, by)
		}
	}
}

func TestANewBookIsNamedLikeAFolderOfTheLayout(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		isFile        bool
		title, person string
	}{
		{"Old/Ann Example - Chords 2.5", false, "Chords 2.5", "Ann Example"},
		{"Chords", false, "Chords", ""},
		{"Old/Ann Example - Chords.pdf", true, "Chords", "Ann Example"},
	} {
		want := layout.Entry{Key: tc.name, Kind: layout.Course, Title: tc.title, Person: tc.person}
		if got := layout.Named(layout.Course, tc.name, tc.isFile); !reflect.DeepEqual(got, want) {
			t.Errorf("Named(%q) = %+v, want %+v", tc.name, got, want)
		}
	}
}

// Artist and title come from the names of the place alone, 004/FR-002.
func TestPlaceOfSong(t *testing.T) {
	t.Parallel()

	of := func(artist, title string) layout.SongPlace { return layout.SongPlace{Artist: artist, Title: title} }

	for file, want := range map[string]layout.SongPlace{
		"Songs/The Placeholders/Blue Door.gp":                     of("The Placeholders", "Blue Door"),
		"Songs/The Placeholders/Blue Door/lead.gp5":               of("The Placeholders", "Blue Door"),
		"Songs/The Placeholders/Blue Door/backing/no guitar.mp3":  of("The Placeholders", "Blue Door"),
		"Songs/Mr. Example/Vol. 2/lead.gp":                        of("Mr. Example", "Vol. 2"),
		"Songs/Mr. Example/Vol. 2.gp":                             of("Mr. Example", "Vol. 2"),
		"SONGS/the placeholders/BLUE DOOR.gp":                     of("the placeholders", "BLUE DOOR"),
		"Songs/Nobody.gp":                                         of("", "Nobody"),
		"Songs/The Placeholders/.gp":                              of("The Placeholders", ".gp"),
		"Songs/The Placeholders/Long Road/session.of another.xyz": of("The Placeholders", "Long Road"),
	} {
		if got, ok := layout.PlaceOfSong(file, nil); !ok || got != want {
			t.Errorf("PlaceOfSong(%q) = %+v, %t, want %+v", file, got, ok, want)
		}
	}

	for _, file := range []string{
		"", "Songs", "Riff.gp", "Tracks/One.mp3", "Books/Songs/a.gp", "Songs of mine/c.gp", "Old/Songs/A/b.gp",
	} {
		if got, ok := layout.PlaceOfSong(file, nil); ok {
			t.Errorf("PlaceOfSong(%q) = %+v, want none", file, got)
		}
	}
}

// sortedAsSongs are decisions that make songs, and nearer ones that take files out of them.
func sortedAsSongs() map[string]layout.Choice {
	return map[string]layout.Choice{
		"Tabs/Bands":                             layout.Songs,
		"Tabs/Bands/The Placeholders/Licks":      layout.Single,
		"Tabs/Bands/The Placeholders/Pack":       layout.Song,
		"Tabs/Bands/The Placeholders/Method":     layout.New,
		"Tabs/Bands/The Placeholders/Method/CD":  layout.Joined,
		"Tabs/Bands/The Placeholders/Unfinished": layout.LeftOut,
		"Tabs/Packs/Long Road":                   layout.Song,
		"Songs/The Placeholders/Licks":           layout.Single,
		"Songs/More":                             layout.Songs,
	}
}

// The nearest decision tells which song a file is of, and only without one the layout, 004/FR-002.
func TestPlaceOfSongByDecisions(t *testing.T) {
	t.Parallel()

	of := func(artist, title string) layout.SongPlace { return layout.SongPlace{Artist: artist, Title: title} }

	for file, want := range map[string]layout.SongPlace{
		"Tabs/Bands/The Placeholders/Blue Door.gp":          of("The Placeholders", "Blue Door"),
		"Tabs/Bands/The Placeholders/Long Road/lead.gp":     of("The Placeholders", "Long Road"),
		"Tabs/Bands/The Placeholders/Long Road/CD/lead.mp3": of("The Placeholders", "Long Road"),
		"Tabs/Bands/Old Riff.gp":                            of("", "Old Riff"),
		"Tabs/Bands/The Placeholders/Pack/lead.gp":          of("", "Pack"),
		"Tabs/Packs/Long Road/lead.gp":                      of("", "Long Road"),
		"Tabs/Packs/Long Road/Live/1999/drums.mp3":          of("", "Long Road"),
		"Songs/The Placeholders/Blue Door.gp":               of("The Placeholders", "Blue Door"),
		"Songs/More/The Examples/Blue Door.gp":              of("The Examples", "Blue Door"),
	} {
		if got, ok := layout.PlaceOfSong(file, sortedAsSongs()); !ok || got != want {
			t.Errorf("PlaceOfSong(%q) = %+v, %t, want %+v", file, got, ok, want)
		}

		if !layout.IsOfSong(file, sortedAsSongs()) {
			t.Errorf("%q is of no song", file)
		}
	}

	for _, file := range []string{
		"Songs/The Placeholders/Licks/a.gp", "Tabs/Bands/The Placeholders/Licks/a.gp", "Tabs/Loose.gp",
		"Tabs/Bands too/The Placeholders/a.gp", "Tabs/Bands/The Placeholders/Method/a.gp",
		"Tabs/Bands/The Placeholders/Method/CD/a.mp3", "Tabs/Bands/The Placeholders/Unfinished/a.gp", "Tabs/Bands",
	} {
		if got, ok := layout.PlaceOfSong(file, sortedAsSongs()); ok || layout.IsOfSong(file, sortedAsSongs()) {
			t.Errorf("PlaceOfSong(%q) = %+v, want none", file, got)
		}
	}
}

func TestFolderOfSong(t *testing.T) {
	t.Parallel()

	type folder struct {
		path  string
		isOwn bool
	}

	for file, want := range map[string]folder{
		"Songs/The Placeholders/Blue Door/CD/lead.mp3":  {"Songs/The Placeholders/Blue Door", true},
		"songs/The Placeholders/Blue Door.gp":           {"songs/The Placeholders", false},
		"Songs/Old Riff.gp":                             {"Songs", false},
		"Tabs/Bands/The Placeholders/Long Road/lead.gp": {"Tabs/Bands/The Placeholders/Long Road", true},
		"Tabs/Bands/The Placeholders/Blue Door.gp":      {"Tabs/Bands/The Placeholders", false},
		"Tabs/Bands/The Placeholders/Pack/CD/lead.gp":   {"Tabs/Bands/The Placeholders/Pack", true},
		"Tabs/Packs/Long Road/lead.gp":                  {"Tabs/Packs/Long Road", true},
		"Tabs/Bands/The Placeholders/Licks/a.gp":        {},
		"Tabs/Loose.gp":                                 {},
	} {
		if path, isOwn := layout.FolderOfSong(file, sortedAsSongs()); path != want.path || isOwn != want.isOwn {
			t.Errorf("FolderOfSong(%q) = %q, %t, want %+v", file, path, isOwn, want)
		}
	}
}

func TestFilesOfSongsStandForThemselves(t *testing.T) {
	t.Parallel()

	got := layout.File([]string{
		"Tabs/Bands/The Placeholders/Long Road/lead.gp",
		"Tabs/Bands/The Placeholders/Long Road/book.epub",
		"Tabs/Bands/Old Riff.gp",
		"Tabs/Packs/Long Road/lead.gp",
		"Tabs/Packs/Long Road/CD/drums.mp3",
		"Tabs/Packs/Long Road/book.epub",
		"Tabs/Packs/Long Road/pack.zip",
	}, sortedAsSongs())

	want := layout.Filing{
		Entries: []layout.Entry{
			single(layout.Tab, "Tabs/Bands/The Placeholders/Long Road/lead.gp", "Long Road", "The Placeholders"),
			single(layout.Tab, "Tabs/Bands/Old Riff.gp", "Old Riff", ""),
			single(layout.Tab, "Tabs/Packs/Long Road/lead.gp", "Long Road", ""),
			single(layout.Track, "Tabs/Packs/Long Road/CD/drums.mp3", "Long Road", ""),
		},
		Placed: map[string][]string{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("filing = %+v\nwant %+v", got, want)
	}
}
