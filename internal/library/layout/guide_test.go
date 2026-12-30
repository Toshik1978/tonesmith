package layout_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/library/layout"
	"github.com/Toshik1978/tonesmith/internal/library/scan"
)

// The example in docs/LIBRARY.md says at the end of a line what becomes of that folder or file. A folder with these
// files is read here, so that the guide says what ToneSmith does.
func TestTheExampleOfTheGuide(t *testing.T) {
	t.Parallel()

	files, said := exampleOfGuide(t)

	became := make(map[string]string)
	for _, file := range files {
		became[file] = "ignored"
	}

	found := walked(t, files)
	for _, file := range found {
		became[file] = "found by its name only"
	}

	filing := layout.File(found, nil)

	for _, entry := range filing.Entries {
		for _, file := range entry.Files {
			delete(became, file)
		}

		kind := string(entry.Kind)
		became[entry.Key] = strings.ToUpper(kind[:1]) + kind[1:] + ": " + entry.Title

		if entry.Person != "" {
			became[entry.Key] += " (" + entry.Person + ")"
		}
	}

	for _, waits := range filing.Waiting {
		maps.DeleteFunc(became, func(file, _ string) bool { return strings.HasPrefix(file, waits+"/") })
		became[waits] = "To sort"
	}

	if !maps.Equal(said, became) {
		t.Errorf("the guide says  %q\nbut it becomes %q", said, became)
	}
}

// walked returns those of the files that a walk lists in a folder that has them all.
func walked(t *testing.T, files []string) []string {
	t.Helper()

	dir := t.TempDir()
	for _, file := range files {
		name := filepath.Join(dir, file)
		if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o750), os.WriteFile(name, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}

	folder, err := scan.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()

	listing, err := folder.Walk(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	paths := make([]string, len(listing.Files))
	for i := range listing.Files {
		paths[i] = listing.Files[i].Path
	}

	return paths
}

// exampleOfGuide returns the files of the tree in docs/LIBRARY.md, and what it says of its folders and files. The tree
// is the first block of text; each level is indented by two spaces, a folder ends in a slash, and what is said of it
// stands behind two spaces or more.
func exampleOfGuide(t *testing.T) (files []string, said map[string]string) {
	t.Helper()

	guide, err := os.ReadFile("../../../docs/LIBRARY.md")
	if err != nil {
		t.Fatal(err)
	}

	_, tree, _ := strings.Cut(string(guide), "\n```text\n")
	tree, _, _ = strings.Cut(tree, "\n```")
	said = make(map[string]string)

	var folders []string

	for _, line := range regexp.MustCompile(`(?m)^( *)(.+?)(?:  +(.+))?$`).FindAllStringSubmatch(tree, -1) {
		name, isFolder := strings.CutSuffix(line[2], "/")
		folders = append(folders[:len(line[1])/2], name)

		file := strings.Join(folders, "/")
		if !isFolder {
			files = append(files, file)
		}

		if line[3] != "" {
			said[file] = line[3]
		}
	}

	if len(files) == 0 || !slices.Contains(slices.Collect(maps.Values(said)), "To sort") {
		t.Fatal("docs/LIBRARY.md has no example tree")
	}

	return files, said
}
