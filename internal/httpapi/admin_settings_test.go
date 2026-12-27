package httpapi_test

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/httpapi"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the operations of the instance settings and of the password sign-in switch:
// 001/FR-033, 001/FR-034, 001/FR-042, 001/FR-046, 001/FR-047.

const (
	adminSettingsPath  = "/api/v1/admin/settings"
	passwordSignInPath = "/api/v1/admin/password-sign-in"
	// instanceSecret is a made-up value of a secret instance setting; it protects nothing.
	instanceSecret = "made-up-instance-secret-9a0e"
)

// instanceDeclarations are made-up instance settings of each kind, one of a user, and one of a named object.
func instanceDeclarations() []settings.Declaration {
	return []settings.Declaration{
		{Key: "site.title", Scope: settings.ScopeInstance, Type: settings.TypeString, MaxLength: 10, Default: "Apply"},
		{Key: "site.open", Scope: settings.ScopeInstance, Type: settings.TypeBoolean, Default: false},
		{Key: "site.limit", Scope: settings.ScopeInstance, Type: settings.TypeInteger, Maximum: 50, Default: 10},
		{Key: "site.hook", Scope: settings.ScopeInstance, Type: settings.TypeSecret},
		{Key: "hook." + settings.SlugPlaceholder + ".url", Scope: settings.ScopeInstance, Type: settings.TypeSecret},
		{Key: "ui.name", Scope: settings.ScopeUser, Type: settings.TypeString},
	}
}

// newInstanceAdministration is [newAdministration] on a handler that serves [instanceDeclarations].
func newInstanceAdministration(t *testing.T) *administration {
	t.Helper()

	f := newAccountsFixture(t)
	key := sha256.Sum256([]byte("k1"))
	keys := []config.EncryptionKey{{ID: "k1", Key: key[:]}}
	testutil.RegisterEncryptionKeys(t, keys...)
	testutil.RegisterSecret(t, instanceSecret)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	registry, err := settings.NewRegistry(instanceDeclarations()...)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	h := f.harnessWith(t, func(opts *httpapi.Options) {
		opts.Settings = settings.NewService(settings.Config{
			DB: store.NewDB(f.pool), Registry: registry, Keyring: keyring, Clock: f.clock,
		})
	}, adminEmail)
	admin := browser(t, h)
	f.signUp(t, admin)

	return &administration{f: f, h: h, admin: admin, adminID: f.userID(t, adminEmail)}
}

func putInstance(c *testutil.Contract, key string, value any) *http.Response {
	return c.JSON(http.MethodPut, adminSettingsPath+"/"+key, map[string]any{"value": value})
}

func resetInstance(c *testutil.Contract, key string) *http.Response {
	return c.JSON(http.MethodDelete, adminSettingsPath+"/"+key, nil)
}

// change is one change of a group: a key with its value, nil for the default.
func change(key string, value any) map[string]any { return map[string]any{"key": key, "value": value} }

func putGroup(c *testutil.Contract, changes ...map[string]any) *http.Response {
	return c.JSON(http.MethodPut, adminSettingsPath, map[string]any{"changes": changes})
}

// instanceList returns the instance settings that c lists, in order, and the text of the answer.
func instanceList(t *testing.T, c *testutil.Contract) ([]map[string]any, string) {
	t.Helper()

	resp := c.Get(adminSettingsPath)
	wantStatus(t, resp, http.StatusOK)
	body := readBody(t, resp)

	var list []map[string]any
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}

	return list, body
}

// wantInstance checks the value of the listed instance setting key and whether it is stored.
func wantInstance(t *testing.T, c *testutil.Contract, key string, value any, set bool) {
	t.Helper()

	list, _ := instanceList(t, c)
	for _, entry := range list {
		if entry["key"] == key {
			if !reflect.DeepEqual(entry["value"], value) || entry["set"] != any(set) {
				t.Errorf("%s = %v, want value %v, set %t", key, entry, value, set)
			}

			return
		}
	}

	t.Errorf("%s is not listed in %v", key, list)
}

// settingChanges returns how many changes of instance settings are recorded as the administrator's.
func (a *administration) settingChanges(t *testing.T) int {
	t.Helper()

	return a.f.count(t, `SELECT count(*) FROM security_events
		WHERE kind = 'instance_setting_changed' AND actor_user_id = '`+a.adminID.String()+`' AND ip IS NOT NULL`)
}

