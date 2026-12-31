package httpapi

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/library"
)

// One code has two reasons, for which the operator does different things. No file system without hard links is at hand
// in a test of the whole request.
func TestWhyAFolderCannotBeWrittenToSaysWhatToDo(t *testing.T) {
	t.Parallel()

	for reason, err := range map[string]error{
		"right to write": library.ErrLibraryNotWritable, "no hard links": library.ErrNoHardLinks,
	} {
		code, detail := addingRefused(fmt.Errorf("changing: %w", err))
		if code != codeLibraryNotWritable || !strings.Contains(detail, reason) {
			t.Errorf("%v: %s %q, want %s with %q", err, code, detail, codeLibraryNotWritable, reason)
		}
	}
}
