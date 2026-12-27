package httpapi_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/config"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// The tests in this file prove the operations of a user's own settings: 001/FR-045, 001/FR-046, 001/FR-047.

const (
	settingsPath = "/api/v1/me/settings"
	// settingSecret is a made-up value of a secret setting; it protects nothing.
	settingSecret = "made-up-setting-secret-31c7"
)

// userSettings are made-up declarations: of each type for a user, one that belongs to the service, and one of the
// instance. The key of an authenticator app is declared as the service does.
func userSettings() []settings.Declaration {
	return []settings.Declaration{
		{Key: "ui.name", Scope: settings.ScopeUser, Type: settings.TypeString, MaxLength: 20},
		{Key: "ui.verbose", Scope: settings.ScopeUser, Type: settings.TypeBoolean, Default: false},
		{Key: "ui.size", Scope: settings.ScopeUser, Type: settings.TypeInteger, Maximum: 9},
		{
			Key: "ui.density", Scope: settings.ScopeUser, Type: settings.TypeChoice,
			Choices: []string{"compact", "cozy"}, Default: "cozy",
		},
		{Key: "ui.token", Scope: settings.ScopeUser, Type: settings.TypeSecret},
		{Key: "ui.vault", Scope: settings.ScopeUser, Type: settings.TypeSecret, Internal: true},
		{Key: "site.title", Scope: settings.ScopeInstance, Type: settings.TypeString},
		{Key: settings.AuthenticatorKeyKey, Scope: settings.ScopeUser, Type: settings.TypeSecret, Internal: true},
		{Key: settings.PasswordSignInKey, Scope: settings.ScopeInstance, Type: settings.TypeBoolean, Default: true},
	}
}

// settingsService returns a settings service on the fixture's database that serves [userSettings].
func (f *accountsFixture) settingsService(t *testing.T) *settings.Service {
	t.Helper()

	testutil.RegisterSecret(t, settingSecret)

	registry, err := settings.NewRegistry(userSettings()...)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return settings.NewService(settings.Config{
		DB: store.NewDB(f.pool), Registry: registry, Keyring: newKeyring(t), Clock: f.clock,
	})
}

// newKeyring returns a keyring with one made-up key, the same each time.
func newKeyring(t *testing.T) *secrets.Keyring {
	t.Helper()

	key := sha256.Sum256([]byte("k1"))
	keys := []config.EncryptionKey{{ID: "k1", Key: key[:]}}
	testutil.RegisterEncryptionKeys(t, keys...)

	keyring, err := secrets.NewKeyring(keys, clock.RealRandom{})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	return keyring
}

func putSetting(c *testutil.Contract, key string, value any) *http.Response {
	return c.JSON(http.MethodPut, settingsPath+"/"+key, map[string]any{"value": value})
}

func deleteSetting(c *testutil.Contract, key string) *http.Response {
	return c.JSON(http.MethodDelete, settingsPath+"/"+key, nil)
}

// listSettings returns the settings that c lists, by key, and the text of the answer.
func listSettings(t *testing.T, c *testutil.Contract) (map[string]map[string]any, string) {
	t.Helper()

	resp := c.Get(settingsPath)
	wantStatus(t, resp, http.StatusOK)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the list: %v", err)
	}

	var list []map[string]any
	if err = json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}

	byKey := map[string]map[string]any{}
	for _, entry := range list {
		key, _ := entry["key"].(string)
		byKey[key] = entry
	}

	return byKey, string(body)
}

// wantSetting checks that entry has exactly the members of want.
func wantSetting(t *testing.T, entry, want map[string]any) {
	t.Helper()

	got, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}

	wanted, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}

	if !bytes.Equal(got, wanted) {
		t.Errorf("setting = %s, want %s", got, wanted)
	}
}

func TestListMySettingsShowsTheDeclaredUserSettings(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	list, _ := listSettings(t, a.admin)

	// Neither the internal one nor the instance's.
	want := []string{"ui.density", "ui.name", "ui.size", "ui.token", "ui.verbose"}
	if got := slices.Sorted(maps.Keys(list)); !slices.Equal(got, want) {
		t.Fatalf("listed %v, want %v", got, want)
	}

	wantSetting(t, list["ui.density"], map[string]any{
		"key": "ui.density", "type": "choice", "secret": false, "set": false, "updated_at": nil,
		"value": "cozy", "default": "cozy", "choices": []string{"compact", "cozy"},
	})
	wantSetting(t, list["ui.size"], map[string]any{
		"key": "ui.size", "type": "integer", "secret": false, "set": false, "updated_at": nil,
		"minimum": 0, "maximum": 9,
	})
	wantSetting(t, list["ui.token"], map[string]any{
		"key": "ui.token", "type": "secret", "secret": true, "set": false, "updated_at": nil,
	})
}

