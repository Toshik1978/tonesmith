package facts

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
)

const (
	// scoreName is where the archive of Guitar Pro 7 and 8 keeps the song.
	scoreName = "Content/score.gpif"
	// maxScore bounds the bytes of a score that are unpacked and read up to the end of its tracks, and with that the
	// memory a made-up score can take. Real track lists end well below it. The size the archive claims is not
	// trusted.
	maxScore = 4 << 20
	// guitarStrings is how many strings make a track the one whose tuning describes the tab.
	guitarStrings = 6
	// maxStrings is more than any instrument has: a longer tuning is nonsense.
	maxStrings = 20
)

// score is the part of the XML about the song.
type score struct {
	Title  string `xml:"Title"`
	Artist string `xml:"Artist"`
}

// track is the part of the XML about one instrument. Older writers put the properties on the track itself.
type track struct {
	Staff []property `xml:"Staves>Staff>Properties>Property"`
	Own   []property `xml:"Properties>Property"`
}

type property struct {
	Name    string `xml:"name,attr"`
	Pitches string `xml:"Pitches"` // MIDI numbers from the lowest string up
}

// Tab reads title, artist and tuning of a tab of Guitar Pro 7 or 8. A file that is damaged or locked is
// [ErrUnreadable]; an error of r is returned wrapped.
func Tab(r io.ReaderAt, size int64) (Facts, error) {
	return tab(r, size, maxScore)
}

// tab is Tab with the limit of the score given.
func tab(r io.ReaderAt, size, limit int64) (Facts, error) {
	source := &source{r: r}

	found, err := readArchive(source, size, limit)

	switch {
	case source.err != nil:
		return Facts{}, fmt.Errorf("read tab: %w", source.err)
	case err != nil:
		// The error of the parser is dropped on purpose: it can quote the file.
		return Facts{}, ErrUnreadable
	}

	return found, nil
}

// source keeps the failure of the reader, which tells a disk that cannot be read from a file that is damaged.
type source struct {
	r   io.ReaderAt
	err error
}

func (s *source) ReadAt(p []byte, off int64) (int, error) {
	n, err := s.r.ReadAt(p, off)
	// An offset before the start comes from what a damaged file says about itself, and is no failure of the reader.
	if err != nil && off >= 0 && !errors.Is(err, io.EOF) {
		s.err = err

		// The error of a file names it.
		if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
			s.err = pathErr.Err
		}
	}

	return n, err //nolint:wrapcheck // the parsers expect the errors of the reader as they are
}

func readArchive(r io.ReaderAt, size, limit int64) (Facts, error) {
	archive, err := zip.NewReader(r, size)
	if err != nil {
		return Facts{}, fmt.Errorf("open archive: %w", err)
	}

	i := slices.IndexFunc(archive.File, func(f *zip.File) bool { return f.Name == scoreName })
	if i < 0 {
		return Facts{}, ErrUnreadable
	}

	content, err := archive.File[i].Open()
	if err != nil {
		return Facts{}, fmt.Errorf("open score: %w", err)
	}

	defer func() { _ = content.Close() }() // nothing was written

	return readScore(xml.NewDecoder(io.LimitReader(content, limit)))
}

// scoreReader gathers the facts while the XML of a score goes by.
type scoreReader struct {
	xml     *xml.Decoder
	found   Facts
	root    bool
	hasSong bool
	strung  int // strings of the tuning found
}

// readScore goes through the XML one element at a time and stops after the tracks, so that the bars, which are
// nearly all of a score, are neither unpacked nor kept.
func readScore(d *xml.Decoder) (Facts, error) {
	s := scoreReader{xml: d}

	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) && s.root {
			return s.found, nil
		}

		if err != nil {
			return Facts{}, fmt.Errorf("read score: %w", err)
		}

		switch element := token.(type) {
		case xml.EndElement:
			if element.Name.Local == "Tracks" && s.hasSong {
				return s.found, nil
			}
		case xml.StartElement:
			if err := s.element(element); err != nil {
				return Facts{}, fmt.Errorf("read score: %w", err)
			}
		}
	}
}

// element takes in the element that starts, and passes over all that says nothing wanted.
func (s *scoreReader) element(start xml.StartElement) error {
	if !s.root {
		if start.Name.Local != "GPIF" {
			return ErrUnreadable
		}

		s.root = true

		return nil
	}

	switch start.Name.Local {
	case "Score":
		return s.song(start)
	case "Tracks": // its tracks come next
		return nil
	case "Track":
		return s.track(start)
	default:
		return s.xml.Skip() //nolint:wrapcheck // wrapped by the caller
	}
}

func (s *scoreReader) song(start xml.StartElement) error {
	var song score
	if err := s.xml.DecodeElement(&song, &start); err != nil {
		return fmt.Errorf("decode song: %w", err)
	}

	s.found.Title, s.found.Person, s.hasSong = Clean(song.Title), Clean(song.Artist), true

	return nil
}

// track takes the tuning of a track: the first guitar says it, and a tab without one has the tuning of the first
// track that has strings at all.
func (s *scoreReader) track(start xml.StartElement) error {
	var t track
	if err := s.xml.DecodeElement(&t, &start); err != nil {
		return fmt.Errorf("decode track: %w", err)
	}

	tuning, n := t.tuning()
	if s.strung < guitarStrings && (n >= guitarStrings || s.strung == 0 && n > 0) {
		s.found.Tuning, s.strung = tuning, n
	}

	return nil
}

// tuning is the tuning of the track as note names, and its number of strings; none for drums or keys.
func (t track) tuning() (string, int) {
	for _, p := range slices.Concat(t.Staff, t.Own) {
		if p.Name != "Tuning" {
			continue
		}

		if notes := noteNames(p.Pitches); len(notes) > 0 {
			return strings.Join(notes, " "), len(notes)
		}
	}

	return "", 0
}

// noteNames names the MIDI numbers of the strings, or nothing when they are no tuning: not numbers, or all zero.
func noteNames(pitches string) []string {
	names := [...]string{"C", "Db", "D", "Eb", "E", "F", "Gb", "G", "Ab", "A", "Bb", "B"}

	fields := strings.Fields(pitches)
	if len(fields) > maxStrings {
		return nil
	}

	notes := make([]string, 0, len(fields))
	sounds := false

	for _, field := range fields {
		pitch, err := strconv.ParseUint(field, 10, 7) // a MIDI number has seven bits
		if err != nil {
			return nil
		}

		sounds = sounds || pitch > 0

		notes = append(notes, names[pitch%uint64(len(names))])
	}

	if !sounds {
		return nil
	}

	return notes
}
