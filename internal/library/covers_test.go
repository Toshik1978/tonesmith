package library_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/library"
	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove which file the cover of a book comes from (003/FR-014), whatever is in the file
// (003/FR-024), for nobody else (003/FR-025), and that no log names it (003/FR-027).

func (f *fixture) covers(reader library.CoverReader) *library.Covers {
	return library.NewCovers(store.NewDB(f.pool), []string{f.root}, reader, f.capture.Logger())
}

// cover returns the ETag and the bytes of the cover of the only entry with this title, for the owner of the fixture.
// Both are empty without a cover.
func (f *fixture) cover(t *testing.T, title string) (etag, image string) {
	t.Helper()

	return f.coverOf(t, f.entryID(t, title))
}

func (f *fixture) coverOf(t *testing.T, id uuid.UUID) (etag, image string) {
	t.Helper()

	covers := f.covers(facts.NewReaders())

	found, err := covers.Find(t.Context(), f.owner, id)
	if err == nil {
		var content []byte

		content, err = covers.Read(t.Context(), found)
		image = string(content)
	}

	if err != nil && !errors.Is(err, library.ErrCoverNotFound) {
		t.Fatalf("reading a cover: %v", err)
	}

	return found.ETag, image
}

func (f *fixture) requireCover(t *testing.T, when, title, want string) {
	t.Helper()

	if _, got := f.cover(t, title); got != want {
		t.Errorf("the cover %s has %d bytes %.40q, want %.40q", when, len(got), got, want)
	}
}

func TestWhichFileHasTheCoverOfABook(t *testing.T) {
	t.Parallel()

	const folder = "Books/Ann Example - Chords/"

	epub := func(cover string) string { return testutil.EPUB(t, testutil.Book{Cover: cover}) }

	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"its e-book": {map[string]string{"b.epub": epub("one"), "a.pdf": testutil.PDF(testutil.Book{})}, "one"},
		"the first of two e-books, also without a title": {
			map[string]string{"b.epub": epub("one"), "a.fb2": testutil.FB2(testutil.Book{Title: "Chords"})}, "one",
		},
		"the first by path":                   {map[string]string{"b.epub": epub("two"), "a.epub": epub("one")}, "one"},
		"an e-book of another kind is passed": {map[string]string{"a.djvu": "scan", "b.epub": epub("one")}, "one"},
		"an e-book without a cover":           {map[string]string{"a.epub": epub(""), "b.epub": epub("two")}, ""},
		"a damaged e-book":                    {map[string]string{"a.epub": "Zebra"}, ""},
		"an image beside a plain e-book":      {map[string]string{"cover.jpg": "image", "1.mp3": "sound"}, ""},
		"an image that is too large":          {map[string]string{"a.epub": epub(strings.Repeat("x", 10<<20+1))}, ""},
		"an image of the largest size": {
			map[string]string{"a.epub": epub(strings.Repeat("x", 10<<20))}, strings.Repeat("x", 10<<20),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, "Ada")
			for file, content := range tc.files {
				f.write(t, folder+file, content)
			}

			f.connectRead(t, "Ada")
			f.requireCover(t, "after the reading", "Chords", tc.want)
		})
	}

	t.Run("no kind but a book", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t, "Ada")
		f.write(t, folder+"a.epub", epub("one"))
		f.connectRead(t, "Ada")
		f.exec(t, `UPDATE entries SET own_kind = 'course'`)
		f.requireCover(t, "of a course", "Chords", "")
	})
}

// askedReader tells which files it is asked about, and has the same cover for each.
type askedReader struct{ asked *[]string }

func (r askedReader) Cover(_ context.Context, name string, _ io.ReaderAt, _ int64) ([]byte, error) {
	*r.asked = append(*r.asked, name)

	return []byte("page"), nil
}

// A PDF is asked for its cover only when the book is read with no other.
func TestThePDFOfABookHasItsCover(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		files, want []string
	}{
		"one PDF":                 {[]string{"a.pdf", "1.mp3"}, []string{evenFolder + "/a.pdf"}},
		"two PDFs":                {[]string{"a.pdf", "b.pdf"}, nil},
		"one it is not read with": {[]string{"a.pdf", "Extra/b.pdf"}, []string{evenFolder + "/a.pdf"}},
		"with a scan":             {[]string{"a.pdf", "a.djvu"}, []string{evenFolder + "/a.pdf"}},
		"with e-books":            {[]string{"a.pdf", "b.mobi", "c.azw3"}, []string{evenFolder + "/c.azw3"}},
	} {
		f := newFixture(t, "Ada")
		for _, file := range tc.files {
			f.put(t, "Ada", evenFolder+"/"+file)
		}

		f.connectRead(t, "Ada")

		var asked []string

		covers := f.covers(askedReader{&asked})
		if found, err := covers.Find(t.Context(), f.owner, f.entryID(t, "Chords")); err == nil {
			if _, err := covers.Read(t.Context(), found); err != nil {
				t.Errorf("%s: Read() error = %v", name, err)
			}
		}

		requireNames(t, "files asked for "+name, asked, tc.want...)
	}
}

