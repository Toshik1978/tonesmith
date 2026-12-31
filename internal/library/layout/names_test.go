package layout_test

import (
	"errors"
	"path"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
)

func TestSafeFolderName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, in, want string // without a want, the name is refused
	}{
		{"plain", "The Placeholders", "The Placeholders"},
		{"separators", `AC/DC\Live`, "AC DC Live"},
		{"control characters", "Long\x00Road\tHome\u0085", "Long Road Home"},
		{"beginning", " ._ .hidden_road", "hidden_road"},
		{"end", "Road_ . .", "Road_"},
		{"a way up", "../../etc", "etc"},
		{"invalid UTF-8", "Caf\xffe", "Caf e"},
		{"200 bytes", strings.Repeat("a", 201), strings.Repeat("a", 200)},
		{"at a character", "a" + strings.Repeat("é", 100), "a" + strings.Repeat("é", 99)},
		{"cut before a blank", strings.Repeat("a", 199) + " b", strings.Repeat("a", 199)},
		{"cut before a dot", strings.Repeat("a", 199) + ".b", strings.Repeat("a", 199)},
		{"empty", "", ""},
		{"blank", " ", ""},
		{"dot", ".", ""},
		{"way up only", "..", ""},
		{"separators only", `\../`, ""},
		{"beginnings only", "_._", ""},
		{"control characters only", "\x00\x01", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := layout.SafeFolderName(tc.in)
			if got != tc.want || errors.Is(err, layout.ErrNoName) != (tc.want == "") {
				t.Errorf("SafeFolderName(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}

// A name from a disk stays as it is, unless no folder that a reading finds can have it.
func TestKnownFolderName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, in, want string }{ // without a want, the name is refused
		{"plain", "The Placeholders", "The Placeholders"},
		{"a dot at the end", "The Examples Jr.", "The Examples Jr."},
		{"dots and a blank at the end", "Wait... ", "Wait... "},
		{"what other systems refuse", `Who\What?`, `Who\What?`},
		{"255 bytes", strings.Repeat("a", 255), strings.Repeat("a", 255)},
		{"too long", strings.Repeat("a", 256), strings.Repeat("a", 200)},
		{"a separator", "../Away", "Away"},
		{"a zero byte", "Long\x00Road", "Long Road"},
		{"invalid UTF-8", "Caf\xffe", "Caf e"},
		{"hidden", ".hidden", "hidden"},
		{"ignored", "_hidden", "hidden"},
		{"empty", "", ""},
		{"dot", ".", ""},
		{"a way up", "..", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := layout.KnownFolderName(tc.in)
			if got != tc.want || errors.Is(err, layout.ErrNoName) != (tc.want == "") {
				t.Errorf("KnownFolderName(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}

// Proves 004/FR-019.
func TestSafeFileName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, in string
		number   int
		want     string // without it, the name is refused
	}{
		{"own name", "lead.gp", 1, "lead.gp"},
		{"taken", "lead.gp", 2, "lead (2).gp"},
		{"taken again", "lead.gp", 11, "lead (11).gp"},
		{"last ending only", "lead.v2.GP5", 2, "lead.v2 (2).GP5"},
		{"no ending", "lead", 2, "lead (2)"},
		{"a way up", "../_lead.gp", 1, "lead.gp"},
		{"separator in the ending", "lead.g/p", 1, "lead.g p"},
		{"end of name and stem", "lead . .gp. ", 1, "lead.gp"},
		{"long", strings.Repeat("a", 300) + ".gp", 1, strings.Repeat("a", 197) + ".gp"},
		{"long and taken", strings.Repeat("a", 300) + ".gp", 2, strings.Repeat("a", 193) + " (2).gp"},
		{"long at a character", strings.Repeat("é", 150) + ".gp", 1, strings.Repeat("é", 98) + ".gp"},
		{"cut before a blank", strings.Repeat("a", 196) + " b.gp", 1, strings.Repeat("a", 196) + ".gp"},
		{"empty", "", 1, ""},
		{"way up only", "..", 1, ""},
		{"separator only", "/", 1, ""},
		{"only an ending", ".gp", 1, ""},
		{"only an ending after a blank", " .gp", 1, ""},
		{"only an ending after an underscore", "_.gp", 1, ""},
		{"only an ending after dots", "...mp3", 1, ""},
		{"ending too long", "a." + strings.Repeat("x", 300), 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := layout.SafeFileName(tc.in, tc.number)
			if got != tc.want || errors.Is(err, layout.ErrNoName) != (tc.want == "") {
				t.Errorf("SafeFileName(%q, %d) = %q, %v; want %q", tc.in, tc.number, got, err, tc.want)
			}
		})
	}
}

// Whatever is typed or sent, a safe name stays in its folder, is seen by a reading and is of the same kind.
func TestSafeNamesOfNastyNames(t *testing.T) {
	t.Parallel()

	stems := []string{
		"", " ", ".", "..", "...", "../..", `..\..`, "/etc/passwd", "a/../b", "_", ".hidden", "\x00", "a\nb", "\x7f",
		"\u0085", "\u00a0.", "\u2028x", "\xff\xfe", "a\xc3", "C:", "~", strings.Repeat("a", 500),
		strings.Repeat("é", 300), strings.Repeat("\U0001F3B8", 80), strings.Repeat("a ", 200),
		strings.Repeat("a.", 200), strings.Repeat(". ", 200) + "a",
	}
	endings := []string{"", ".", "..", " ", ".gp", ".GP5", ".mp3", ".mp4", ".pdf", ".musicxml", ".gp.", ".g/p", ".\xff"}

	for _, stem := range stems {
		for _, ending := range endings {
			in := stem + ending

			if got, err := layout.SafeFolderName(in); err == nil {
				checkSafe(t, in, got)
			}

			for _, number := range []int{1, 2, 1000} {
				got, err := layout.SafeFileName(in, number)
				if err != nil {
					continue
				}

				checkSafe(t, in, got)

				// Dots and blanks at the end are no part of a name, so they are none of its ending either.
				if want := layout.KindOf(strings.TrimRight(in, ". ")); layout.KindOf(got) != want {
					t.Errorf("%q gave %q, of kind %s, not %s", in, got, layout.KindOf(got), want)
				}
			}
		}
	}
}

func TestNameKey(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"CAFE\u0301":                     "caf\u00e9",
		"Caf\u00c9":                      "caf\u00e9",
		"Blue  Door":                     "blue  door",
		"Stra\u00dfe":                    "stra\u00dfe",
		"STRASSE":                        "strasse",
		"\u041f\u0435\u0441\u043d\u042f": "\u043f\u0435\u0441\u043d\u044f",
	} {
		if got := layout.NameKey(name); got != want {
			t.Errorf("NameKey(%q) = %q, want %q", name, got, want)
		}
	}
}

// checkSafe fails the test unless got is the name of one thing in a folder that a reading does not ignore.
func checkSafe(t *testing.T, in, got string) {
	t.Helper()

	switch {
	case got == "", len(got) > 200, !utf8.ValidString(got):
	case path.Base(got) != got, strings.ContainsAny(got, `/\`), strings.IndexFunc(got, unicode.IsControl) >= 0:
	case strings.HasPrefix(got, "."), strings.HasPrefix(got, "_"), strings.TrimRight(got, ". ") != got:
	default:
		return
	}

	t.Errorf("%q gave the unsafe name %q", in, got)
}
