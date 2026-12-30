package facts

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
)

const (
	// headerSize is the size of the header of a tag and, by chance, of a frame.
	headerSize = 10
	// maxFrames bounds the reads that a tag made of tiny frames can cause; real tags have some dozens.
	maxFrames = 1000
	// maxText is what is read of a text frame, more than a name of [maxName] characters needs.
	maxText = 4096

	// Flags of the tag.
	tagUnsynchronised = 0x80
	tagExtended       = 0x40

	// Flags of a frame of 2.3.
	v3Packed  = 0x80 | 0x40 // compressed or encrypted
	v3Grouped = 0x20

	// Flags of a frame of 2.4.
	v4Grouped        = 0x40
	v4Packed         = 0x08 | 0x04 // compressed or encrypted
	v4Unsynchronised = 0x02
	v4Length         = 0x01
)

// Track reads title and artist from the ID3v2.3 or 2.4 tag at the start of an audio file. A file without such a tag
// says nothing, and a damaged tag says what stands before the damage; the only error is one of r, returned wrapped.
func Track(r io.ReaderAt, size int64) (Facts, error) {
	source := &source{r: r}

	found := readTag(source, size)
	if source.err != nil {
		return Facts{}, fmt.Errorf("read track: %w", source.err)
	}

	return found, nil
}

// id3 is the tag that is being read. Damage and failures of the reader end the reading alike; [source] keeps the
// latter.
type id3 struct {
	body    io.Reader // what follows the header of the tag
	left    int64     // bytes of the tag not yet passed
	version byte
	flags   byte
}

func readTag(r io.ReaderAt, size int64) Facts {
	var header [headerSize]byte
	if _, err := io.ReadFull(io.NewSectionReader(r, 0, size), header[:]); err != nil {
		return Facts{}
	}

	t := id3{version: header[3], flags: header[5]}
	if string(header[:3]) != "ID3" || t.version != 3 && t.version != 4 {
		return Facts{}
	}

	t.left = min(synchsafeSize(header[6:]), size-headerSize)
	section := io.NewSectionReader(r, headerSize, t.left)
	t.body = section

	// In 2.3 the whole tag is unsynchronised and the sizes count the bytes without the zeros; in 2.4 each frame is,
	// and its size counts them.
	if t.version == 3 && t.flags&tagUnsynchronised != 0 {
		t.body = &resync{r: bufio.NewReader(section)}
	}

	if t.flags&tagExtended != 0 && !t.skipExtended() {
		return Facts{}
	}

	return t.frames()
}

func (t *id3) skipExtended() bool {
	var field [4]byte
	if _, err := io.ReadFull(t.body, field[:]); err != nil {
		return false
	}

	// The size of 2.3 does not count its own field, that of 2.4 does.
	n := int64(binary.BigEndian.Uint32(field[:]))
	if t.version == 4 {
		n = synchsafeSize(field[:]) - int64(len(field))
	}

	t.left -= int64(len(field))
	if n < 0 || n > t.left {
		return false
	}

	t.left -= n

	return t.skip(n)
}

// frames goes from header to header and reads only the two frames that say something wanted.
func (t *id3) frames() Facts {
	var found Facts

	for range maxFrames {
		if !t.frame(&found) {
			break
		}
	}

	return found
}

// frame takes in the next frame and says whether to go on.
func (t *id3) frame(found *Facts) bool {
	header, size, ok := t.nextHeader()
	if !ok {
		return false
	}

	var field *string

	switch string(header[:4]) {
	case "TIT2":
		field = &found.Title
	case "TPE1":
		field = &found.Person
	}

	if field == nil || *field != "" {
		return t.skip(size)
	}

	data := make([]byte, min(size, maxText))
	if _, err := io.ReadFull(t.body, data); err != nil {
		return false
	}

	*field = t.text(header[9], data)

	return (found.Title == "" || found.Person == "") && t.skip(size-int64(len(data)))
}

// nextHeader reads the header of a frame that lies within the tag, and counts the frame as passed. What is no name of a
// frame is padding or damage.
func (t *id3) nextHeader() ([headerSize]byte, int64, bool) {
	var header [headerSize]byte
	if t.left < headerSize {
		return header, 0, false
	}

	if _, err := io.ReadFull(t.body, header[:]); err != nil || !isFrameID(header[:4]) {
		return header, 0, false
	}

	t.left -= headerSize

	size := t.frameSize(header[4:8])
	if size > t.left {
		return header, 0, false
	}

	t.left -= size

	return header, size, true
}

