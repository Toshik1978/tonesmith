package testutil

import (
	"slices"
	"strings"
)

// searchTableBits is the size of the table of a [secretSearch], as a power of two: large enough that few places of a
// text that hold no secret are looked at twice.
const searchTableBits = 20

// secretSearch finds which of many values a text contains, in one pass over the text. A package registers thousands of
// secrets and records thousands of outputs; searching each output for each secret takes longer than the tests do.
//
// Every value is at least minSecretLength bytes long, so the pass looks at each run of that many bytes and compares
// only the values that start with it.
type secretSearch struct {
	// starts says for the hash of a run whether a value may start with it.
	starts []bool
	// byStart are the values by the run that they start with.
	byStart map[uint64][]string
}

// newSecretSearch returns a search for values, each at least minSecretLength bytes long.
func newSecretSearch(values []string) *secretSearch {
	s := &secretSearch{starts: make([]bool, 1<<searchTableBits), byStart: make(map[uint64][]string, len(values))}

	for _, value := range values {
		var run uint64
		for i := range minSecretLength {
			run = run<<8 | uint64(value[i])
		}

		s.starts[hashOfRun(run)] = true
		s.byStart[run] = append(s.byStart[run], value)
	}

	return s
}

// in returns the values that text contains, each once and in order.
func (s *secretSearch) in(text string) []string {
	var (
		found []string
		run   uint64
	)

	for i := range len(text) {
		run = run<<8 | uint64(text[i])

		if i < minSecretLength-1 || !s.starts[hashOfRun(run)] {
			continue
		}

		for _, value := range s.byStart[run] {
			if strings.HasPrefix(text[i-minSecretLength+1:], value) {
				found = append(found, value)
			}
		}
	}

	slices.Sort(found)

	return slices.Compact(found)
}

// hashOfRun returns the place of a run in the table: the high bits of its product with 2^64 divided by the golden
// ratio.
func hashOfRun(run uint64) uint64 { return run * 0x9E3779B97F4A7C15 >> (64 - searchTableBits) }
