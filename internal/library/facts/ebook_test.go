package facts_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Toshik1978/ebook"

	"github.com/Toshik1978/tonesmith/internal/library/facts"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove what is read of e-books and PDFs (003/FR-013), and that they are untrusted: nothing of
// them comes along in an error, and a description is plain text (003/FR-024, 003/FR-027).

func read(t *testing.T, name, content string) (facts.Facts, error) {
	t.Helper()

	//nolint:wrapcheck // the test looks at the error itself
	return facts.NewReaders().Read(t.Context(), name, strings.NewReader(content), int64(len(content)))
}

func TestABookSaysWhatItIs(t *testing.T) {
	t.Parallel()

	book := testutil.Book{
		Title: "Evening  Chords", Authors: []string{"Ann Example", " ", "Bob Sample"}, Description: "Slow songs.",
	}
	fb2 := book
	fb2.Description = "<p>Slow <strong>songs</strong>.</p><p>Fast &amp; loud ones.</p>"

	want := facts.Facts{Title: "Evening Chords", Person: "Ann Example, Bob Sample", Description: "Slow songs."}
	wantFB2, wantPDF := want, want
	wantFB2.Description = "Slow songs.\nFast & loud ones."
	wantPDF.Person = "Ann Example, , Bob Sample" // A PDF has one text for all authors.
	bookOfPDF := book
	bookOfPDF.Authors = []string{"Ann Example", "", "Bob Sample"}

	for name, tc := range map[string]struct {
		content string
		want    facts.Facts
	}{
		"a.epub":   {testutil.EPUB(t, book), want},
		"a.EPUB":   {testutil.EPUB(t, book), want},
		"a.fb2":    {testutil.FB2(fb2), wantFB2},
		"a.pdf":    {testutil.PDF(bookOfPDF), wantPDF},
		"none.pdf": {testutil.PDF(testutil.Book{}), facts.Facts{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got, err := read(t, name, tc.content); err != nil || got != tc.want {
				t.Errorf("Read() = %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

func TestWhichFilesHaveAReader(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{
		"a.gp": true, "a.mp3": true, "a.epub": true, "a.mobi": true, "a.azw3": true, "a.fb2": true, "a.PDF": true,
		"a.djvu": false, "a.gp5": false, "a.txt": false, "a.azw": false, "pdf": false,
	} {
		if got := facts.HasReader(name); got != want {
			t.Errorf("HasReader(%q) = %t, want %t", name, got, want)
		}
	}

	if got, err := read(t, "a.txt", "text"); err != nil || got != (facts.Facts{}) {
		t.Errorf("Read() of a file without a reader = %+v, %v, want nothing", got, err)
	}
}

// Many programs put the name of their file where the title belongs, and whoever made the PDF where the author does.
func TestATitleThatAProgramWroteIsNone(t *testing.T) {
	t.Parallel()

	for title, isSaid := range map[string]bool{
		"Microsoft Word - chords_final": false, "microsoft word - Chords": false, "Untitled": false, "untitled ": false,
		"chords.doc": false, "Chords.DOCX": false, "chords.indd": false, "chords.qxd": false, "chords.pdf": false,
		"chords.tex": false, "chords.rtf": false,
		"Untitled Songs": true, "The Microsoft Word - A History": true, "Chords, vol. 2": true, "Doc": true,
	} {
		got, err := read(t, "a.pdf", testutil.PDF(testutil.Book{
			Title: title, Authors: []string{"somebody"}, Description: "About",
		}))

		want := facts.Facts{Description: "About"}
		if isSaid {
			want.Title, want.Person = title, "somebody"
		}

		if err != nil || got != want {
			t.Errorf("%q: Read() = %+v, %v, want %+v", title, got, err, want)
		}
	}
}

func TestADescriptionIsPlainText(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct{ said, want string }{
		"markup": {
			`<div><h1>About</h1><p class="x">Slow&nbsp;<i>and</i>
				easy</p><ul><li>One</li><li>Two</li></ul>Line<br/>break</div>`,
			"About\nSlow and easy\nOne\nTwo\nLine\nbreak",
		},
		"a script":           {`<p>Good</p><script>alert("bad")</script><style>p{color:red}</style><p>End</p>`, "Good\nEnd"},
		"an empty script":    {`<script/>alert(1)</script><p>End</p>`, "End"},
		"a hidden page":      {`<iframe src="https://example.com"><b>bad</b></iframe><p>End</p>`, "End"},
		"a handler":          {`<img src=x onerror="alert(1)">Good`, "Good"},
		"a comment":          {`Go<!-- <script>bad</script> -->od`, "Good"},
		"an open script":     {`Good<script>alert(1)`, "Good"},
		"entities":           {`Rock &amp; roll &#8212; 5 &lt; 7 &eacute;`, "Rock & roll — 5 < 7 é"},
		"plain text":         {"First line\r\nSecond  line\n\nThird", "First line\nSecond line\nThird"},
		"a plain comparison": {"Fewer than 5 < 7 frets & more", "Fewer than 5 < 7 frets & more"},
		"characters":         {"a\x00b\x1bc\u0081\xffd", "abcd"},
		"nothing":            {"<p> </p>", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := facts.PlainText(tc.said); got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
		})
	}

	long := facts.PlainText("<p>" + strings.Repeat("ä", 2_000_000) + "</p>")
	if long != strings.Repeat("ä", 5000) {
		t.Errorf("a long text has %d bytes, want 5000 characters", len(long))
	}
}

func TestTheCoverOfABook(t *testing.T) {
	t.Parallel()

	for cover, content := range map[string]string{
		"an image": testutil.EPUB(t, testutil.Book{Title: "Chords", Cover: "an image"}),
		"":         testutil.EPUB(t, testutil.Book{Title: "Chords"}),
	} {
		got, err := facts.NewReaders().Cover(
			t.Context(), "a.epub", strings.NewReader(content), int64(len(content)),
		)
		if err != nil || string(got) != cover {
			t.Errorf("Cover() = %q, %v, want %q", got, err, cover)
		}
	}
}

func TestADamagedBookIsUnreadable(t *testing.T) {
	t.Parallel()

	whole := testutil.EPUB(t, testutil.Book{Title: "Paper Lanterns"})

	for name, content := range map[string]string{
		"empty.epub": "", "cut.epub": whole[:len(whole)/2], "other.pdf": "Paper Lanterns", "other.mobi": "Paper Lanterns",
		"other.azw3": "Paper Lanterns", "other.fb2": "Paper Lanterns <",
	} {
		_, err := read(t, name, content)
		if !errors.Is(err, facts.ErrUnreadable) || strings.Contains(err.Error(), "Lanterns") {
			t.Errorf("%s: Read() error = %v, want ErrUnreadable without content", name, err)
		}
	}
}

func TestABookThatCannotBeReadIsNotDamaged(t *testing.T) {
	t.Parallel()

	_, err := facts.NewReaders().Read(t.Context(), "Paper Lanterns.epub", broken{errors.New("lost")}, 1000)
	if err == nil || errors.Is(err, facts.ErrUnreadable) || strings.Contains(err.Error(), "Lanterns") {
		t.Errorf("Read() error = %v, want one of reading without a name", err)
	}
}

// failing returns readers of books that end with err.
func failing(err error) *facts.Readers {
	return facts.ReadersOfBooks(func(context.Context, ebook.Source) (ebook.Metadata, error) {
		return ebook.Metadata{}, err
	})
}

func TestTheKindsOfErrorsOfABook(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		err          error
		isUnreadable bool
	}{
		"malformed":        {ebook.ErrMalformed, true},
		"too large":        {ebook.ErrTooLarge, true},
		"an unknown error": {errors.New("Paper Lanterns"), true},
		"source":           {ebook.ErrSourceIO, false},
	} {
		_, err := failing(tc.err).Read(t.Context(), "a.epub", strings.NewReader(""), 0)
		if err == nil || errors.Is(err, facts.ErrUnreadable) != tc.isUnreadable ||
			strings.Contains(err.Error(), "Lanterns") {
			t.Errorf("%s: error = %v, want unreadable: %t", name, err, tc.isUnreadable)
		}
	}
}

func TestACrashTellsOnlyWhatWasRead(t *testing.T) {
	t.Parallel()

	_, err := failing(&ebook.PanicError{Value: "Paper Lanterns", Format: ebook.FormatEPUB, Op: "metadata"}).
		Read(t.Context(), "a.epub", strings.NewReader(""), 0)

	var crash *facts.CrashError
	if !errors.As(err, &crash) || *crash != (facts.CrashError{Format: "epub", Operation: "metadata"}) ||
		!errors.Is(err, facts.ErrUnreadable) || strings.Contains(err.Error(), "Lanterns") {
		t.Errorf("error = %v, want a crash of epub and metadata that is unreadable", err)
	}
}

func TestABookThatTakesTooLongIsUnreadable(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		slow := facts.ReadersOfBooks(func(ctx context.Context, _ ebook.Source) (ebook.Metadata, error) {
			<-ctx.Done()

			return ebook.Metadata{}, ctx.Err()
		})

		_, err := slow.Read(t.Context(), "a.pdf", strings.NewReader(""), 0)
		if !errors.Is(err, facts.ErrUnreadable) || time.Since(started) != time.Minute {
			t.Errorf("error = %v after %v, want ErrUnreadable after a minute", err, time.Since(started))
		}

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		_, err = slow.Read(ctx, "a.pdf", strings.NewReader(""), 0)
		if err == nil || errors.Is(err, facts.ErrUnreadable) {
			t.Errorf("error = %v after the caller stopped, want one of reading", err)
		}
	})
}

// A crafted file can take gigabytes, so there is never a second one beside it.
func TestOneBookIsReadAtATime(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		reading := 0
		readers := facts.ReadersOfBooks(func(context.Context, ebook.Source) (ebook.Metadata, error) {
			reading++
			if reading > 1 {
				t.Error("two books are read at the same time")
			}

			time.Sleep(time.Second)
			reading--

			return ebook.Metadata{}, nil
		})

		read := func(ctx context.Context, done chan<- error) {
			_, err := readers.Read(ctx, "a.pdf", io.NewSectionReader(strings.NewReader(""), 0, 0), 0)
			done <- err
		}

		started, done, stopped := time.Now(), make(chan error, 3), make(chan error, 1)
		for range 3 {
			go read(t.Context(), done)
		}

		synctest.Wait()

		ctx, stop := context.WithCancel(t.Context())
		go read(ctx, stopped)

		synctest.Wait()
		stop()

		if err := <-stopped; !errors.Is(err, context.Canceled) {
			t.Errorf("error of the caller that stopped waiting = %v, want that it was cancelled", err)
		}

		for range 3 {
			if err := <-done; err != nil {
				t.Errorf("Read: %v", err)
			}
		}

		if took := time.Since(started); took != 3*time.Second {
			t.Errorf("three books took %v, want one after the other", took)
		}
	})
}
