package facts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/library/facts"
)

// The encodings of a text frame.
const (
	latin1  = 0
	utf16   = 1
	utf16be = 2
	utf8enc = 3
)

func synchsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

func plain(n int) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(n))
}

// tag is an ID3v2 tag of the version and flags around the body, followed by what stands for the sound.
func tag(version, flags byte, body ...[]byte) []byte {
	content := slices.Concat(body...)

	return slices.Concat([]byte{'I', 'D', '3', version, 0, flags}, synchsafe(len(content)), content,
		[]byte("\xff\xfbsound"))
}

func rawFrame(id string, size []byte, flags byte, data []byte) []byte {
	return slices.Concat([]byte(id), size, []byte{0, flags}, data)
}

func frame3(id string, data []byte) []byte { return rawFrame(id, plain(len(data)), 0, data) }

func frame4(id string, data []byte) []byte { return rawFrame(id, synchsafe(len(data)), 0, data) }

func text(encoding byte, value string) []byte { return append([]byte{encoding}, value...) }

// wide is ASCII and Latin-1 text in UTF-16 of the given byte order, without a mark.
func wide(order binary.ByteOrder, value string) string {
	out := make([]byte, 0, 2*len(value))

	for _, r := range value {
		unit := make([]byte, 2)
		order.PutUint16(unit, uint16(r))
		out = append(out, unit...)
	}

	return string(out)
}

func little(value string) string { return "\xff\xfe" + wide(binary.LittleEndian, value) }

func big(value string) string { return "\xfe\xff" + wide(binary.BigEndian, value) }

