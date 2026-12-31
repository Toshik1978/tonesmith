package facts_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/library/facts"
)

const (
	scoreName = "Content/score.gpif"
	standard  = "40 45 50 55 59 64"
)

// archive makes a ZIP in memory with one file in it.
func archive(t *testing.T, name, content string) []byte {
	t.Helper()

	var buf bytes.Buffer

	w := zip.NewWriter(&buf)

	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := io.WriteString(f, content); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

// score is a score of Guitar Pro with the given inner XML of its root.
func score(inner string) string {
	return `<?xml version="1.0" encoding="utf-8"?><GPIF><GPVersion>8</GPVersion>` + inner + `</GPIF>`
}

func header(title, artist string) string {
	return "<Score><Title><![CDATA[" + title + "]]></Title><SubTitle/><Artist><![CDATA[" + artist + "]]></Artist></Score>"
}

func tracks(track ...string) string {
	return `<MasterTrack><Tracks>0</Tracks></MasterTrack><Tracks>` + strings.Join(track, "") + `</Tracks>`
}

func tuningProperty(pitches string) string {
	return `<Properties><Property name="CapoFret"><Fret>0</Fret></Property>` +
		`<Property name="Tuning"><Pitches>` + pitches + `</Pitches></Property></Properties>`
}

// staffTrack is a track as Guitar Pro 7 and 8 write it.
func staffTrack(pitches string) string {
	return `<Track id="0"><Name>Guitar</Name><Staves><Staff>` + tuningProperty(pitches) + `</Staff></Staves></Track>`
}

// sized is a file in memory with its size, as Tab takes it.
func sized(content []byte) (io.ReaderAt, int64) {
	return bytes.NewReader(content), int64(len(content))
}

func TestTab(t *testing.T) { // 003/FR-013
	t.Parallel()

	long := strings.Repeat("é", 600)

	for name, tc := range map[string]struct {
		inner string
		want  facts.Facts
	}{
		"title, artist and tuning": {
			header("Paper Lanterns", "The Made Up Band") + tracks(staffTrack(standard)),
			facts.Facts{Title: "Paper Lanterns", Person: "The Made Up Band", Tuning: "E A D G B E"},
		},
		"plain text and white space": {
			"<Score><Title>\n  Paper \t\n Lanterns </Title><Artist>Ann &amp; Bo</Artist></Score>",
			facts.Facts{Title: "Paper Lanterns", Person: "Ann & Bo"},
		},
		"nothing said":     {header("", "  ") + tracks(), facts.Facts{}},
		"empty score":      {"", facts.Facts{}},
		"long names":       {header(long, long), facts.Facts{Title: long[:1000], Person: long[:1000]}},
		"dropped D":        {tracks(staffTrack("38 45 50 55 59 64")), facts.Facts{Tuning: "D A D G B E"}},
		"flats":            {tracks(staffTrack("39 44 49 54 58 63")), facts.Facts{Tuning: "Eb Ab Db Gb Bb Eb"}},
		"older writer":     {tracks(`<Track>` + tuningProperty(standard) + `</Track>`), facts.Facts{Tuning: "E A D G B E"}},
		"bass alone":       {tracks(staffTrack("28 33 38 43")), facts.Facts{Tuning: "E A D G"}},
		"guitar over bass": {tracks(staffTrack("28 33 38 43"), staffTrack(standard)), facts.Facts{Tuning: "E A D G B E"}},
		"first guitar":     {tracks(staffTrack("38 45 50 55 59 64"), staffTrack(standard)), facts.Facts{Tuning: "D A D G B E"}},
		"no strings":       {tracks(staffTrack("0 0 0 0 0 0"), staffTrack("28 33 38 43")), facts.Facts{Tuning: "E A D G"}},
		"not numbers":      {tracks(staffTrack("40 x 50"), staffTrack("40 45 500")), facts.Facts{}},
		"too many strings": {tracks(staffTrack(strings.Repeat("40 ", 100))), facts.Facts{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := facts.Tab(sized(archive(t, scoreName, score(tc.inner))))
			if err != nil {
				t.Fatalf("Tab() error = %v", err)
			}

			if got != tc.want {
				t.Errorf("Tab() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTabUnreadable(t *testing.T) {
	t.Parallel()

	whole := archive(t, scoreName, score(header("Paper Lanterns", "Nobody")))

	for name, content := range map[string][]byte{
		"empty":            nil,
		"not a ZIP":        []byte("Paper Lanterns, a song"),
		"cut ZIP":          whole[:len(whole)/2],
		"no score":         archive(t, "Content/other.xml", score("")),
		"locked score":     archive(t, scoreName, "\x8a\x01\x00\xfe\x13secret"),
		"text as score":    archive(t, scoreName, "Paper Lanterns"),
		"other root":       archive(t, scoreName, "<html><Score/></html>"),
		"cut XML":          archive(t, scoreName, "<GPIF><Score><Title>Paper"),
		"other characters": archive(t, scoreName, score(header("Paper\x00Lanterns", "\xff"))),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := facts.Tab(sized(content))
			if !errors.Is(err, facts.ErrUnreadable) {
				t.Fatalf("Tab() error = %v, want ErrUnreadable", err)
			}

			if got != (facts.Facts{}) {
				t.Errorf("Tab() = %+v, want nothing", got)
			}

			if err.Error() != facts.ErrUnreadable.Error() {
				t.Errorf("Tab() error text = %q, which says more than that it is unreadable", err)
			}
		})
	}
}

// A tab that lost bytes before the directory of its archive sends the reader to before its start. That is damage of the
// file, not a disk that cannot be read, from memory as from the disk.
func TestTabThatLostBytesIsUnreadable(t *testing.T) {
	t.Parallel()

	whole := archive(t, scoreName, score(header("Paper Lanterns", "Nobody")+tracks(staffTrack(standard))))
	middle := len(whole) / 3

	for name, content := range map[string][]byte{
		"its first bytes":     whole[20:],
		"bytes in the middle": slices.Concat(whole[:middle], whole[middle+20:]),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			onDisk := filepath.Join(t.TempDir(), "tab.gp")
			if err := os.WriteFile(onDisk, content, 0o600); err != nil {
				t.Fatal(err)
			}

			file, err := os.Open(onDisk)
			if err != nil {
				t.Fatal(err)
			}

			defer func() { _ = file.Close() }() // nothing was written

			for from, r := range map[string]io.ReaderAt{"memory": bytes.NewReader(content), "the disk": file} {
				got, err := facts.Tab(r, int64(len(content)))
				if !errors.Is(err, facts.ErrUnreadable) || got != (facts.Facts{}) {
					t.Errorf("Tab() from %s = %+v, %v, want ErrUnreadable", from, got, err)
				}
			}
		})
	}
}

func TestTabTooLargeScore(t *testing.T) {
	t.Parallel()

	content := archive(t, scoreName, score("<!--"+strings.Repeat(" ", 4096)+"-->"+header("Paper Lanterns", "")))
	r := bytes.NewReader(content)

	if _, err := facts.TabLimited(r, r.Size(), 1024); !errors.Is(err, facts.ErrUnreadable) {
		t.Errorf("error over the limit = %v, want ErrUnreadable", err)
	}

	if _, err := facts.TabLimited(r, r.Size(), 8192); err != nil {
		t.Errorf("error below the limit = %v", err)
	}
}

// The bars are nearly all of a score and say nothing wanted, so what lies after the tracks does not count.
func TestTabStopsAfterTracks(t *testing.T) {
	t.Parallel()

	bars := "<Bars>" + strings.Repeat("<Bar/>", 1000) + "</Bars>"
	content := archive(t, scoreName, score(header("Paper Lanterns", "")+tracks(staffTrack(standard))+bars))
	r := bytes.NewReader(content)

	got, err := facts.TabLimited(r, r.Size(), 1024)
	if err != nil {
		t.Fatalf("TabLimited() error = %v", err)
	}

	if want := (facts.Facts{Title: "Paper Lanterns", Tuning: "E A D G B E"}); got != want {
		t.Errorf("TabLimited() = %+v, want %+v", got, want)
	}
}

// broken fails every read the way a file on a lost disk does.
type broken struct{ err error }

func (b broken) ReadAt([]byte, int64) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: "/made-up/Paper Lanterns.gp", Err: b.err}
}

func TestTabReadFailure(t *testing.T) {
	t.Parallel()

	lost := errors.New("input/output error")

	_, err := facts.Tab(broken{lost}, 1000)
	if !errors.Is(err, lost) || errors.Is(err, facts.ErrUnreadable) {
		t.Fatalf("Tab() error = %v, want the error of the reader", err)
	}

	if strings.Contains(err.Error(), "Lanterns") {
		t.Errorf("Tab() error = %q, which names the file", err)
	}
}
