package layout

import (
	"errors"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// ErrNoName means that nothing of a name can be the name of a folder or file.
var ErrNoName = errors.New("no safe name is left")

// longestName is how many bytes a name may have, which every file system takes.
const longestName = 200

// NameKey is the form of a name in which two spellings of it are the same: upper and lower case do not count, nor
// whether a letter and its accent are one character or two. The database that ToneSmith comes with finds no two names
// equal that differ here.
func NameKey(name string) string { return strings.ToLower(norm.NFC.String(name)) }

// SafeFolderName makes a name that a user typed or a browser sent into the name of one folder, which a reading does not
// ignore.
func SafeFolderName(name string) (string, error) {
	safe := cut(trimName(blanked(name)), longestName)
	if safe == "" {
		return "", ErrNoName
	}

	return safe, nil
}

// KnownFolderName returns a name that was read from a disk as it is, so that the folder called so is found again, also
// when ToneSmith would not make up such a name: one that ends in a dot, for example. Of a name that no folder can have,
// or that a reading ignores, it makes what SafeFolderName makes.
func KnownFolderName(name string) (string, error) {
	const longest = 255 // bytes, which hardly any file system exceeds

	if name == "" || len(name) > longest || strings.ContainsAny(name, "/\x00") || !utf8.ValidString(name) ||
		strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
		return SafeFolderName(name)
	}

	return name, nil
}

// SafeFileName is like SafeFolderName for a file, and keeps its ending, which tells its kind. number is 1 for the name
// itself; while a name is taken, the next number gives the next one, as in "lead (2).gp".
func SafeFileName(name string, number int) (string, error) {
	// The ending is taken off before the beginning is trimmed, so that ".gp" does not become a file called "gp".
	whole := trimEnd(blanked(name))
	ending := path.Ext(whole)
	stem := trimName(strings.TrimSuffix(whole, ending))

	suffix := ""
	if number > 1 {
		suffix = " (" + strconv.Itoa(number) + ")"
	}

	stem = cut(stem, longestName-len(suffix)-len(ending))
	if stem == "" {
		return "", ErrNoName
	}

	return stem + suffix + ending, nil
}

// blanked has a blank for each thing that no name can hold: a separator, a control character, and bytes that are not
// UTF-8.
func blanked(name string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return ' '
		}

		return r
	}, strings.ToValidUTF8(name, " "))
}

// trimName drops what would hide a name from a reading, or lead to another folder, at its beginning, and what some
// file systems drop at its end.
func trimName(name string) string {
	return trimEnd(strings.TrimLeftFunc(name, func(r rune) bool { return r == '.' || r == '_' || unicode.IsSpace(r) }))
}

// trimEnd drops the dots and blanks at the end of a name.
func trimEnd(name string) string {
	return strings.TrimRightFunc(name, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
}

// cut shortens a name to at most size bytes, at a character, and trims the end that this leaves.
func cut(name string, size int) string {
	if len(name) <= size {
		return name
	}

	size = max(size, 0)
	for size > 0 && !utf8.RuneStart(name[size]) {
		size--
	}

	return trimEnd(name[:size])
}
