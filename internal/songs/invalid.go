package songs

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/Toshik1978/tonesmith/internal/names"
)

// The fields that a user fills in, by their names in the API.
const (
	fieldTitle  = "title"
	fieldArtist = "artist"
	fieldURL    = "url"
	fieldName   = "name"
	fieldNote   = "note"
)

// The most characters of what a user fills in.
const (
	maxName     = 300 // a title or an artist
	maxAddress  = 2000
	maxLinkName = 200
	maxNote     = 200
)

// ErrInvalid is matched by every [InvalidError].
var ErrInvalid = errors.New("songs: invalid fields")

// InvalidError is returned for texts that cannot be stored. It maps the name of each of these fields in the API to what
// is wrong with it, for the user to read; a message never repeats the text. It matches [ErrInvalid].
type InvalidError map[string]string

func (e InvalidError) Error() string {
	return ErrInvalid.Error() + ": " + strings.Join(e.Fields(), ", ")
}

// Is reports whether target is [ErrInvalid].
func (InvalidError) Is(target error) bool { return target == ErrInvalid }

// Fields returns the names of the invalid fields, sorted.
func (e InvalidError) Fields() []string { return slices.Sorted(maps.Keys(e)) }

// check returns text as it is stored, and notes field as invalid when it has not least to most characters or has a
// control character.
func (e InvalidError) check(field, text string, least, most int) string {
	text, ok := names.Text(text, least, most, "")

	switch {
	case ok:
	case least > 0:
		e[field] = fmt.Sprintf("Enter %d to %d characters, without control characters.", least, most)
	default:
		e[field] = fmt.Sprintf("Use at most %d characters, without control characters.", most)
	}

	return text
}

// checkAddress returns text as it is stored, and notes field as invalid when it is not an address of the web that a
// browser may be sent to: http or https with a host, and without a user name, which could pass for the host.
func (e InvalidError) checkAddress(field, text string) string {
	text, ok := names.Text(text, 1, maxAddress, "")

	if address, err := url.Parse(text); !ok || err != nil || address.Hostname() == "" || address.User != nil ||
		address.Scheme != "http" && address.Scheme != "https" {
		e[field] = fmt.Sprintf(
			"Enter an address that begins with http:// or https://, without a user name, of at most "+
				"%d characters.",
			maxAddress,
		)
	}

	return text
}
