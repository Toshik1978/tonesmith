package scan

import (
	"maps"
	"path"
)

// Identified is a file with its identity, as [Folder.Identity] returns it.
type Identified struct {
	Path     string
	Identity []byte
}

// Match finds the files that were renamed or moved: it returns the new path of each of the gone files that is one of
// the found files, by its old path. Different files can have the same identity, so it takes only one that occurs once
// among the gone files and once among the found ones. Of several with one identity, as when their folder was renamed,
// it takes one whose name occurs once on each side among them. A path can be in both lists, when another file has
// taken it.
func Match(gone, found []Identified) map[string]string {
	byIdentity := func(file Identified) string { return string(file.Identity) }
	byName := func(file Identified) string { return string(file.Identity) + "/" + path.Base(file.Path) }

	moved := matchBy(byName, gone, found)
	maps.Copy(moved, matchBy(byIdentity, gone, found))

	return moved
}

// matchBy pairs the files whose key occurs once on each side.
func matchBy(keyOf func(Identified) string, gone, found []Identified) map[string]string {
	pathsOf := func(files []Identified) map[string][]string {
		paths := make(map[string][]string, len(files))
		for _, file := range files {
			paths[keyOf(file)] = append(paths[keyOf(file)], file.Path)
		}

		return paths
	}

	moved, now := make(map[string]string), pathsOf(found)

	for key, before := range pathsOf(gone) {
		if after := now[key]; len(before) == 1 && len(after) == 1 {
			moved[before[0]] = after[0]
		}
	}

	return moved
}
