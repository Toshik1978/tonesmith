// Package names holds the rules for a name, and for any other text, that a person types for themselves or for something
// of theirs. It imports nothing of the service, so that every package with such a text can use it.
package names

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLength is the most characters a name may have once trimmed.
const MaxLength = 80

// Normalize trims name of leading and trailing white space, Unicode included, and returns it when it then has 1 to 80
// characters of valid UTF-8 and no control characters. The error says which of these does not hold, without quoting the
// name; callers wrap it in an error of their own.
func Normalize(name string) (string, error) {
	// The database stores no other text, so this would fail there and not as a refusal of the name.
	if !utf8.ValidString(name) {
		return "", errors.New("not valid UTF-8")
	}

	trimmed := strings.TrimSpace(name)

	switch length := utf8.RuneCountInString(trimmed); {
	case length == 0:
		return "", errors.New("empty")
	case length > MaxLength:
		return "", fmt.Errorf("longer than %d characters", MaxLength)
	case strings.ContainsFunc(trimmed, unicode.IsControl):
		return "", errors.New("contains control characters")
	}

	return trimmed, nil
}

// Text returns text without leading and trailing white space and with \n for each \r\n, and whether it can be stored
// like that: it has least to most characters of valid UTF-8, and no control characters but those in allowed.
func Text(text string, least, most int, allowed string) (string, bool) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	length := utf8.RuneCountInString(trimmed)
	forbidden := func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune(allowed, r) }

	return trimmed, length >= least && length <= most && utf8.ValidString(trimmed) &&
		!strings.ContainsFunc(trimmed, forbidden)
}