func TestTrack(t *testing.T) { // 003/FR-013
	t.Parallel()

	both := facts.Facts{Title: "Paper Lanterns", Person: "The Made Up Band"}
	title := text(latin1, "Paper Lanterns")
	artist := text(latin1, "The Made Up Band")
	picture := bytes.Repeat([]byte{0xab}, 300)

	for name, tc := range map[string]struct {
		content []byte
		want    facts.Facts
	}{
		"2.3":     {tag(3, 0, frame3("TIT2", title), frame3("TPE1", artist)), both},
		"2.4":     {tag(4, 0, frame4("TIT2", title), frame4("TPE1", artist)), both},
		"padding": {tag(3, 0, frame3("TIT2", title), frame3("TPE1", artist), make([]byte, 64)), both},
		"Latin-1": {tag(3, 0, frame3("TIT2", text(latin1, "Caf\xe9\x00"))), facts.Facts{Title: "Café"}},
		"UTF-16 little endian": {
			tag(3, 0, frame3("TIT2", text(utf16, little("Café")+"\x00\x00"))), facts.Facts{Title: "Café"},
		},
		"UTF-16 big endian": {tag(3, 0, frame3("TIT2", text(utf16, big("Café")))), facts.Facts{Title: "Café"}},
		"UTF-16 without a mark": {
			tag(3, 0, frame3("TIT2", text(utf16, wide(binary.LittleEndian, "Café")))), facts.Facts{Title: "Café"},
		},
		"UTF-16BE": {
			tag(4, 0, frame4("TIT2", text(utf16be, wide(binary.BigEndian, "Café")))), facts.Facts{Title: "Café"},
		},
		"UTF-8": {tag(4, 0, frame4("TIT2", text(utf8enc, "Фонарь\x00"))), facts.Facts{Title: "Фонарь"}},
		"several values": {
			tag(4, 0, frame4("TPE1", text(utf8enc, "Ann\x00Bo\x00\x00"))), facts.Facts{Person: "Ann, Bo"},
		},
		"several UTF-16 values": {
			tag(4, 0, frame4("TPE1", text(utf16, little("Ann")+"\x00\x00"+little("Bo")+"\x00\x00"))),
			facts.Facts{Person: "Ann, Bo"},
		},
		"2.3 ends at the NUL": {tag(3, 0, frame3("TPE1", text(latin1, "Ann\x00junk"))), facts.Facts{Person: "Ann"}},
		"unknown encoding":    {tag(3, 0, frame3("TIT2", text(9, "Paper"))), facts.Facts{}},
		"long title": {
			tag(3, 0, frame3("TIT2", text(latin1, strings.Repeat("a", 10_000))), frame3("TPE1", artist)),
			facts.Facts{Title: strings.Repeat("a", 500), Person: "The Made Up Band"},
		},
		"extended header 2.3": {
			tag(3, 0x40, plain(6), make([]byte, 6), frame3("TIT2", title), frame3("TPE1", artist)), both,
		},
		"extended header 2.4": {
			tag(4, 0x40, synchsafe(6), []byte{1, 0}, frame4("TIT2", title), frame4("TPE1", artist)), both,
		},
		// The size of a frame of 2.3 counts the bytes before the zeros were put in.
		"unsynchronised tag 2.3": {
			tag(3, 0x80,
				rawFrame("APIC", plain(3), 0, []byte{0xff, 0x00, 0xe0, 0x01}),
				rawFrame("TIT2", plain(7), 0, []byte("\x01\xff\x00\xfeA\x00B\x00"))),
			facts.Facts{Title: "AB"},
		},
		"unsynchronised frame 2.4": {
			tag(4, 0, rawFrame("TIT2", synchsafe(8), 0x02, []byte("\x01\xff\x00\xfeA\x00B\x00"))),
			facts.Facts{Title: "AB"},
		},
		"unsynchronised tag 2.4": {
			tag(4, 0x80, frame4("TIT2", []byte("\x01\xff\x00\xfeA\x00B\x00"))), facts.Facts{Title: "AB"},
		},
		"group and length before the text": {
			tag(4, 0,
				rawFrame("TIT2", synchsafe(8), 0x41, []byte("g\x00\x00\x00\x03\x00AB")),
				rawFrame("TPE1", synchsafe(4), 0x40, []byte("g\x00Bo"))),
			facts.Facts{Title: "AB", Person: "Bo"},
		},
		"group of 2.3": {tag(3, 0, rawFrame("TIT2", plain(4), 0x20, []byte("g\x00AB"))), facts.Facts{Title: "AB"}},
		"compressed and encrypted": {
			tag(3, 0, rawFrame("TIT2", plain(len(title)), 0x80, title),
				rawFrame("TPE1", plain(len(artist)), 0x40, artist)),
			facts.Facts{},
		},
		"compressed and encrypted 2.4": {
			tag(4, 0, rawFrame("TIT2", synchsafe(len(title)), 0x08, title),
				rawFrame("TPE1", synchsafe(len(artist)), 0x04, artist)),
			facts.Facts{},
		},
		"picture before the text": {
			tag(4, 0, frame4("APIC", picture), frame4("TIT2", title), frame4("TPE1", artist)), both,
		},
		"plain sizes in 2.4": {
			tag(4, 0, frame3("APIC", picture), frame3("TIT2", title), frame3("TPE1", artist)), both,
		},
		"plain size of the last frame in 2.4": {
			tag(4, 0, frame3("TIT2", text(latin1, strings.Repeat("a", 200)))),
			facts.Facts{Title: strings.Repeat("a", 200)},
		},
		"no tag":         {[]byte("\xff\xfbsound and no tag"), facts.Facts{}},
		"empty file":     {nil, facts.Facts{}},
		"2.2":            {tag(2, 0, []byte("TT2\x00\x00\x03\x00AB")), facts.Facts{}},
		"tag at the end": {append([]byte("\xff\xfbsound"), "TAGPaper Lanterns"...), facts.Facts{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := facts.Track(sized(tc.content))
			if err != nil {
				t.Fatalf("Track() error = %v", err)
			}

			if got != tc.want {
				t.Errorf("Track() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A damaged tag gives what stands before the damage.
func TestTrackWrongLengths(t *testing.T) {
	t.Parallel()

	title := frame3("TIT2", text(latin1, "Paper"))
	artist := frame3("TPE1", text(latin1, "Nobody"))
	found := facts.Facts{Title: "Paper"}
	whole := tag(3, 0, title, artist)

	// shortened claims a tag that ends inside the artist, whose bytes are still in the file.
	shortened := slices.Clone(whole)
	copy(shortened[6:10], synchsafe(len(title)+len(artist)-1))

	longer := slices.Clone(whole)
	copy(longer[6:10], synchsafe(1<<27))

	for name, tc := range map[string]struct {
		content []byte
		want    facts.Facts
	}{
		"frame past the tag":           {tag(3, 0, title, rawFrame("TPE1", plain(1000), 0, []byte("\x00Nobody"))), found},
		"huge frame":                   {tag(3, 0, title, rawFrame("TPE1", plain(-1), 0, []byte("\x00Nobody"))), found},
		"tag ends in a frame":          {shortened, found},
		"tag past the file":            {longer, facts.Facts{Title: "Paper", Person: "Nobody"}},
		"file ends in a frame":         {whole[:10+len(title)+12], found},
		"file ends in the header":      {whole[:8], facts.Facts{}},
		"no frame where one should be": {tag(3, 0, title, []byte("garbage, not a frame"), artist), found},
		"extended header past the tag": {tag(3, 0x40, plain(1000), title), facts.Facts{}},
		"extended header of no size":   {tag(4, 0x40, synchsafe(0), title), facts.Facts{}},
		"group without its byte":       {tag(3, 0, rawFrame("TIT2", plain(0), 0x20, nil), artist), facts.Facts{Person: "Nobody"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := facts.Track(sized(tc.content))
			if err != nil {
				t.Fatalf("Track() error = %v", err)
			}

			if got != tc.want {
				t.Errorf("Track() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// counting counts what is asked of a file.
type counting struct {
	r            *bytes.Reader
	calls, bytes int
}

func (c *counting) ReadAt(p []byte, off int64) (int, error) {
	c.calls++
	c.bytes += len(p)

	return c.r.ReadAt(p, off) //nolint:wrapcheck // the reader passes errors on as they are
}

func TestTrackReadsLittle(t *testing.T) {
	t.Parallel()

	title := frame3("TIT2", text(latin1, "Paper"))

	for name, content := range map[string][]byte{
		"large picture": tag(3, 0, frame3("APIC", make([]byte, 1<<20)), title),
		"tiny frames":   tag(3, 0, bytes.Repeat(frame3("PRIV", []byte{0}), 100_000), title),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c := &counting{r: bytes.NewReader(content)}
			if _, err := facts.Track(c, int64(len(content))); err != nil {
				t.Fatalf("Track() error = %v", err)
			}

			if c.calls > 3000 || c.bytes > 1<<16 {
				t.Errorf("Track() made %d reads of %d bytes", c.calls, c.bytes)
			}
		})
	}
}

func TestTrackReadFailure(t *testing.T) {
	t.Parallel()

	lost := errors.New("input/output error")

	_, err := facts.Track(broken{lost}, 1000)
	if !errors.Is(err, lost) || errors.Is(err, facts.ErrUnreadable) {
		t.Fatalf("Track() error = %v, want the error of the reader", err)
	}

	if strings.Contains(err.Error(), "Lanterns") {
		t.Errorf("Track() error = %q, which names the file", err)
	}
}
