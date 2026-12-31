package scan_test

import (
	"maps"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/library/scan"
)

// A file is recognised under another name only when nothing else can be meant (003/FR-008).
func TestMatchPairsWhatIsTheOnlyOneOnBothSides(t *testing.T) {
	t.Parallel()

	files := func(pathsAndContents ...string) []scan.Identified {
		var list []scan.Identified
		for i := 0; i < len(pathsAndContents); i += 2 {
			list = append(list, scan.Identified{Path: pathsAndContents[i], Identity: []byte(pathsAndContents[i+1])})
		}

		return list
	}

	for name, tc := range map[string]struct {
		gone, found []scan.Identified
		want        map[string]string
	}{
		"nothing":                {nil, nil, map[string]string{}},
		"another name":           {files("a.mp3", "1"), files("b.mp3", "1"), map[string]string{"a.mp3": "b.mp3"}},
		"another folder, ending": {files("a", "1"), files("x/b.gp", "1"), map[string]string{"a": "x/b.gp"}},
		"another content":        {files("a", "1"), files("b", "2"), map[string]string{}},
		"two gone":               {files("a", "1", "b", "1"), files("c", "1"), map[string]string{}},
		"two new":                {files("a", "1"), files("b", "1", "c", "1"), map[string]string{}},
		"two of each":            {files("a", "1", "b", "1"), files("c", "1", "d", "1"), map[string]string{}},
		"two of each, in a renamed folder": {
			files("a/x", "1", "a/x (2)", "1"), files("b/x", "1", "b/x (2)", "1"),
			map[string]string{"a/x": "b/x", "a/x (2)": "b/x (2)"},
		},
		"two of each, of which one kept its name": {
			files("a/x", "1", "a/y", "1"), files("b/x", "1", "b/z", "1"), map[string]string{"a/x": "b/x"},
		},
		"two of one name": {files("a/x", "1", "b/x", "1"), files("c/x", "1", "d/x", "1"), map[string]string{}},
		"a swap":          {files("a", "1", "b", "2"), files("a", "2", "b", "1"), map[string]string{"a": "b", "b": "a"}},
		"one beside a pair": {
			files("a", "1", "b", "1", "c", "3"), files("d", "1", "e", "3"), map[string]string{"c": "e"},
		},
	} {
		if got := scan.Match(tc.gone, tc.found); !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
