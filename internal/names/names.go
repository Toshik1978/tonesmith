// Package names holds the rule for a name that a person types for themselves or for something of theirs. It imports
// nothing of the service, so that every package with such a name can use it.
package names

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxLength is the most characters a name may have once trimmed.
const maxLength = 80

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
	case length > maxLength:
		return "", fmt.Errorf("longer than %d characters", maxLength)
	case strings.ContainsFunc(trimmed, unicode.IsControl):
		return "", errors.New("contains control characters")
	}

	return trimmed, nil
}
