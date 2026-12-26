package testutil

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func TestSecretSearchFindsAValueWhereverItStands(t *testing.T) {
	t.Parallel()

	search := newSecretSearch([]string{"secret-a", "secret-a-longer", "secret-b", "ünïcödé-value"})

	for text, want := range map[string][]string{
		"":                                nil,
		"secret-":                         nil,
		"secret-a":                        {"secret-a"},
		"at the end secret-b":             {"secret-b"},
		"secret-b at the start":           {"secret-b"},
		"a secret-a-longer one":           {"secret-a", "secret-a-longer"},
		"secret-a-long is not the longer": {"secret-a"},
		"secret-b secret-a secret-b":      {"secret-a", "secret-b"},
		"ssecret-ssecret-b":               {"secret-b"},
		"an ünïcödé-value\x00":            {"ünïcödé-value"},
	} {
		if got := search.in(text); !slices.Equal(got, want) {
			t.Errorf("in(%q) = %q, want %q", text, got, want)
		}
	}
}

// The search finds what searching for each value by itself does, in texts of so few letters that values overlap, repeat
// and share their starts.
func TestSecretSearchFindsWhatSearchingForEachValueFinds(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(1, 2)) // Made-up text, the same in every run.
	made := func(length int) string {
		text := make([]byte, length)
		for i := range text {
			text[i] = "ab"[random.IntN(2)]
		}

		return string(text)
	}

	total := 0

	for range 200 {
		values := make([]string, 60)
		for i := range values {
			values[i] = made(minSecretLength + random.IntN(8))
		}

		slices.Sort(values)
		values = slices.Compact(values)
		text := made(random.IntN(400))

		var want []string

		for _, value := range values {
			if strings.Contains(text, value) {
				want = append(want, value)
			}
		}

		if got := newSecretSearch(values).in(text); !slices.Equal(got, want) {
			t.Fatalf("in(%q) = %q, want %q", text, got, want)
		}

		total += len(want)
	}

	if total == 0 {
		t.Error("no text contained a value")
	}
}
