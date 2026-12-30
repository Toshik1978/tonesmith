package facts

import "io"

// TabLimited is Tab with a limit of the score that a test can reach quickly.
func TabLimited(r io.ReaderAt, size, limit int64) (Facts, error) {
	return tab(r, size, limit)
}
