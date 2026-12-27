package settings_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/settings"
)

// testRegistry is a registry of made-up keys of both scopes (001/FR-045). The settings the service declares are
// compared with their list further down; these cover what a later declaration may ask for.
func testRegistry(t *testing.T) *settings.Registry {
	t.Helper()

	registry, err := settings.NewRegistry(
		settings.Declaration{
			Key:       "ui.title",
			Scope:     settings.ScopeInstance,
			Type:      settings.TypeString,
			Default:   "Apply",
			MaxLength: 10,
		},
		settings.Declaration{Key: "ui.verbose", Scope: settings.ScopeUser, Type: settings.TypeBoolean, Default: false},
		settings.Declaration{
			Key:     "ui.theme",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeString,
			Default: "auto",
			Check:   oneOfTheThemes,
		},
		settings.Declaration{Key: "ui.token", Scope: settings.ScopeUser, Type: settings.TypeSecret},
		settings.Declaration{Key: "ui.hook", Scope: settings.ScopeInstance, Type: settings.TypeSecret},
		settings.Declaration{Key: "ui.title", Scope: settings.ScopeUser, Type: settings.TypeString},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return registry
}

// oneOfTheThemes is the check of ui.theme: a text with a form of its own.
func oneOfTheThemes(text string) error {
	if text != "auto" && text != "dark" && text != "light" {
		return errors.New("not one of auto, dark, light")
	}

	return nil
}

func TestLookupFindsADeclarationByScopeAndKey(t *testing.T) {
	t.Parallel()

	registry := testRegistry(t)

	decl, found := registry.Lookup(settings.ScopeInstance, "ui.title")
	if !found || decl.Key != "ui.title" || decl.Scope != settings.ScopeInstance || decl.Type != settings.TypeString {
		t.Fatalf("Lookup(instance, ui.title) = %+v, %v", decl, found)
	}

	if def, ok := decl.Default.(string); !ok || def != "Apply" {
		t.Errorf("default = %#v, want the string Apply", decl.Default)
	}

	// The same key may be declared in both scopes, independently.
	user, found := registry.Lookup(settings.ScopeUser, "ui.title")
	if !found || user.Default != nil {
		t.Errorf("Lookup(user, ui.title) = %+v, %v; want the user declaration without a default", user, found)
	}
}

func TestLookupFindsNothingUndeclared(t *testing.T) {
	t.Parallel()

	registry := testRegistry(t)

	for _, miss := range []struct {
		scope settings.Scope
		key   string
	}{
		{settings.ScopeUser, "ui.hook"},     // declared for the instance only
		{settings.ScopeInstance, "ui.nope"}, // not declared
		{"team", "ui.title"},                // not a scope
		{settings.ScopeInstance, ""},
	} {
		if decl, ok := registry.Lookup(miss.scope, miss.key); ok {
			t.Errorf("Lookup(%q, %q) = %+v, want no declaration", miss.scope, miss.key, decl)
		}
	}
}

func TestSecretFlagFollowsTheType(t *testing.T) {
	t.Parallel()

	registry := testRegistry(t)

	for key, want := range map[string]bool{"ui.token": true, "ui.theme": false, "ui.verbose": false} {
		decl, ok := registry.Lookup(settings.ScopeUser, key)
		if !ok {
			t.Fatalf("%s is not declared", key)
		}

		if decl.Secret() != want {
			t.Errorf("%s: Secret() = %v, want %v", key, decl.Secret(), want)
		}
	}
}

func TestListReturnsOneScopeSortedByKey(t *testing.T) {
	t.Parallel()

	registry := testRegistry(t)

	keys := func(scope settings.Scope) []string {
		out := make([]string, 0, 4)
		for _, decl := range registry.List(scope) {
			if decl.Scope != scope {
				t.Errorf("List(%s) returned %s/%s", scope, decl.Scope, decl.Key)
			}

			out = append(out, decl.Key)
		}

		return out
	}

	wantInstance := []string{"ui.hook", "ui.title"}
	if got := keys(settings.ScopeInstance); !slices.Equal(got, wantInstance) {
		t.Errorf("instance keys = %v, want %v", got, wantInstance)
	}

	wantUser := []string{"ui.theme", "ui.title", "ui.token", "ui.verbose"}
	if got := keys(settings.ScopeUser); !slices.Equal(got, wantUser) {
		t.Errorf("user keys = %v, want %v", got, wantUser)
	}

	if got := registry.List("team"); len(got) != 0 {
		t.Errorf("List(team) = %v, want nothing", got)
	}
}

func TestAnEmptyRegistryIsUsable(t *testing.T) {
	t.Parallel()

	registry, err := settings.NewRegistry()
	if err != nil {
		t.Fatalf("NewRegistry(): %v", err)
	}

	if _, ok := registry.Lookup(settings.ScopeUser, "a"); ok {
		t.Error("an empty registry declares a key")
	}

	if got := registry.List(settings.ScopeInstance); got == nil || len(got) != 0 {
		t.Errorf("List on an empty registry = %#v, want an empty, non-nil slice", got)
	}

	if got := settings.Default().List(settings.ScopeUser); got == nil {
		t.Error("Default().List returned nil, want a slice")
	}
}

func TestTheRegistryCannotBeChangedAfterConstruction(t *testing.T) {
	t.Parallel()

	input := []settings.Declaration{
		{Key: "k.text", Scope: settings.ScopeUser, Type: settings.TypeString, Default: "a"},
		{Key: "k.flag", Scope: settings.ScopeUser, Type: settings.TypeBoolean},
	}

	registry, err := settings.NewRegistry(input...)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	// Changing what was passed in, or what was handed out, must not reach the registry.
	input[0].Key = "k.other"

	list := registry.List(settings.ScopeUser)
	list[1].Key = "k.renamed"

	if decl, ok := registry.Lookup(settings.ScopeUser, "k.text"); !ok || decl.Default != "a" {
		t.Errorf("k.text after outside changes = %+v, %v; want it as declared", decl, ok)
	}

	if _, ok := registry.Lookup(settings.ScopeUser, "k.renamed"); ok {
		t.Error("a renamed copy reached the registry")
	}

	if _, ok := registry.Lookup(settings.ScopeUser, "k.other"); ok {
		t.Error("a renamed input reached the registry")
	}
}

func TestNewRegistryRejectsInvalidDeclarations(t *testing.T) {
	t.Parallel()

	tests := map[string]settings.Declaration{
		"empty key":             {Key: "", Scope: settings.ScopeUser, Type: settings.TypeString},
		"key with a space":      {Key: "a b", Scope: settings.ScopeUser, Type: settings.TypeString},
		"upper case key":        {Key: "A", Scope: settings.ScopeUser, Type: settings.TypeString},
		"key beyond 100":        {Key: strings.Repeat("a", 101), Scope: settings.ScopeUser, Type: settings.TypeString},
		"unknown scope":         {Key: "a", Scope: "team", Type: settings.TypeString},
		"unknown type":          {Key: "a", Scope: settings.ScopeUser, Type: "float"},
		"default of wrong type": {Key: "a", Scope: settings.ScopeUser, Type: settings.TypeString, Default: 3},
		"default over limit": {
			Key:       "a",
			Scope:     settings.ScopeUser,
			Type:      settings.TypeString,
			Default:   "abcd",
			MaxLength: 3,
		},
		"negative max length": {
			Key:       "a",
			Scope:     settings.ScopeUser,
			Type:      settings.TypeString,
			MaxLength: -1,
		},
		"max length on a boolean": {
			Key:       "a",
			Scope:     settings.ScopeUser,
			Type:      settings.TypeBoolean,
			MaxLength: 3,
		},
		"secret with a default": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeSecret,
			Default: "hunter2",
		},
		"a default that is no JSON value": {
			Key: "a", Scope: settings.ScopeUser, Type: settings.TypeString, Default: make(chan int),
		},
		"an integer with a minimum above its maximum": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeInteger,
			Minimum: 5,
			Maximum: 4,
		},
		"an integer without limits": {Key: "a", Scope: settings.ScopeUser, Type: settings.TypeInteger},
		"an integer default below its minimum": {
			Key: "a", Scope: settings.ScopeUser, Type: settings.TypeInteger, Minimum: 5, Maximum: 9, Default: 4,
		},
		"an integer default above its maximum": {
			Key: "a", Scope: settings.ScopeUser, Type: settings.TypeInteger, Minimum: 1, Maximum: 5, Default: 6,
		},
		"an integer default with a fraction": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeInteger,
			Default: 1.5,
		},
		"an integer default that is a string": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeInteger,
			Default: "1",
		},
		"an integer with choices": {
			Key: "a", Scope: settings.ScopeUser, Type: settings.TypeInteger, Choices: []string{"a"},
		},
		"a minimum on a string": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeString,
			Minimum: 1,
		},
		"a maximum on a boolean": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeBoolean,
			Maximum: 1,
		},
		"a minimum on a choice": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeChoice,
			Choices: []string{"a"},
			Minimum: 1,
		},
		"a max length on an integer": {Key: "a", Scope: settings.ScopeUser, Type: settings.TypeInteger, MaxLength: 3},
		"a check on a choice": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeChoice,
			Choices: []string{"a"},
			Check:   oneOfTheThemes,
		},
		"choices on a string": {
			Key:     "a",
			Scope:   settings.ScopeUser,
			Type:    settings.TypeString,
			Choices: []string{"a"},
		},
		"a choice without choices": {Key: "a", Scope: settings.ScopeUser, Type: settings.TypeChoice},
		"a choice with an empty choice": {
			Key: "a", Scope: settings.ScopeUser, Type: settings.TypeChoice, Choices: []string{"a", ""},
		},
		"a choice with a duplicate": {
			Key: "a", Scope: settings.ScopeUser, Type: settings.TypeChoice, Choices: []string{"a", "b", "a"},
		},
		"a choice default outside the choices": {
			Key: "a", Scope: settings.ScopeUser, Type: settings.TypeChoice, Choices: []string{"a", "b"}, Default: "c",
		},
		"a choice default that is a number": {
			Key: "a", Scope: settings.ScopeUser, Type: settings.TypeChoice, Choices: []string{"1"}, Default: 1,
		},
	}

	for name, decl := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			registry, err := settings.NewRegistry(decl)
			if !errors.Is(err, settings.ErrInvalidDeclaration) {
				t.Fatalf("NewRegistry error = %v, want ErrInvalidDeclaration", err)
			}

			if registry != nil {
				t.Error("a registry was returned with the error")
			}
		})
	}
}