func TestTheCoverOfABookOfCalibre(t *testing.T) {
	t.Parallel()

	f, id := calibreOf(t, chords(), scales())
	image := f.path("Ada/Chords/cover.jpg")
	first, _ := f.cover(t, "Chords")

	f.requireCover(t, "without an image", "Chords", "")

	f.write(t, "Chords/cover.jpg", "image")
	f.requireCover(t, "with an image", "Chords", "image")
	f.requireCover(t, "of the other book", "Scales", "")

	second, _ := f.cover(t, "Chords")
	f.write(t, "Chords/cover.jpg", "another image")

	third, _ := f.cover(t, "Chords")
	if again, _ := f.cover(t, "Chords"); first == second || second == third || again != third {
		t.Errorf("the ETags are %q, %q, %q and then %q, want a new one for each change", first, second, third, again)
	}

	f.write(t, "Chords/cover.jpg", strings.Repeat("x", 10<<20+1))
	f.requireCover(t, "with too large an image", "Chords", "")

	// A link leads nowhere, inside the folder too.
	f.write(t, "Secret.jpg", "secret")

	if err := errors.Join(os.Remove(image), os.Symlink("../Secret.jpg", image)); err != nil {
		t.Fatal(err)
	}

	f.requireCover(t, "that is a link", "Chords", "")

	// Shared, it is the cover for everyone; before that for nobody else.
	if err := os.Remove(image); err != nil {
		t.Fatal(err)
	}

	f.write(t, "Chords/cover.jpg", "image")

	other := *f
	other.owner = f.newUser(t)
	entry := f.entryID(t, "Chords")

	if etag, got := other.coverOf(t, entry); etag+got != "" {
		t.Errorf("another user gets the cover %q, %q", etag, got)
	}

	f.share(t, id)
	<-f.enqueued
	f.readAny(t, id)

	if _, got := other.coverOf(t, f.entryID(t, "Chords")); got != "image" {
		t.Errorf("another user gets %q as the cover of a shared book", got)
	}

	if err := os.Rename(f.path("Ada"), f.path("Gone")); err != nil {
		t.Fatal(err)
	}

	f.requireCover(t, "in a folder that is gone", "Chords", "")
}

func TestTheETagOfACoverIsThatOfItsFile(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	write := func(cover string) {
		f.write(t, evenBook, testutil.EPUB(t, testutil.Book{Cover: cover}))
	}

	write("one")

	id := f.connectRead(t, "Ada")
	first, _ := f.cover(t, "Chords")

	f.move(t, evenBook, evenFolder+"/b.epub")
	f.readAny(t, id)

	moved, _ := f.cover(t, "Chords")

	f.move(t, evenFolder+"/b.epub", evenBook)
	write("number two")
	f.readAny(t, id)

	second, _ := f.cover(t, "Chords")

	if first == "" || first != moved || first == second || strings.Contains(first, "epub") {
		t.Errorf("the ETags are %q, %q after a move and %q for another file", first, moved, second)
	}

	if err := os.Remove(f.path("Ada/" + evenBook)); err != nil {
		t.Fatal(err)
	}

	f.requireCover(t, "of a file that has just gone", "Chords", "")
}

// readerThat is a reader of covers that does this.
type readerThat func(ctx context.Context) ([]byte, error)

func (r readerThat) Cover(ctx context.Context, _ string, _ io.ReaderAt, _ int64) ([]byte, error) {
	return r(ctx)
}

func TestACoverThatIsGivenUpOrCrashesTheReader(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "Ada")
	f.put(t, "Ada", evenBook)
	f.connectRead(t, "Ada")
	entry := f.entryID(t, "Chords")

	ctx, cancel := context.WithCancel(t.Context())
	waiting := f.covers(readerThat(func(ctx context.Context) ([]byte, error) {
		cancel()
		<-ctx.Done()

		return nil, ctx.Err()
	}))

	found, err := waiting.Find(ctx, f.owner, entry)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := waiting.Read(ctx, found); !errors.Is(err, context.Canceled) {
		t.Errorf("Read() of a request that was given up = %v, want context.Canceled", err)
	}

	crashing := f.covers(readerThat(func(context.Context) ([]byte, error) {
		return nil, &facts.CrashError{Format: "epub", Operation: "cover"}
	}))
	if _, err := crashing.Read(t.Context(), found); !errors.Is(err, library.ErrCoverNotFound) {
		t.Errorf("Read() with a crash = %v, want ErrCoverNotFound", err)
	}

	if !f.capture.Contains("reader of a book crashed") {
		t.Error("the crash is not logged")
	}

	f.requireNoNamesInTheLog(t)
}