func TestAdministratorsManageInstanceSettings(t *testing.T) {
	t.Parallel()

	a := newInstanceAdministration(t)

	resp := putInstance(a.admin, "site.hook", instanceSecret)
	wantStatus(t, resp, http.StatusOK)

	if body := readBody(t, resp); strings.Contains(body, instanceSecret) || strings.Contains(body, `"value"`) {
		t.Errorf("the stored secret is answered as %s", body)
	}

	wantStatus(t, putInstance(a.admin, "site.title", "Hello"), http.StatusOK)

	wantListedSettings(t, a)
	wantInstance(t, a.admin, "site.title", "Hello", true)
	wantStatus(t, resetInstance(a.admin, "site.title"), http.StatusNoContent)
	wantInstance(t, a.admin, "site.title", "Apply", false)

	if n := a.settingChanges(t); n != 3 {
		t.Errorf("recorded changes = %d, want 3", n)
	}
}

// wantListedSettings checks that a lists the fixed instance settings, the stored secret without its value.
func wantListedSettings(t *testing.T, a *administration) {
	t.Helper()

	list, body := instanceList(t, a.admin)
	keys := make([]any, len(list))
	for i, entry := range list {
		keys[i] = entry["key"]
	}

	// Neither a user's setting nor one of a named object.
	if want := []any{"site.hook", "site.limit", "site.open", "site.title"}; !slices.Equal(keys, want) {
		t.Fatalf("listed %v, want %v", keys, want)
	}

	if list[0]["set"] != any(true) || list[0]["value"] != nil || list[0]["updated_at"] == nil {
		t.Errorf("site.hook = %v, want it set, without a value", list[0])
	}

	if strings.Contains(body, instanceSecret) || a.h.logs.Contains(instanceSecret) {
		t.Error("the secret is listed or logged")
	}
}

func TestSeveralInstanceSettingsChangeTogether(t *testing.T) {
	t.Parallel()

	a := newInstanceAdministration(t)
	wantStatus(t, putInstance(a.admin, "site.limit", 20), http.StatusOK)

	resp := putGroup(a.admin, change("site.title", "Hello"), change("site.limit", nil), change("site.open", true))
	wantStatus(t, resp, http.StatusOK)

	var changed []map[string]any
	decodeBody(t, resp, &changed)

	if len(changed) != 3 || changed[0]["key"] != "site.title" || changed[1]["key"] != "site.limit" ||
		changed[1]["set"] != any(false) || changed[2]["key"] != "site.open" {
		t.Fatalf("answer = %v, want the three changes in their order, the limit reset", changed)
	}

	wantInstance(t, a.admin, "site.title", "Hello", true)
	wantInstance(t, a.admin, "site.limit", float64(10), false)
	wantInstance(t, a.admin, "site.open", true, true)

	if n := a.settingChanges(t); n != 4 {
		t.Errorf("recorded changes = %d, want 4", n)
	}
}

func TestAGroupOfInstanceSettingsIsRefusedAsAWhole(t *testing.T) {
	t.Parallel()

	const leaked = "this-text-must-not-be-echoed"

	a := newInstanceAdministration(t)
	good := change("site.title", "Hello")

	for name, tt := range map[string]struct {
		change map[string]any
		status int
		code   string
		fields []string
	}{
		"a value that does not fit": {change("site.open", leaked), 422, "invalid_setting", []string{"site.open"}},
		"a number too large to be exact": {
			change("site.limit", json.RawMessage(`9007199254740993`)), 422, "invalid_setting", []string{"site.limit"},
		},
		"a secret":            {change("site.hook", instanceSecret), 422, "invalid_setting", []string{"site.hook"}},
		"a key named twice":   {change("site.title", "Bye"), 422, "invalid_setting", []string{"site.title"}},
		"an unknown key":      {change("nothing.here", "x"), 404, "not_found", nil},
		"a user's setting":    {change("ui.name", "x"), 404, "not_found", nil},
		"a key of an object":  {change("hook.example.url", "x"), 404, "not_found", nil},
		"a reset of such one": {change("hook.example.url", nil), 404, "not_found", nil},
	} {
		p := wantProblem(t, putGroup(a.admin, good, tt.change), tt.status, tt.code)

		fields := make([]string, 0, len(p.Errors))
		for _, field := range p.Errors {
			fields = append(fields, field.Field)

			if strings.Contains(field.Message, leaked) || strings.Contains(field.Message, instanceSecret) {
				t.Errorf("%s: the problem echoes the value: %q", name, field.Message)
			}
		}

		if !slices.Equal(fields, tt.fields) { // nil and empty are equal
			t.Errorf("%s: fields = %v, want %v", name, fields, tt.fields)
		}
	}

	if n := a.f.count(t, "SELECT count(*) FROM settings"); n != 0 {
		t.Errorf("stored settings = %d, want none", n)
	}

	if n := a.settingChanges(t); n != 0 {
		t.Errorf("recorded changes = %d, want none", n)
	}
}

