package web_test

import (
	"io/fs"
	"testing"

	"github.com/Toshik1978/tonesmith/web"
)

// TestDistEmbedsThePlaceholder checks that the embed directive compiled and that the build output is rooted at
// web/dist, whether or not the web app was built.
func TestDistEmbedsThePlaceholder(t *testing.T) {
	t.Parallel()

	if _, err := fs.Stat(web.Dist(), ".gitkeep"); err != nil {
		t.Errorf("the placeholder is not embedded at the root of the web app: %v", err)
	}
}
