package songs_test

import (
	"maps"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// Whoever deletes their account takes their songs, links and search sites along, and no file, also none that they added
// in the app.
func TestADeletedAccountTakesTheSongsAndLeavesTheAddedFiles(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	library := f.accepting(t, "Songs/Ann Example/Old Tune/tab.gp")
	song := f.song(t, "Zoe", "Tune")
	f.add(t, song, library, "solo.gp")
	f.addLink(t, song, songs.NewLink{URL: "https://example.com", Kind: "tab"})
	_, err := f.songs.SetSearchSites(t.Context(), f.user, []songs.SearchSite{})
	requireNoError(t, "SetSearchSites", err)

	tables := []string{"songs", "song_entries", "song_links", "search_site_lists"}
	rows := func(table string) (n int) {
		requireNoError(t, table, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n))

		return n
	}

	for _, table := range tables {
		if rows(table) == 0 {
			t.Fatalf("%s is empty before the deletion", table)
		}
	}

	before := f.disk(t)
	if before["Ada/Songs/Zoe/Tune/solo.gp"] != content {
		t.Fatalf("the folder is %v, want the added file in it", before)
	}

	deletion := accounts.NewAccountDeletion(accounts.AccountDeletionConfig{
		DB: store.NewDB(f.pool), Admins: accounts.NewAdmins(nil), Clock: clock.NewFakeClock(madeAt()),
		WithoutReconfirmation: true,
	})
	requireNoError(t, "Delete", deletion.Delete(t.Context(), accounts.DeleteAccountInput{
		UserID: f.user, Confirmation: accounts.DeletionConfirmation,
	}))

	for _, table := range tables {
		if n := rows(table); n != 0 {
			t.Errorf("%s has %d rows afterwards, want none", table, n)
		}
	}

	if after := f.disk(t); !maps.Equal(after, before) {
		t.Errorf("the folder is %v, want it as before: %v", after, before)
	}
}