func TestPutAnInstanceSettingRefusesWhatDoesNotFit(t *testing.T) {
	t.Parallel()

	a := newInstanceAdministration(t)

	p := wantProblem(t, putInstance(a.admin, "site.limit", 51), http.StatusUnprocessableEntity, "invalid_setting")
	if len(p.Errors) != 1 || p.Errors[0].Field != "value" || p.Errors[0].Message != "Above the maximum of 50." {
		t.Errorf("errors = %+v, want the maximum on value", p.Errors)
	}

	for _, key := range []string{"nothing.here", "ui.name"} {
		wantProblem(t, putInstance(a.admin, key, "x"), http.StatusNotFound, "not_found")
		wantProblem(t, resetInstance(a.admin, key), http.StatusNotFound, "not_found")
	}
}

// The client secret of a provider is changed with its provider only, however its key is written.
func TestTheClientSecretOfAProviderIsNoInstanceSettingHere(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)

	const key = "oidc." + corpSlug + ".client_secret"

	stored := func() string {
		var row string

		err := w.pool.QueryRow(t.Context(),
			"SELECT concat_ws(' ', key, encode(ciphertext, 'hex'), updated_at) FROM settings WHERE key = $1", key,
		).Scan(&row)
		if err != nil {
			t.Fatalf("reading the stored secret: %v", err)
		}

		return row
	}
	before := stored()

	if _, body := instanceList(t, w.admin); strings.Contains(body, "client_secret") {
		t.Errorf("the list holds the client secret: %s", body)
	}

	for _, written := range []string{key, "oidc." + corpSlug + ".client%5Fsecret", "oidc.nobody.client_secret"} {
		wantProblem(t, putInstance(w.admin, written, "another"), http.StatusNotFound, "not_found")
		wantProblem(t, resetInstance(w.admin, written), http.StatusNotFound, "not_found")
	}

	wantProblem(t, putGroup(w.admin, change(key, "another")), http.StatusNotFound, "not_found")
	wantProblem(t, putGroup(w.admin, change(key, nil)), http.StatusNotFound, "not_found")

	if after := stored(); after != before {
		t.Errorf("the client secret changed: %s, was %s", after, before)
	}
}

// passwordSignInState returns what the administrator c is told about password sign-in.
func passwordSignInState(t *testing.T, c *testutil.Contract) (enabled bool, refusal string, without int) {
	t.Helper()

	resp := c.Get(passwordSignInPath)
	wantStatus(t, resp, http.StatusOK)

	var got struct {
		Enabled bool    `json:"enabled"`
		Refusal *string `json:"refusal"`
		Without int     `json:"users_without_identity"`
	}
	decodeBody(t, resp, &got)

	if got.Refusal != nil {
		refusal = *got.Refusal
	}

	return got.Enabled, refusal, got.Without
}

// optionsSay returns whether the sign-in options of a signed-out browser offer password sign-in.
func optionsSay(t *testing.T, c *testutil.Contract) bool {
	t.Helper()

	resp := c.Get("/api/v1/auth/options")
	wantStatus(t, resp, http.StatusOK)

	var got struct {
		PasswordSignIn bool `json:"password_sign_in"`
	}
	decodeBody(t, resp, &got)

	return got.PasswordSignIn
}

