package library_test

import (
	"slices"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

// 004/FR-002: all files of a folder that is one song have the artist of its first tab that says one, in whatever order
// they are given.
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