func TestNewRegistryRejectsADuplicateKeyInOneScope(t *testing.T) {
	t.Parallel()

	_, err := settings.NewRegistry(
		settings.Declaration{Key: "a.b", Scope: settings.ScopeUser, Type: settings.TypeString},
		settings.Declaration{Key: "a.b", Scope: settings.ScopeUser, Type: settings.TypeBoolean},
	)
	if !errors.Is(err, settings.ErrInvalidDeclaration) || !strings.Contains(err.Error(), "a.b") {
		t.Errorf("NewRegistry error = %v, want ErrInvalidDeclaration naming a.b", err)
	}
}

func TestValidateAcceptsValuesOfTheDeclaredType(t *testing.T) {
	t.Parallel()

	registry := testRegistry(t)

	tests := []struct {
		scope settings.Scope
		key   string
		raw   string
		want  any
	}{
		{settings.ScopeInstance, "ui.title", `"Hello"`, "Hello"},
		{settings.ScopeInstance, "ui.title", `""`, ""},
		{settings.ScopeInstance, "ui.title", `"` + strings.Repeat("é", 10) + `"`, strings.Repeat("é", 10)},
		{settings.ScopeUser, "ui.title", `"` + strings.Repeat("x", 4096) + `"`, strings.Repeat("x", 4096)},
		{settings.ScopeUser, "ui.verbose", `true`, true},
		{settings.ScopeUser, "ui.verbose", `false`, false},
		{settings.ScopeUser, "ui.theme", `"dark"`, "dark"},
		{settings.ScopeUser, "ui.token", `"s3cret"`, "s3cret"},
	}

	for _, tc := range tests {
		decl, ok := registry.Lookup(tc.scope, tc.key)
		if !ok {
			t.Fatalf("%s is not declared", tc.key)
		}

		got, err := decl.Validate(json.RawMessage(tc.raw))
		if err != nil || got != tc.want {
			t.Errorf("%s.Validate(%.40s) = %#v, %v; want %#v", tc.key, tc.raw, got, err, tc.want)
		}
	}
}

