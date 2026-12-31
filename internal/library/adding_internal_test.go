package library

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/library/scan"
)

// No file system without hard links is at hand in a test, so what is made of its answer is checked here.
func TestWhyNoFileCanBeAddedIsToldApart(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ err, want error }{
		{nil, nil},
		{fmt.Errorf("%w: link", scan.ErrNoHardLinks), ErrNoHardLinks},
		{fmt.Errorf("%w: open", scan.ErrNotWritable), ErrLibraryNotWritable},
		{errors.New("input/output error"), ErrLibraryNotWritable},
	} {
		if got := refusalOfAdding(tc.err); !errors.Is(got, tc.want) {
			t.Errorf("refusalOfAdding(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
