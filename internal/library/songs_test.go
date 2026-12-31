package library_test

import (
	"slices"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

// The tests in this file prove which song a file is of, and how that is called (004/FR-002).

// All files of a folder that is one song have the artist of its first tab that says one, in whatever order they are
// given.
func TestTheFirstTabSaysTheArtistOfAFolder(t *testing.T) {
	t.Parallel()

	ada, bob := uuid.NewV7(), uuid.NewV7()
	choices := map[uuid.UUID]map[string]layout.Choice{
		ada: {"Pack": layout.Song, "Pack/Licks": layout.Single, "Bands": layout.Songs},
		bob: {"Pack": layout.Song},
	}
	files := []library.SongFile{
		{Library: ada, Path: "Pack/c.gp", Person: "Third"},
		{Library: ada, Path: "Pack/b.gp5", Person: "Second"},
		{Library: ada, Path: "Pack/a.gp"},
		{Library: ada, Path: "Pack/0.mp3", Person: "Of a track"},
		{Library: ada, Path: "Pack/Licks/0.gp", Person: "Of another entry"},
		{Library: bob, Path: "Pack/0.gp"},
		{Library: ada, Path: "Bands/The Placeholders/0.gp", Person: "Said"},
		{Library: bob, Path: "Bands/The Placeholders/0.gp"},
		{Library: bob, Path: "Songs/The Placeholders/0.gp", Person: "Said"},
	}
	of := func(artist, title string) layout.SongPlace { return layout.SongPlace{Artist: artist, Title: title} }
	want := []layout.SongPlace{
		of("Second", "Pack"), of("Second", "Pack"), of("Second", "Pack"), of("Second", "Pack"),
		{},
		of("", "Pack"), of("The Placeholders", "0"),
		{},
		of("The Placeholders", "0"),
	}

	if got := library.PlacesOfSongs(files, choices); !slices.Equal(got, want) {
		t.Errorf("places = %+v, want %+v", got, want)
	}

	slices.Reverse(files)
	slices.Reverse(want)

	if got := library.PlacesOfSongs(files, choices); !slices.Equal(got, want) {
		t.Errorf("places in the other order = %+v, want %+v", got, want)
	}
}

// In a folder of songs by artist the folders say what belongs together, and the tabs what it is called.
func TestTheTabNamesItsSong(t *testing.T) {
	t.Parallel()

	const (
		lead  = "Songs/Placeholders/LR/lead.gp"
		solo  = "Songs/Placeholders/LR/solo.gp5"
		drums = "Songs/Placeholders/LR/CD/drums.mp3"
		sheet = "Songs/Placeholders/LR/sheet.pdf"
	)

	ada, bob := uuid.NewV7(), uuid.NewV7()
	of := func(artist, title string) layout.SongPlace { return layout.SongPlace{Artist: artist, Title: title} }
	file := func(path, artist, title string) library.SongFile {
		return library.SongFile{Library: ada, Path: path, Person: artist, Title: title}
	}
	ofBob := func(file library.SongFile) library.SongFile {
		file.Library = bob

		return file
	}
	all := func(place layout.SongPlace) []layout.SongPlace { return []layout.SongPlace{place, place} }

	for what, tc := range map[string]struct {
		files   []library.SongFile
		choices map[string]layout.Choice // in both libraries
		want    []layout.SongPlace
	}{
		"both": {
			files: []library.SongFile{file(lead, "The Placeholders", "Long Road"), file(drums, "", "")},
			want:  all(of("The Placeholders", "Long Road")),
		},
		"only the title": {
			files: []library.SongFile{file(lead, "", "Long Road"), file(drums, "", "")},
			want:  all(of("Placeholders", "Long Road")),
		},
		"only the artist": {
			files: []library.SongFile{file(lead, "The Placeholders", ""), file(drums, "", "")},
			want:  all(of("The Placeholders", "LR")),
		},
		"neither": {
			files: []library.SongFile{file(lead, "", ""), file(drums, "", "")},
			want:  all(of("Placeholders", "LR")),
		},
		"each by another tab": {
			files: []library.SongFile{file(lead, "", "Long Road"), file(solo, "The Placeholders", "")},
			want:  all(of("The Placeholders", "Long Road")),
		},
		"two that agree but for upper and lower case and the form of an accent": {
			files: []library.SongFile{
				file(solo, "the ren\u00e9s", "LONG ROAD"), file(lead, "The Rene\u0301s", "Long Road"),
			},
			want: all(of("The Rene\u0301s", "Long Road")),
		},
		"two that agree on the artist only": {
			files: []library.SongFile{
				file(lead, "The Placeholders", "Long Road"), file(solo, "The Placeholders", "Long Road (Live)"),
			},
			want: all(of("The Placeholders", "LR")),
		},
		"only tabs count": {
			files: []library.SongFile{file(drums, "Of a track", "Take 1"), file(sheet, "An author", "A sheet")},
			want:  all(of("Placeholders", "LR")),
		},
		"a folder in two libraries": {
			files: []library.SongFile{
				file(lead, "The Placeholders", "Long Road"), ofBob(file("songs/placeholders/lr/drums.mp3", "", "")),
			},
			want: all(of("The Placeholders", "Long Road")),
		},
		"a file and the folder beside it": {
			files: []library.SongFile{
				file("Songs/Placeholders/LR.gp", "The Placeholders", "Long Road"), file(drums, "", ""),
			},
			want: all(of("The Placeholders", "Long Road")),
		},
		"files directly in the folder": {
			files: []library.SongFile{file("Songs/x1.gp", "The Placeholders", "Long Road"), file("Songs/x2.gp", "", "")},
			want:  []layout.SongPlace{of("The Placeholders", "Long Road"), of("", "x2")},
		},
		"a folder that was sorted": {
			files: []library.SongFile{
				file("Bands/Placeholders/LR.gp", "The Placeholders", "Long Road"), file(drums, "", ""),
			},
			choices: map[string]layout.Choice{"Bands": layout.Songs},
			want:    all(of("The Placeholders", "Long Road")),
		},
		"one song keeps the name of its folder, and names no other": {
			files: []library.SongFile{
				file(lead, "The Placeholders", "Long Road"), file("Songs/lr/a.gp", "", ""), file("Songs/lr.gp", "", ""),
			},
			choices: map[string]layout.Choice{"Songs/Placeholders/LR": layout.Song},
			want:    []layout.SongPlace{of("The Placeholders", "LR"), of("lr", "a"), of("", "lr")},
		},
		"two folders whose tabs say one name": {
			files: []library.SongFile{
				file(lead, "The Placeholders", "Long Road"), file("Songs/Placeholders/Road.gp", "the placeholders", "Long road"),
			},
			want: []layout.SongPlace{of("Placeholders", "LR"), of("Placeholders", "Road")},
		},
		"a folder that is called as the tab of another one says": {
			files: []library.SongFile{
				file(lead, "The Placeholders", "Long Road"),
				file("Songs/the placeholders/long road/a.gp", "The Examples", "Old Tune"),
			},
			want: []layout.SongPlace{of("Placeholders", "LR"), of("The Examples", "Old Tune")},
		},
		"a file directly in Songs and the folder that is called as its tab says": {
			files: []library.SongFile{
				file("Songs/x1.gp", "The Placeholders", "Long Road"),
				file("Songs/The Placeholders/Long Road/drums.mp3", "", ""),
			},
			want: []layout.SongPlace{of("", "x1"), of("The Placeholders", "Long Road")},
		},
		"two files directly in Songs": {
			files: []library.SongFile{file("Songs/x1.gp", "", "Long Road"), file("Songs/Long Road.mp3", "", "")},
			want:  []layout.SongPlace{of("", "x1"), of("", "Long Road")},
		},
		"a file directly in Songs and a folder whose tabs say the same": {
			files: []library.SongFile{
				file("Songs/x1.gp", "The Placeholders", "Long Road"), file(lead, "The Placeholders", "Long Road"),
			},
			want: []layout.SongPlace{of("", "x1"), of("Placeholders", "LR")},
		},
		"a file directly in Songs and one song that has the name": {
			files: []library.SongFile{
				file("Songs/x1.gp", "The Placeholders", "Long Road"), file("Packs/Long Road/a.gp", "The Placeholders", ""),
			},
			choices: map[string]layout.Choice{"Packs/Long Road": layout.Song},
			want:    []layout.SongPlace{of("", "x1"), of("The Placeholders", "Long Road")},
		},
		"a tab that says only the title of one song without an artist": {
			files:   []library.SongFile{file("Songs/x1.gp", "", "Long Road"), file("Packs/Long Road/1.mp3", "", "")},
			choices: map[string]layout.Choice{"Packs/Long Road": layout.Song},
			want:    []layout.SongPlace{of("", "x1"), of("", "Long Road")},
		},
		"one song that has the name that the tab says": {
			files: []library.SongFile{
				file(lead, "The Placeholders", "Long Road"), file("Packs/Long Road/a.gp", "The Placeholders", ""),
			},
			choices: map[string]layout.Choice{"Packs/Long Road": layout.Song},
			want:    []layout.SongPlace{of("Placeholders", "LR"), of("The Placeholders", "Long Road")},
		},
		"a tab that is sorted otherwise": {
			files:   []library.SongFile{file(lead, "The Placeholders", "Long Road"), file(drums, "", "")},
			choices: map[string]layout.Choice{lead: layout.Single},
			want:    []layout.SongPlace{{}, of("Placeholders", "LR")},
		},
	} {
		choices := map[uuid.UUID]map[string]layout.Choice{ada: tc.choices, bob: tc.choices}
		if got := library.NamesOfSongs(tc.files, choices); !slices.Equal(got, tc.want) {
			t.Errorf("%s: names = %+v, want %+v", what, got, tc.want)
		}
	}
}
