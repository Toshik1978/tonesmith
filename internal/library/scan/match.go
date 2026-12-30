package scan

// Identified is a file with its identity, as [Folder.Identity] returns it.
type Identified struct {
	Path     string
	Identity []byte
}

// Match finds the files that were renamed or moved: it returns the new path of each of the gone files that is one of
// the found files, by its old path. Different files can have the same identity, so it takes only one that occurs once
// among the gone files and once among the found ones. A path can be in both lists, when another file has taken it.
func Match(gone, found []Identified) map[string]string {
	pathsOf := func(files []Identified) map[string][]string {
		paths := make(map[string][]string, len(files))
		for _, file := range files {
			paths[string(file.Identity)] = append(paths[string(file.Identity)], file.Path)
		}

		return paths
	}

	moved, now := make(map[string]string), pathsOf(found)

	for identity, before := range pathsOf(gone) {
		if after := now[identity]; len(before) == 1 && len(after) == 1 {
			moved[before[0]] = after[0]
		}
	}

	return moved
}