// wantStored checks that c lists the setting key with value, stored or by default.
func wantStored(t *testing.T, c *testutil.Contract, key string, value any, set bool) {
	t.Helper()

	list, _ := listSettings(t, c)
	if entry := list[key]; !reflect.DeepEqual(entry["value"], value) || !reflect.DeepEqual(entry["set"], set) {
		t.Errorf("%s = %v, want value %v, set %t", key, entry, value, set)
	}
}

func TestPutAndDeleteMySettingAreOnesOwnAlone(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)
	member, _ := a.join(t, "grace@example.com")
	a.f.clock.Advance(time.Hour)

	resp := putSetting(member, "ui.verbose", true)
	wantStatus(t, resp, http.StatusOK)

	var stored map[string]any
	decodeBody(t, resp, &stored)

	wantSetting(t, stored, map[string]any{
		"key": "ui.verbose", "type": "boolean", "secret": false, "set": true, "value": true, "default": false,
		"updated_at": startedAt().Add(time.Hour),
	})

	wantStored(t, a.admin, "ui.verbose", false, false)

	// Removing one's own stored value, which the other has none of, leaves the other's alone.
	wantStatus(t, deleteSetting(a.admin, "ui.verbose"), http.StatusNoContent)

	wantStored(t, member, "ui.verbose", true, true)

	wantStatus(t, deleteSetting(member, "ui.verbose"), http.StatusNoContent)

	wantStored(t, member, "ui.verbose", false, false)
}

func TestASecretSettingIsNeverShown(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	resp := putSetting(a.admin, "ui.token", settingSecret)
	wantStatus(t, resp, http.StatusOK)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading: %v", err)
	}

	list, listBody := listSettings(t, a.admin)

	if strings.Contains(string(body), settingSecret) || strings.Contains(listBody, settingSecret) ||
		a.h.logs.Contains(settingSecret) {
		t.Error("the secret is shown or logged")
	}

	entry := list["ui.token"]
	if !reflect.DeepEqual(entry["set"], true) || entry["value"] != nil || entry["updated_at"] == nil {
		t.Errorf("ui.token = %v, want it set, without a value", entry)
	}
}

// A setting of the service or of the instance does not exist for a user, the administrator included.
func TestAKeyThatIsNoSettingOfAUserDoesNotExist(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	for _, key := range []string{"ui.unknown", "ui.vault", "site.title"} {
		wantProblem(t, putSetting(a.admin, key, "value"), http.StatusNotFound, "not_found")
		wantProblem(t, deleteSetting(a.admin, key), http.StatusNotFound, "not_found")
	}

	if n := a.f.count(t, "SELECT count(*) FROM settings"); n != 0 {
		t.Errorf("stored settings = %d, want none", n)
	}
}

func TestPutMySettingRefusesAValueThatDoesNotFit(t *testing.T) {
	t.Parallel()

	a := newAdministration(t)

	for _, tt := range []struct{ key, raw, message string }{
		{"ui.name", `42`, "Expected a string."},
		{"ui.name", `"` + strings.Repeat("g", 21) + `"`, "Longer than 20 characters."},
		{"ui.verbose", `"yes"`, "Expected true or false."},
		{"ui.density", `"roomy"`, "Not one of compact, cozy."},
		// Beyond 2^53 a decoded number cannot be told from its neighbours.
		{"ui.size", `9007199254740993`, "Number too large to be exact."},
	} {
		resp := putSetting(a.admin, tt.key, json.RawMessage(tt.raw))
		p := wantProblem(t, resp, http.StatusUnprocessableEntity, "invalid_setting")

		if len(p.Errors) != 1 || p.Errors[0].Field != "value" || p.Errors[0].Message != tt.message {
			t.Errorf("%s = %s: errors = %+v, want %q on value", tt.key, tt.raw, p.Errors, tt.message)
		}
	}

	for _, body := range []string{`{}`, `{"value":"a","extra":1}`} {
		wantProblem(t, rawRequest(a.admin, http.MethodPut, settingsPath+"/ui.name", body),
			http.StatusBadRequest, "invalid_request")
	}

	wantProblem(t, rawRequest(a.admin, http.MethodPut, settingsPath+"/UI.name", `{"value":"a"}`),
		http.StatusBadRequest, "invalid_request")

	if n := a.f.count(t, "SELECT count(*) FROM settings"); n != 0 {
		t.Errorf("stored settings = %d, want none", n)
	}
}
