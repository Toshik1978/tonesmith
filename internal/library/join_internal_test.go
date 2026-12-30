package library

import "testing"

// Names are equal without regard to case, accents and punctuation, in any script; the rest tells books apart.
func TestWhichNamesOfBooksAreEqual(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		a, b string
		want bool
	}{
		"the same":                       {"Evening Chords", "Evening Chords", true},
		"another case":                   {"Evening Chords", "EVENING chords", true},
		"a letter that folds to two":     {"Große Straße", "GROSSE STRASSE", true},
		"accents":                        {"Études für Gitarre", "Etudes fur Gitarre", true},
		"accents apart from letters":     {"\u00c9tudes", "E\u0301tudes", true},
		"punctuation and blanks":         {"Chords: a guide (vol. 1)", " Chords -  A Guide, Vol 1 ", true},
		"an apostrophe":                  {"Don't Rush", "Don’t rush", true},
		"no apostrophe":                  {"Don't Rush", "Dont Rush", true},
		"several authors":                {"Ann Example, Bob Sample", "Ann Example & Bob Sample", true},
		"full width":                     {"Ｃｈｏｒｄｓ １", "Chords 1", true},
		"Cyrillic":                       {"Ещё аккорды", "ЕЩЕ АККОРДЫ", true},
		"Greek":                          {"Δρόμος", "ΔΡΟΜΟΣ", true},
		"another word":                   {"Evening Chords", "Morning Chords", false},
		"other words in Cyrillic":        {"Первые аккорды", "Вторые аккорды", false},
		"another order":                  {"Evening Chords", "Chords Evening", false},
		"one word or two":                {"Fingerstyle", "Finger Style", false},
		"another number":                 {"Chords 1", "Chords 2", false},
		"a sharp":                        {"Etudes in C", "Etudes in C#", false},
		"a sharp in two spellings":       {"Etudes in C♯", "Etudes in C#", true},
		"a flat":                         {"Jam in B♭", "Jam in B", false},
		"a flat in two spellings":        {"Jam in B♭ minor", "Jam in Bb Minor", true},
		"a flat by itself":               {"Jam ♭ B", "Jam B", true},
		"a voiced letter of Japanese":    {"かき", "がき", false},
		"a vowel sign of Hindi":          {"कल", "काल", false},
		"another vowel sign, no spacing": {"कुल", "कूल", false},
	} {
		if got := nameKey(tc.a, "X") == nameKey(tc.b, "X"); got != tc.want {
			t.Errorf("%s: %q and %q as titles are equal: %t, want %t", name, tc.a, tc.b, got, tc.want)
		}

		if got := nameKey("X", tc.a) == nameKey("X", tc.b); got != tc.want {
			t.Errorf("%s: %q and %q as authors are equal: %t, want %t", name, tc.a, tc.b, got, tc.want)
		}
	}

	for _, nothing := range [][2]string{{"", "X"}, {"X", ""}, {"?!", "X"}, {"X", "..."}, {"#", "X"}, {" ", "X"}} {
		if got := nameKey(nothing[0], nothing[1]); got != "" {
			t.Errorf("the key of %q is %q, want none, which equals nothing", nothing, got)
		}
	}

	if nameKey("A B", "C") == nameKey("A", "B C") {
		t.Error("a word of the title counts for the author")
	}
}
