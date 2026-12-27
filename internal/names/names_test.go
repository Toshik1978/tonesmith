package names_test

import (
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/names"
)

func TestNormalizeTrimsAndKeepsAGoodName(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("ä", 80) // 80 characters, 160 bytes

	for _, tc := range []struct{ name, want string }{
		{"Ada", "Ada"},
		{" \t\u00a0Grace Hopper\u3000\n", "Grace Hopper"},
		{"a", "a"},
		{long, long},
		{" " + long + " ", long},
	} {
		got, err := names.Normalize(tc.name)
		if err != nil || got != tc.want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestNormalizeSaysWhatIsWrongWithAName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, want string }{
		{"", "empty"},
		{" \u00a0 ", "empty"},
		{strings.Repeat("a", 81), "longer than 80 characters"},
		{"Grace\aHopper", "contains control characters"},
		{"Grace\x00", "contains control characters"},
		{"Grace\xffHopper", "not valid UTF-8"},
	} {
		got, err := names.Normalize(tc.name)
		if err == nil || err.Error() != tc.want || got != "" {
			t.Errorf("Normalize(%q) = %q, %v; want the error %q", tc.name, got, err, tc.want)
		}
	}
}
