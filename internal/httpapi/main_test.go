package httpapi_test

import (
	"fmt"
	"mime"
	"os"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// TestMain fails the run when a secret a test registered turns up in a captured log or a recorded response. It also
// registers a wrong media type for the files of web/public: the released image has no system table of media types, and
// a machine that has one may name an icon differently, so a file that a test sees served with its right type was typed
// by the service itself, not by the machine that runs the tests.
func TestMain(m *testing.M) {
	for _, extension := range []string{".ico", ".svg", ".png", ".webmanifest"} {
		if err := mime.AddExtensionType(extension, "application/x-machine-table"); err != nil {
			fmt.Fprintln(os.Stderr, "registering a media type:", err)
			os.Exit(1)
		}
	}

	os.Exit(testutil.RunWithLeakAudit(m))
}