// turningOff are the ways an operation can turn password sign-in off.
func turningOff(c *testutil.Contract) map[string]func() *http.Response {
	return map[string]func() *http.Response{
		"set": func() *http.Response { return putInstance(c, settings.PasswordSignInKey, false) },
		"set several": func() *http.Response {
			return putGroup(c, change(settings.PasswordSignInKey, false))
		},
	}
}

func TestPasswordSignInIsNotTurnedOffWithoutAnotherWayIn(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)

	refusedBy := func(code string) {
		t.Helper()

		if enabled, refusal, _ := passwordSignInState(t, w.admin); !enabled || refusal != code {
			t.Errorf("state = %t, %q; want on, refused as %q", enabled, refusal, code)
		}

		for name, turnOff := range turningOff(w.admin) {
			if p := wantProblem(t, turnOff(), http.StatusConflict, code); p.Detail == "" {
				t.Errorf("%s: the refusal does not explain itself", name)
			}
		}

		if !optionsSay(t, w.browser(t)) {
			t.Error("password sign-in is off after a refusal")
		}
	}

	refusedBy("no_enabled_provider")

	w.corp(t)
	member := w.member(t, memberEmail)
	requireRedirect(t, w.run(t, member, "intent=link"), "/settings/identities")

	// Somebody else's identity does not let the administrator back in.
	refusedBy("admin_identity_required")

	// Bringing the default back is never refused.
	wantStatus(t, resetInstance(w.admin, settings.PasswordSignInKey), http.StatusNoContent)
	wantStatus(t, putGroup(w.admin, change(settings.PasswordSignInKey, nil)), http.StatusOK)

	recorded := w.count(t, "SELECT count(*) FROM security_events WHERE detail->>'key' = 'auth.password_sign_in'")
	if recorded != 0 {
		t.Errorf("recorded changes of the switch = %d, want none", recorded)
	}
}

// The way through a provider alone, from the link to password sign-in off and on again.
func TestAnAdministratorTurnsPasswordSignInOffAndOnAgain(t *testing.T) {
	t.Parallel()

	w := newOIDCWorld(t)
	w.corp(t)
	member := w.member(t, memberEmail)
	requireRedirect(t, w.run(t, w.admin, "intent=link"), "/settings/identities")

	if enabled, refusal, without := passwordSignInState(t, w.admin); !enabled || refusal != "" || without != 1 {
		t.Errorf("state = %t, %q, %d; want on, not refused, one user without another way", enabled, refusal, without)
	}

	switches := []func() *http.Response{
		func() *http.Response { return resetInstance(w.admin, settings.PasswordSignInKey) },
		func() *http.Response { return putInstance(w.admin, settings.PasswordSignInKey, true) },
		func() *http.Response { return putGroup(w.admin, change(settings.PasswordSignInKey, nil)) },
	}

	for _, turnOn := range switches {
		wantStatus(t, putInstance(w.admin, settings.PasswordSignInKey, false), http.StatusOK)
		w.wantPasswordSignInOff(t)

		// The sessions that exist stay.
		wantStatus(t, member.Get("/api/v1/me"), http.StatusOK)

		resp := turnOn()
		if resp.StatusCode >= http.StatusMultipleChoices {
			t.Fatalf("turning it on: status = %d, %s", resp.StatusCode, readBody(t, resp))
		}

		again := w.browser(t)
		if !optionsSay(t, again) {
			t.Error("the options do not offer password sign-in after it was turned on")
		}

		wantStatus(t, signIn(again, adminEmail, goodPassword), http.StatusNoContent)
	}
}

// wantPasswordSignInOff checks that password sign-in is off: not offered and refused, while the administrator signs in
// through the provider.
func (w *oidcWorld) wantPasswordSignInOff(t *testing.T) {
	t.Helper()

	visitor := w.browser(t)
	if optionsSay(t, visitor) {
		t.Error("the options offer password sign-in while it is off")
	}

	wantProblem(t, signIn(visitor, adminEmail, goodPassword), http.StatusForbidden, "password_sign_in_off")

	if enabled, _, _ := passwordSignInState(t, w.admin); enabled {
		t.Error("the state says password sign-in is on while it is off")
	}

	throughProvider := w.browser(t)
	requireRedirect(t, w.run(t, throughProvider, "intent=signin"), "/")
	requireSignedInAs(t, throughProvider, adminEmail)
}