// limitsRegistry declares an integer with both limits and a choice.
func limitsRegistry(t *testing.T) *settings.Registry {
	t.Helper()

	registry, err := settings.NewRegistry(
		settings.Declaration{
			Key: "n.bounded", Scope: settings.ScopeInstance, Type: settings.TypeInteger,
			Minimum: -5, Maximum: 100, Default: 7,
		},
		settings.Declaration{
			Key: "n.mode", Scope: settings.ScopeInstance, Type: settings.TypeChoice,
			Choices: []string{"fast", "slow", "off"}, Default: "slow",
		},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return registry
}

func TestValidateAcceptsWholeNumbersAndChoices(t *testing.T) {
	t.Parallel()

	registry := limitsRegistry(t)

	tests := []struct {
		key  string
		raw  string
		want any
	}{
		{"n.bounded", `7`, int64(7)},
		{"n.bounded", `-5`, int64(-5)},
		{"n.bounded", `100`, int64(100)},
		{"n.bounded", ` 42 `, int64(42)},
		{"n.bounded", `-0`, int64(0)},
		{"n.mode", `"fast"`, "fast"},
		{"n.mode", `"off"`, "off"},
	}

	for _, tc := range tests {
		decl, _ := registry.Lookup(settings.ScopeInstance, tc.key)

		got, err := decl.Validate(json.RawMessage(tc.raw))
		if err != nil || got != tc.want {
			t.Errorf("%s.Validate(%s) = %#v, %v; want %#v", tc.key, tc.raw, got, err, tc.want)
		}
	}
}

func TestValidateRefusesWholeNumbersAndChoicesThatDoNotFitAndNamesTheLimit(t *testing.T) {
	t.Parallel()

	registry := limitsRegistry(t)

	tests := []struct {
		key    string
		raw    string
		reason string
	}{
		{"n.bounded", `-6`, "below the minimum of -5"},
		{"n.bounded", `101`, "above the maximum of 100"},
		{"n.bounded", `9223372036854775808`, "expected a whole number"},
		{"n.bounded", `-9223372036854775809`, "expected a whole number"},
		{"n.bounded", `1e400`, "expected a whole number"},
		{"n.bounded", `1.5`, "expected a whole number"},
		{"n.bounded", `5.0`, "expected a whole number"},
		{"n.bounded", `1e1`, "expected a whole number"},
		{"n.bounded", `2.5e1`, "expected a whole number"},
		{"n.bounded", `1e-1`, "expected a whole number"},
		{"n.bounded", `15e-1`, "expected a whole number"},
		{"n.bounded", `"7"`, "expected a whole number"},
		{"n.bounded", `null`, "expected a whole number"},
		{"n.bounded", `true`, "expected a whole number"},
		{"n.bounded", `[7]`, "expected a whole number"},
		{"n.mode", `"medium"`, "not one of fast, slow, off"},
		{"n.mode", `"Fast"`, "not one of fast, slow, off"},
		{"n.mode", `""`, "not one of fast, slow, off"},
		{"n.mode", `1`, "expected a string"},
		{"n.mode", `null`, "expected a string"},
	}

	for _, tc := range tests {
		decl, _ := registry.Lookup(settings.ScopeInstance, tc.key)

		got, err := decl.Validate(json.RawMessage(tc.raw))

		refused, ok := errors.AsType[*settings.InvalidValueError](err)
		if !ok || got != nil || refused.Reason != tc.reason {
			t.Errorf("%s.Validate(%s) = %#v, %v; want the reason %q", tc.key, tc.raw, got, err, tc.reason)
		}
	}
}

func TestChoicesAreCopiedIntoTheRegistry(t *testing.T) {
	t.Parallel()

	choices := []string{"a", "b"}

	registry, err := settings.NewRegistry(
		settings.Declaration{Key: "c", Scope: settings.ScopeUser, Type: settings.TypeChoice, Choices: choices},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	choices[0] = "z"

	registry.List(settings.ScopeUser)[0].Choices[1] = "y"

	choice, _ := registry.Lookup(settings.ScopeUser, "c")

	if !slices.Equal(choice.Choices, []string{"a", "b"}) {
		t.Errorf("declared %v after outside changes, want [a b]", choice.Choices)
	}
}

func TestValidateRejectsValuesThatDoNotFitTheDeclaration(t *testing.T) {
	t.Parallel()

	registry := testRegistry(t)

	tests := []struct {
		scope settings.Scope
		key   string
		raw   string
	}{
		{settings.ScopeInstance, "ui.title", `"` + strings.Repeat("x", 11) + `"`}, // over the declared length
		{settings.ScopeInstance, "ui.title", `"` + strings.Repeat("é", 11) + `"`}, // length counts characters
		{settings.ScopeUser, "ui.title", `"` + strings.Repeat("x", 4097) + `"`},   // over the default length
		{settings.ScopeInstance, "ui.title", `5`},
		{settings.ScopeInstance, "ui.title", `null`},
		{settings.ScopeInstance, "ui.title", `["a"]`},
		{settings.ScopeInstance, "ui.title", `"a\u0000b"`}, // PostgreSQL's jsonb cannot hold U+0000
		{settings.ScopeUser, "ui.verbose", `"true"`},
		{settings.ScopeUser, "ui.verbose", `1`},
		{settings.ScopeUser, "ui.theme", `"blue"`},
		{settings.ScopeUser, "ui.theme", `"Dark"`},
		{settings.ScopeUser, "ui.theme", `true`},
		{settings.ScopeUser, "ui.token", `""`}, // an empty secret is a removal, which has its own operation
		{settings.ScopeUser, "ui.token", `7`},
		{settings.ScopeUser, "ui.token", `null`},
		{settings.ScopeUser, "ui.token", `"a" "b"`},
		{settings.ScopeUser, "ui.token", ``},
		{settings.ScopeUser, "ui.token", `{`},
	}

	for _, tc := range tests {
		decl, ok := registry.Lookup(tc.scope, tc.key)
		if !ok {
			t.Fatalf("%s is not declared", tc.key)
		}

		got, err := decl.Validate(json.RawMessage(tc.raw))
		if !errors.Is(err, settings.ErrInvalidValue) {
			t.Errorf("%s.Validate(%.40s) = %#v, %v; want ErrInvalidValue", tc.key, tc.raw, got, err)
		}

		refused, ok := errors.AsType[*settings.InvalidValueError](err)
		if !ok || refused.Reason == "" {
			t.Errorf("%s.Validate(%.40s) = %v; want an InvalidValueError with a reason", tc.key, tc.raw, err)
		}

		if got != nil {
			t.Errorf("%s.Validate(%.40s) returned the value %#v with an error", tc.key, tc.raw, got)
		}
	}
}

func TestValidateRefusesEveryValueOfADeclarationWithoutAKnownType(t *testing.T) {
	t.Parallel()

	// Only a declaration that did not pass through NewRegistry can have no known type.
	got, err := settings.Declaration{}.Validate(json.RawMessage(`"a"`))
	if !errors.Is(err, settings.ErrInvalidValue) || got != nil {
		t.Errorf("Validate = %#v, %v; want ErrInvalidValue", got, err)
	}
}

func TestValidationErrorsNeverQuoteTheValue(t *testing.T) {
	t.Parallel()

	text, limits := testRegistry(t), limitsRegistry(t)
	long := `"` + strings.Repeat("hunter2", 700) + `"`

	tests := []struct {
		registry *settings.Registry
		scope    settings.Scope
		key      string
		raw      string
		value    string
	}{
		{text, settings.ScopeUser, "ui.token", long, "hunter2"},
		{text, settings.ScopeUser, "ui.theme", long, "hunter2"},
		{text, settings.ScopeUser, "ui.theme", `"hunter2"`, "hunter2"},
		{text, settings.ScopeUser, "ui.verbose", `"hunter2"`, "hunter2"},
		{text, settings.ScopeUser, "ui.token", `{"hunter2":1}`, "hunter2"},
		{text, settings.ScopeUser, "ui.token", `hunter2`, "hunter2"},
		{limits, settings.ScopeInstance, "n.mode", `"hunter2"`, "hunter2"},
		{limits, settings.ScopeInstance, "n.bounded", `"hunter2"`, "hunter2"},
		{limits, settings.ScopeInstance, "n.bounded", `31337`, "31337"},
		{limits, settings.ScopeInstance, "n.bounded", `-31337`, "31337"},
		{limits, settings.ScopeInstance, "n.bounded", `3.1337`, "1337"},
	}

	for _, tc := range tests {
		decl, ok := tc.registry.Lookup(tc.scope, tc.key)
		if !ok {
			t.Fatalf("%s is not declared", tc.key)
		}

		_, err := decl.Validate(json.RawMessage(tc.raw))
		if err == nil {
			t.Errorf("%s accepted %.40s", tc.key, tc.raw)
		} else if strings.Contains(err.Error(), tc.value) {
			t.Errorf("%s: the error quotes the value: %.120s", tc.key, err)
		}
	}
}

func TestDeclaredDefaultsAreTheirTypesValues(t *testing.T) {
	t.Parallel()

	registry := testRegistry(t)

	for scope, want := range map[settings.Scope]map[string]any{
		settings.ScopeInstance: {"ui.title": "Apply"},
		settings.ScopeUser:     {"ui.verbose": false, "ui.theme": "auto"},
	} {
		for key, def := range want {
			decl, _ := registry.Lookup(scope, key)

			if decl.Default != def {
				t.Errorf("%s default = %#v, want %#v", key, decl.Default, def)
			}
		}
	}
}

// patternRegistry declares one pattern key next to a static one.
func patternRegistry(t *testing.T) *settings.Registry {
	t.Helper()

	registry, err := settings.NewRegistry(
		settings.Declaration{Key: "hook.<slug>.token", Scope: settings.ScopeInstance, Type: settings.TypeSecret},
		settings.Declaration{Key: "hook.<slug>.enabled", Scope: settings.ScopeInstance, Type: settings.TypeBoolean},
		settings.Declaration{Key: "hook.default.token", Scope: settings.ScopeInstance, Type: settings.TypeString},
		settings.Declaration{Key: "ui.title", Scope: settings.ScopeInstance, Type: settings.TypeString},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	return registry
}

func TestLookupMatchesAPatternDeclaration(t *testing.T) {
	t.Parallel()

	registry := patternRegistry(t)

	for _, key := range []string{"hook.acme.token", "hook.a-1.token", "hook.-.token", "hook." + strings.Repeat("a", 40) + ".token"} {
		decl, ok := registry.Lookup(settings.ScopeInstance, key)
		if !ok || decl.Key != "hook.<slug>.token" || !decl.Secret() || decl.Scope != settings.ScopeInstance {
			t.Errorf("Lookup(instance, %q) = %+v, %v; want the secret pattern declaration", key, decl, ok)
		}
	}

	enabled, ok := registry.Lookup(settings.ScopeInstance, "hook.acme.enabled")
	if !ok || enabled.Type != settings.TypeBoolean {
		t.Errorf("Lookup(instance, hook.acme.enabled) = %+v, %v; want the boolean pattern declaration", enabled, ok)
	}

	// A static declaration wins over a pattern that also matches.
	static, ok := registry.Lookup(settings.ScopeInstance, "hook.default.token")
	if !ok || static.Type != settings.TypeString {
		t.Errorf("Lookup(instance, hook.default.token) = %+v, %v; want the static string declaration", static, ok)
	}
}

func TestLookupRefusesKeysThatDoNotFitAPattern(t *testing.T) {
	t.Parallel()

	registry := patternRegistry(t)

	for _, key := range []string{
		"hook..token",      // empty slug
		"hook.Acme.token",  // upper case
		"hook.ac_me.token", // underscore is not a slug character
		"hook.ac.me.token", // a dot is not a slug character
		"hook." + strings.Repeat("a", 41) + ".token", // too long
		"hook.acme.other",
		"hook.acme.token.extra",
		"hook.<slug>.token", // the pattern itself is not a key
		"hook.acme",
		"acme.token",
	} {
		if decl, ok := registry.Lookup(settings.ScopeInstance, key); ok {
			t.Errorf("Lookup(instance, %q) = %+v, want no declaration", key, decl)
		}
	}

	if decl, ok := registry.Lookup(settings.ScopeUser, "hook.acme.token"); ok {
		t.Errorf("Lookup(user, hook.acme.token) = %+v, want none: the pattern is declared for the instance", decl)
	}
}

func TestPatternDeclarationsAreListedApartFromStaticKeys(t *testing.T) {
	t.Parallel()

	registry := patternRegistry(t)

	static := make([]string, 0, 2)
	for _, decl := range registry.List(settings.ScopeInstance) {
		static = append(static, decl.Key)
	}

	if want := []string{"hook.default.token", "ui.title"}; !slices.Equal(static, want) {
		t.Errorf("List = %v, want %v: pattern declarations have no key of their own to list", static, want)
	}

	patterns := make([]string, 0, 2)
	for _, decl := range registry.Patterns(settings.ScopeInstance) {
		patterns = append(patterns, decl.Key)
	}

	if want := []string{"hook.<slug>.enabled", "hook.<slug>.token"}; !slices.Equal(patterns, want) {
		t.Errorf("Patterns = %v, want %v", patterns, want)
	}

	if got := registry.Patterns(settings.ScopeUser); got == nil || len(got) != 0 {
		t.Errorf("Patterns(user) = %#v, want an empty, non-nil slice", got)
	}
}

func TestNewRegistryRejectsInvalidPatterns(t *testing.T) {
	t.Parallel()

	for name, key := range map[string]string{
		"two placeholders":        "a.<slug>.<slug>",
		"placeholder inside text": "a.x<slug>.b",
		"placeholder after text":  "a.<slug>x.b",
		"only the placeholder":    "<slug>",
		"other placeholder":       "a.<name>.b",
		"unbalanced bracket":      "a.<slug.b",
		"upper case around":       "A.<slug>.b",
		"key beyond 100":          strings.Repeat("a", 60) + ".<slug>." + strings.Repeat("b", 10),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := settings.NewRegistry(
				settings.Declaration{Key: key, Scope: settings.ScopeInstance, Type: settings.TypeSecret},
			)
			if !errors.Is(err, settings.ErrInvalidDeclaration) {
				t.Errorf("NewRegistry(%q) error = %v, want ErrInvalidDeclaration", key, err)
			}
		})
	}

	_, err := settings.NewRegistry(
		settings.Declaration{Key: "a.<slug>.b", Scope: settings.ScopeUser, Type: settings.TypeString},
		settings.Declaration{Key: "a.<slug>.b", Scope: settings.ScopeUser, Type: settings.TypeBoolean},
	)
	if !errors.Is(err, settings.ErrInvalidDeclaration) {
		t.Errorf("a pattern declared twice: error = %v, want ErrInvalidDeclaration", err)
	}
}

// declared is what the list of the accounts' settings says of one setting.
type declared struct {
	key      string
	scope    settings.Scope
	kind     settings.Type
	def      any
	internal bool
}

// TestDefaultRegistryDeclaresExactlyTheSettingsOfTheAccounts proves 001/FR-048: the password sign-in switch, the
// client secret of each provider and the key of each authenticator app, and nothing else.
func TestDefaultRegistryDeclaresExactlyTheSettingsOfTheAccounts(t *testing.T) {
	t.Parallel()

	registry := settings.Default()

	var got []declared

	for _, scope := range []settings.Scope{settings.ScopeInstance, settings.ScopeUser} {
		for _, decl := range append(registry.List(scope), registry.Patterns(scope)...) {
			got = append(got, declared{decl.Key, decl.Scope, decl.Type, decl.Default, decl.Internal})
		}
	}

	want := []declared{
		{"auth.password_sign_in", settings.ScopeInstance, settings.TypeBoolean, true, false},
		{"oidc.<slug>.client_secret", settings.ScopeInstance, settings.TypeSecret, nil, false},
		{"auth.authenticator_key", settings.ScopeUser, settings.TypeSecret, nil, true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("declared settings = %+v, want %+v", got, want)
	}
}

func TestTheNamedKeysOfTheDefaultRegistryAreDeclared(t *testing.T) {
	t.Parallel()

	registry := settings.Default()

	if _, ok := registry.Lookup(settings.ScopeInstance, settings.PasswordSignInKey); !ok {
		t.Error("PasswordSignInKey is not an instance setting")
	}

	if _, ok := registry.Lookup(settings.ScopeUser, settings.AuthenticatorKeyKey); !ok {
		t.Error("AuthenticatorKeyKey is not a user setting")
	}

	decl, ok := registry.Lookup(settings.ScopeInstance, "oidc.acme.client_secret")
	if !ok || decl.Key != "oidc.<slug>.client_secret" {
		t.Errorf("Lookup(instance, oidc.acme.client_secret) = %+v, %v; want the pattern declaration", decl, ok)
	}
}

func TestACheckOfADeclarationRefusesATextWithItsReason(t *testing.T) {
	t.Parallel()

	check := func(text string) error {
		if text != "good" {
			return errors.New("not the good text")
		}

		return nil
	}

	registry, err := settings.NewRegistry(settings.Declaration{
		Key: "k.checked", Scope: settings.ScopeInstance, Type: settings.TypeString, Default: "good", MaxLength: 4,
		Check: check,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	decl, _ := registry.Lookup(settings.ScopeInstance, "k.checked")

	if got, validErr := decl.Validate(quoted(t, "good")); validErr != nil || got != "good" {
		t.Errorf("Validate(good) = %v, %v; want it accepted", got, validErr)
	}

	for text, reason := range map[string]string{"bad": "not the good text", "goods": "longer than 4 characters"} {
		_, validErr := decl.Validate(quoted(t, text))
		if refused, ok := errors.AsType[*settings.InvalidValueError](validErr); !ok || refused.Reason != reason {
			t.Errorf("Validate(%s) = %v, want the reason %q", text, validErr, reason)
		}
	}

	for name, invalid := range map[string]settings.Declaration{
		"a default that the check refuses": {Type: settings.TypeString, Default: "bad", Check: check},
		"a check of a secret":              {Type: settings.TypeSecret, Check: check},
		"a check of a boolean":             {Type: settings.TypeBoolean, Check: check},
	} {
		invalid.Key, invalid.Scope = "k.checked", settings.ScopeInstance
		if _, newErr := settings.NewRegistry(invalid); !errors.Is(newErr, settings.ErrInvalidDeclaration) {
			t.Errorf("%s: error = %v, want ErrInvalidDeclaration", name, newErr)
		}
	}
}

// quoted returns text as a JSON string.
func quoted(t *testing.T, text string) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(text)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	return raw
}

// An internal setting is the service's own (001/FR-047), so only an encrypted value of one key can be one.
func TestAnInternalSettingIsASecretWithAFixedKeyAndNothingElse(t *testing.T) {
	t.Parallel()

	for _, scope := range []settings.Scope{settings.ScopeUser, settings.ScopeInstance} {
		_, err := settings.NewRegistry(
			settings.Declaration{Key: "ui.vault", Scope: scope, Type: settings.TypeSecret, Internal: true},
		)
		if err != nil {
			t.Fatalf("NewRegistry of an internal %s secret: %v", scope, err)
		}
	}

	for name, decl := range map[string]settings.Declaration{
		"a plain setting":          {Key: "ui.vault", Scope: settings.ScopeUser, Type: settings.TypeString, Internal: true},
		"a plain instance setting": {Key: "ui.vault", Scope: settings.ScopeInstance, Type: settings.TypeString, Internal: true},
		"an instance pattern": {
			Key: "ui." + settings.SlugPlaceholder + ".vault", Scope: settings.ScopeInstance, Type: settings.TypeSecret,
			Internal: true,
		},
		"a pattern": {
			Key: "ui." + settings.SlugPlaceholder + ".vault", Scope: settings.ScopeUser, Type: settings.TypeSecret,
			Internal: true,
		},
	} {
		if _, err := settings.NewRegistry(decl); !errors.Is(err, settings.ErrInvalidDeclaration) {
			t.Errorf("%s: error = %v, want ErrInvalidDeclaration", name, err)
		}
	}

	registry, _ := settings.NewRegistry(
		settings.Declaration{Key: "ui.vault", Scope: settings.ScopeUser, Type: settings.TypeSecret, Internal: true},
	)

	if decl, ok := registry.Lookup(settings.ScopeUser, "ui.vault"); !ok || !decl.Internal {
		t.Errorf("Lookup = %+v, %v; want the internal declaration", decl, ok)
	}
}
