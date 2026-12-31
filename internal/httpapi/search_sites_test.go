package httpapi_test

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the operations on the search sites of a user (004/FR-015): only addresses of the web are
// taken (004/FR-014), nobody else reads or changes the list (004/FR-001, 004/SC-007), and nothing of it is logged
// (004/FR-026).

const searchSitesPath = "/api/v1/me/search-sites"

func putSites(c *testutil.Contract, sites any) *http.Response {
	return c.JSON(http.MethodPut, searchSitesPath, map[string]any{"sites": sites})
}

// sitesAnswered returns the sites of an answer as name and address of each.
func sitesAnswered(t *testing.T, resp *http.Response) []string {
	t.Helper()

	wantStatus(t, resp, http.StatusOK)

	var body struct {
		Sites []struct{ Name, URL string } `json:"sites"`
	}
	decodeBody(t, resp, &body)

	described := make([]string, len(body.Sites))
	for i, site := range body.Sites {
		described[i] = site.Name + "|" + site.URL
	}

	return described
}

func requireSites(t *testing.T, resp *http.Response, want ...string) {
	t.Helper()

	if got := sitesAnswered(t, resp); !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("the sites are %q, want %q", got, want)
	}
}

func startSites() []string {
	return []string{
		"Ultimate Guitar|https://www.ultimate-guitar.com/search.php?search_type=title&value={query}",
		"Songsterr|https://www.songsterr.com/?pattern={query}",
		"Google|https://www.google.com/search?q={query}+{kind}",
	}
}

func site(name, url string) map[string]any { return map[string]any{"name": name, "url": url} }

func TestAUserKeepsTheirSearchSites(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	get := func() *http.Response { return w.admin.Get(searchSitesPath) }
	requireSites(t, get(), startSites()...)

	want := []string{"Second|https://example.com/b?q={query}", "First|https://example.com/a/{query}"}
	requireSites(t, putSites(w.admin, []any{
		site(" Second ", " https://example.com/b?q={query} "), site("First", "https://example.com/a/{query}"),
	}), want...)
	requireSites(t, get(), want...)

	requireSites(t, putSites(w.admin, []any{}))
	requireSites(t, get())

	requireSites(t, putSites(w.admin, nil), startSites()...)
	requireSites(t, get(), startSites()...)
}

func TestAUserIsToldWhatIsWrongWithASearchSite(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	good := site("Good", "https://example.com/{query}")

	for _, tc := range []struct {
		sites  []any
		fields []string
	}{
		{[]any{good, site(" ", "https://{query}.example.com/")}, []string{"sites.1.name", "sites.1.url"}},
		{[]any{site("Bad", "javascript:alert({query})")}, []string{"sites.0.url"}},
		{[]any{good, good, site("Bad", "https://example.com/")}, []string{"sites.2.url"}},
	} {
		p := wantProblem(t, putSites(w.admin, tc.sites), http.StatusUnprocessableEntity, "invalid_search_site")
		wantFields(t, p, tc.fields...)
	}

	for _, tc := range []struct{ field, body string }{
		{"sites", `{}`},
		{"sites.0.url", `{"sites": [{"name": "No address"}]}`},
		{"sites.0.name", `{"sites": [{"name": "` + strings.Repeat("n", 41) + `", "url": "https://example.com"}]}`},
		{
			"sites.0.url",
			`{"sites": [{"name": "Long", "url": "https://example.com/{query}` + strings.Repeat("a", 2000) + `"}]}`,
		},
		{"sites.0", `{"sites": [{"name": "More", "url": "https://example.com/{query}", "kind": "tab"}]}`},
	} {
		req := w.admin.NewRequest(http.MethodPut, searchSitesPath, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		wantFields(t, wantProblem(t, w.admin.DoInvalid(req), http.StatusBadRequest, "invalid_request"), tc.field)
	}

	many := make([]any, 21)
	for i := range many {
		many[i] = good
	}

	wantProblem(t, putSites(w.admin, many), http.StatusConflict, "too_many")
	requireSites(t, w.admin.Get(searchSitesPath), startSites()...)

	if got := len(sitesAnswered(t, putSites(w.admin, many[:20]))); got != 20 {
		t.Errorf("%d sites were stored, want 20", got)
	}
}

// Each user has a list of their own; an administrator is a user like any other.
func TestNobodyReadsOrChangesTheSearchSitesOfAnother(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	member, _ := w.join(t, memberEmail)
	theirs := "Theirs|https://example.com/theirs/{query}"
	requireSites(t, putSites(member, []any{site("Theirs", "https://example.com/theirs/{query}")}), theirs)

	requireSites(t, w.admin.Get(searchSitesPath), startSites()...)
	requireSites(t, putSites(w.admin, []any{}))
	requireSites(t, putSites(w.admin, nil), startSites()...)
	requireSites(t, member.Get(searchSitesPath), theirs)

	stranger := browser(t, w.h)
	wantProblem(t, stranger.Get(searchSitesPath), http.StatusUnauthorized, "unauthenticated")
	wantProblem(t, putSites(stranger, []any{}), http.StatusUnauthorized, "unauthenticated")
}

func TestSearchSitesAreNotRecorded(t *testing.T) {
	t.Parallel()

	w := newAdministration(t)
	secret := []any{site("Flibbertigibbet", "https://quizzaciously.example.com/{query}")}

	sitesAnswered(t, putSites(w.admin, secret))
	sitesAnswered(t, w.admin.Get(searchSitesPath))
	wantStatus(t, putSites(w.admin, []any{site("Flibbertigibbet", "https://quizzaciously.example.com/")}),
		http.StatusUnprocessableEntity)

	// A failure of the database, which is logged.
	w.f.exec(t, "ALTER TABLE search_site_lists RENAME TO gone")
	wantStatus(t, putSites(w.admin, secret), http.StatusInternalServerError)
	wantStatus(t, putSites(w.admin, nil), http.StatusInternalServerError)
	wantStatus(t, w.admin.Get(searchSitesPath), http.StatusInternalServerError)

	if !w.h.logs.Contains("operation failed") {
		t.Error("the failure was not logged")
	}

	metrics, err := w.h.metrics.Registry().Gather()
	if err != nil {
		t.Fatalf("gathering the metrics: %v", err)
	}

	recorded := w.h.logs.String() + fmt.Sprint(metrics)
	for _, word := range []string{"libbertigibbet", "uizzaciously"} {
		if strings.Contains(recorded, word) {
			t.Errorf("%q is in the log or the metrics:\n%s", word, w.h.logs.String())
		}
	}
}