// skip passes over n bytes of the body, without reading them where the body allows it.
func (t *id3) skip(n int64) bool {
	var err error
	if seeker, ok := t.body.(io.Seeker); ok {
		_, err = seeker.Seek(n, io.SeekCurrent)
	} else {
		_, err = io.CopyN(io.Discard, t.body, n)
	}

	return err == nil
}

// frameSize is the size of the frame whose header was just read. Some widespread writers gave 2.4 the plain sizes of
// 2.3: such a size is taken when only it leads to what can follow a frame.
func (t *id3) frameSize(field []byte) int64 {
	plain := int64(binary.BigEndian.Uint32(field))
	if t.version == 3 {
		return plain
	}

	safe := synchsafeSize(field)

	body, ok := t.body.(*io.SectionReader) // always so for 2.4
	if !ok || safe == plain {
		return safe
	}

	at, err := body.Seek(0, io.SeekCurrent)
	if err != nil || frameFollows(body, at+safe) || !frameFollows(body, at+plain) {
		return safe
	}

	return plain
}

// frameFollows says whether a frame, the padding or the end of the tag is at the offset.
func frameFollows(body *io.SectionReader, at int64) bool {
	if at == body.Size() {
		return true
	}

	var next [4]byte

	n, _ := body.ReadAt(next[:], at) // [source] keeps a failure

	return n > 0 && (next == [4]byte{} || isFrameID(next[:]))
}

// text is the text of a frame, or nothing when the frame is packed or in an unknown encoding.
func (t *id3) text(flags byte, data []byte) string {
	packed, prefix := flags&v3Packed != 0, 0
	if flags&v3Grouped != 0 {
		prefix = 1
	}

	if t.version == 4 {
		packed, prefix = flags&v4Packed != 0, 0
		if flags&v4Grouped != 0 {
			prefix = 1
		}

		if flags&v4Length != 0 {
			prefix += 4
		}

		if flags&v4Unsynchronised != 0 || t.flags&tagUnsynchronised != 0 {
			data = bytes.ReplaceAll(data, []byte{0xff, 0x00}, []byte{0xff})
		}
	}

	if packed || len(data) <= prefix {
		return ""
	}

	return t.values(decode(data[prefix], data[prefix+1:]))
}

// values joins the values of a text, which NUL separates. 2.3 knows one value and ignores what follows it.
func (t *id3) values(text string) string {
	var values []string

	for value := range strings.SplitSeq(text, "\x00") {
		// Each value of UTF-16 may start with its own byte order mark.
		if value = clean(strings.TrimPrefix(value, "\ufeff")); value != "" {
			values = append(values, value)
		}

		if t.version == 3 {
			break
		}
	}

	return clean(strings.Join(values, ", "))
}

// decode turns the bytes of a text frame into a string by the number of their encoding.
func decode(encoding byte, data []byte) string {
	var order binary.ByteOrder = binary.BigEndian

	switch encoding {
	case 0: // Latin-1, whose bytes are the first code points
		runes := make([]rune, len(data))
		for i, b := range data {
			runes[i] = rune(b)
		}

		return string(runes)
	case 1: // UTF-16 with a byte order mark; without one, little endian
		if !bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
			order = binary.LittleEndian
		}
	case 2: // UTF-16BE
	case 3: // UTF-8
		return string(data)
	default:
		return ""
	}

	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = order.Uint16(data[2*i:])
	}

	return string(utf16.Decode(units))
}

// synchsafeSize reads a size of four bytes of seven bits each.
func synchsafeSize(field []byte) int64 {
	var n int64
	for _, b := range field[:4] {
		n = n<<7 | int64(b&0x7f)
	}

	return n
}

func isFrameID(id []byte) bool {
	for _, c := range id {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}

	return true
}

// resync undoes unsynchronisation: it drops the zero that was put after each byte of all ones.
type resync struct {
	r    *bufio.Reader
	ones bool
}

func (s *resync) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		b, err := s.r.ReadByte()
		if err != nil {
			return n, err //nolint:wrapcheck // a reader passes the end of its input on as it is
		}

		if s.ones && b == 0 {
			s.ones = false

			continue
		}

		s.ones = b == 0xff
		p[n] = b
		n++
	}

	return n, nil
}
