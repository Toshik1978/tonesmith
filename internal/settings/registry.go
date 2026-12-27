// Package settings holds the settings of the instance and of its users.
//
// Which settings exist is declared in code, in a [Registry]: for each key its scope (instance settings are managed by
// administrators, user settings by their owner), type, default, validation and whether it is a secret. One declaration
// is all a feature has to add for a setting of its own, and a key that nothing declares does not exist. A key without
// a stored value has its default; a secret has none.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Scope tells who manages a setting.
type Scope string

// The scopes. The values are the ones stored in the settings table.
const (
	// ScopeInstance settings apply to the whole instance and are changed by administrators only.
	ScopeInstance Scope = "instance"
	// ScopeUser settings belong to one user, who is the only one to change them.
	ScopeUser Scope = "user"
)

// Type is the kind of value a setting holds.
type Type string

// The types of settings. The values are the names a client of the API sees.
const (
	// TypeString is a JSON string without the character U+0000.
	TypeString Type = "string"
	// TypeBoolean is a JSON true or false.
	TypeBoolean Type = "boolean"
	// TypeSecret is a non-empty JSON string that is only ever stored encrypted and is not shown again.
	TypeSecret Type = "secret"
	// TypeInteger is a JSON number written as a plain integer that fits an int64, within the limits of the declaration.
	TypeInteger Type = "integer"
	// TypeChoice is a JSON string that is one of the choices of the declaration.
	TypeChoice Type = "choice"
)

const (
	// DefaultMaxLength is the longest string, in characters, that a string or secret may hold when its declaration
	// does not set MaxLength.
	DefaultMaxLength = 4096
	// maxKeyLength is the longest key.
	maxKeyLength = 100
	// SlugPlaceholder stands for one variable segment of a key in a [Declaration]: "oidc.<slug>.client_secret"
	// declares the key of every provider.
	SlugPlaceholder = "<slug>"
	// maxSlugLength is the longest slug a placeholder matches.
	maxSlugLength = 40
)

var (
	// ErrInvalidDeclaration is returned by [NewRegistry] for a declaration that cannot be used. It is a programming
	// error: the service must not start with it.
	ErrInvalidDeclaration = errors.New("settings: invalid declaration")
	// ErrInvalidValue is matched by every [InvalidValueError], the error for a value that does not fit the declaration.
	ErrInvalidValue = errors.New("settings: invalid value")

	keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]*$`)
	// slugPattern is what a placeholder matches: lower case letters, digits and '-', as provider slugs are.
	slugPattern = regexp.MustCompile(`^[a-z0-9-]+$`)
)

// InvalidValueError says why a value does not fit its setting. It matches ErrInvalidValue.
type InvalidValueError struct {
	// Reason is what is wrong, without the value: lower case, no full stop. It is shown to the user.
	Reason string
}

// Error returns the message of ErrInvalidValue followed by the reason.
func (e *InvalidValueError) Error() string { return ErrInvalidValue.Error() + ": " + e.Reason }

// Unwrap returns ErrInvalidValue, so that errors.Is matches every refused value.
func (e *InvalidValueError) Unwrap() error { return ErrInvalidValue }

// Declaration describes one setting. Fill it in for [NewRegistry]; what the registry hands out are copies.
type Declaration struct {
	// Key names the setting: lower case letters, digits, '.', '_' and '-', starting with a letter, up to 100
	// characters. A key is unique within its scope. A key may contain [SlugPlaceholder] once, as a whole
	// dot-separated segment after a fixed start ("oidc.<slug>.client_secret"): the declaration then covers every key
	// with a slug of 1 to 40 characters (lower case letters, digits and '-') in its place.
	Key string
	// Scope is who manages the setting.
	Scope Scope
	// Type is the kind of value.
	Type Type
	// Default is the value in effect while none is stored; nil declares none. It must be a valid value of the type,
	// and a secret has none. After [NewRegistry] it is the normalised Go value: string, bool or int64.
	Default any
	// Minimum and Maximum are the limits of a TypeInteger value, both included and both required. They apply to
	// integers only, and Minimum must be below Maximum.
	Minimum, Maximum int64
	// Choices lists the values of a TypeChoice setting, in the order they are shown: at least one, none empty, none
	// twice. It applies to choices only.
	Choices []string
	// MaxLength is the longest string in characters, for TypeString and TypeSecret; 0 means [DefaultMaxLength].
	MaxLength int
	// Check says what else is wrong with a TypeString value that fits its length, for a text with a form of its own;
	// nil means there is no such rule. Its error becomes [InvalidValueError.Reason] and is shown to the user, so it
	// keeps the rules of one: without the value, lower case, no full stop.
	Check func(text string) error
	// Internal marks a setting that belongs to the service and to nobody else, such as the private key of a
	// connection: no user and no administrator may see it in a list, read, write or remove it, and to them it does not
	// exist. An internal setting is a secret with a fixed key, of either scope.
	Internal bool
	// Guarded marks a setting that may leave its default only as a [Guard] allows: a [Service] that has none for it
	// refuses such a change, so that no way of building the service gets around the rule.
	Guarded bool
}

// Pattern reports whether the key has a [SlugPlaceholder], so that the declaration covers many keys.
func (d Declaration) Pattern() bool { return strings.Contains(d.Key, SlugPlaceholder) }

// Secret reports whether the setting is a secret: stored encrypted, write-only through every interface.
func (d Declaration) Secret() bool { return d.Type == TypeSecret }

// Validate checks a JSON value against the declaration and returns it as a Go value: a string for the string,
// choice and secret types, a bool for booleans and an int64 for whole numbers. A value of the wrong type, null, a
// string over its length or refused by its check, a number with a fraction or beyond a limit, a text that is none of
// the choices, and an empty secret all return an [InvalidValueError].
func (d Declaration) Validate(raw json.RawMessage) (any, error) {
	if !json.Valid(raw) {
		return nil, invalidValue("not valid JSON")
	}

	switch d.Type {
	case TypeString, TypeSecret:
		return d.validateString(raw)
	case TypeBoolean:
		return validateBoolean(raw)
	case TypeInteger:
		return d.validateInteger(raw)
	case TypeChoice:
		return d.validateChoice(raw)
	default:
		return nil, invalidValue("the setting has no known type")
	}
}

// clone returns d with its own copy of the choices, so that nobody shares them with the registry.
func (d Declaration) clone() Declaration {
	d.Choices = slices.Clone(d.Choices)

	return d
}

func (d Declaration) validateString(raw json.RawMessage) (any, error) {
	text, err := decodeString(raw)
	if err != nil {
		return nil, err
	}

	if d.Type == TypeSecret && text == "" {
		return nil, invalidValue("a secret cannot be empty; remove it instead")
	}

	// A plain value is stored as jsonb, which cannot hold U+0000; a secret is stored encrypted and can.
	if d.Type == TypeString && strings.ContainsRune(text, 0) {
		return nil, invalidValue("contains the character U+0000")
	}

	limit := d.MaxLength
	if limit == 0 {
		limit = DefaultMaxLength
	}

	if utf8.RuneCountInString(text) > limit {
		return nil, invalidValue("longer than " + strconv.Itoa(limit) + " characters")
	}

	if d.Check != nil {
		if err = d.Check(text); err != nil {
			return nil, invalidValue(err.Error())
		}
	}

	return text, nil
}

func (d Declaration) validateChoice(raw json.RawMessage) (any, error) {
	text, err := decodeString(raw)
	if err != nil {
		return nil, err
	}

	if !slices.Contains(d.Choices, text) {
		return nil, invalidValue("not one of " + strings.Join(d.Choices, ", "))
	}

	return text, nil
}

// validateInteger accepts a JSON number written as a plain integer (5, -5; not 5.0 or 5e0) that fits int64 and the
// limits. Neither the number nor its spelling is part of a reason.
func (d Declaration) validateInteger(raw json.RawMessage) (any, error) {
	var value int64

	// null decodes into an int64 without an error, so it is refused first.
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
		return nil, invalidValue("expected a whole number")
	}

	switch {
	case value < d.Minimum:
		return nil, invalidValue("below the minimum of " + strconv.FormatInt(d.Minimum, 10))
	case value > d.Maximum:
		return nil, invalidValue("above the maximum of " + strconv.FormatInt(d.Maximum, 10))
	default:
		return value, nil
	}
}

func validateBoolean(raw json.RawMessage) (any, error) {
	switch strings.TrimSpace(string(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return nil, invalidValue("expected true or false")
	}
}

// decodeString decodes a JSON string and refuses every other JSON value, null included.
func decodeString(raw json.RawMessage) (string, error) {
	if trimmed := strings.TrimSpace(string(raw)); trimmed == "" || trimmed[0] != '"' {
		return "", invalidValue("expected a string")
	}

	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return "", invalidValue("expected a string")
	}

	return text, nil
}

func invalidValue(reason string) error { return &InvalidValueError{Reason: reason} }

// check returns the declaration with its default normalised, or an error wrapping [ErrInvalidDeclaration].
func (d Declaration) check() (Declaration, error) {
	d = d.clone()

	if err := d.checkKey(); err != nil {
		return d, declarationError(d, err.Error())
	}

	if d.Scope != ScopeInstance && d.Scope != ScopeUser {
		return d, declarationError(d, "unknown scope "+strconv.Quote(string(d.Scope)))
	}

	if err := d.checkParts(); err != nil {
		return d, declarationError(d, err.Error())
	}

	if d.Default == nil {
		return d, nil
	}

	if d.Secret() {
		return d, declarationError(d, "a secret has no default")
	}

	encoded, err := json.Marshal(d.Default)
	if err != nil {
		return d, declarationError(d, "the default is not a JSON value")
	}

	normalised, err := d.Validate(encoded)
	if err != nil {
		refused, ok := errors.AsType[*InvalidValueError](err)
		if !ok {
			return d, declarationError(d, "the default is invalid: "+err.Error())
		}

		return d, declarationError(d, "the default is invalid: "+refused.Reason)
	}

	d.Default = normalised

	return d, nil
}

// checkKey checks the key, or for a pattern the key with its slug filled in at the longest.
func (d Declaration) checkKey() error {
	key := d.Key

	if d.Pattern() {
		head, tail, _ := strings.Cut(d.Key, SlugPlaceholder)

		if strings.Contains(tail, SlugPlaceholder) || !strings.HasSuffix(head, ".") || (tail != "" && tail[0] != '.') {
			return errors.New(
				"the " + SlugPlaceholder + " placeholder must be used once, as a whole segment after a fixed start",
			)
		}

		key = head + strings.Repeat("x", maxSlugLength) + tail
	}

	if len(key) > maxKeyLength || !keyPattern.MatchString(key) {
		return errors.New("the key must be 1 to 100 characters: lower case letters, digits, '.', '_' and '-', " +
			"starting with a letter")
	}

	return nil
}

// matches reports whether key is a key that the pattern declaration d covers.
func (d Declaration) matches(key string) bool {
	head, tail, _ := strings.Cut(d.Key, SlugPlaceholder)

	slug, ok := strings.CutPrefix(key, head)
	if !ok {
		return false
	}

	slug, ok = strings.CutSuffix(slug, tail)

	return ok && len(slug) <= maxSlugLength && slugPattern.MatchString(slug)
}

// checkParts checks that the type is known and that the fields which belong to other types are unset.
func (d Declaration) checkParts() error {
	switch d.Type {
	case TypeString, TypeSecret, TypeBoolean, TypeInteger, TypeChoice:
	default:
		return fmt.Errorf("unknown type %q", string(d.Type))
	}

	if d.Internal && (d.Type != TypeSecret || d.Pattern()) {
		return errors.New("an internal setting is a secret with a fixed key")
	}

	if err := d.checkLimits(); err != nil {
		return err
	}

	if err := d.checkChoices(); err != nil {
		return err
	}

	return d.checkLength()
}

// checkLimits checks that a check is set on strings only, limits on integers only, and that the limits leave a number.
func (d Declaration) checkLimits() error {
	if d.Check != nil && d.Type != TypeString {
		return errors.New("a check applies to strings only")
	}

	if d.Type != TypeInteger && (d.Minimum != 0 || d.Maximum != 0) {
		return errors.New("limits apply to integers only")
	}

	if d.Type == TypeInteger && d.Minimum >= d.Maximum {
		return errors.New("an integer needs a minimum below its maximum")
	}

	return nil
}

// checkChoices checks that a choice has choices, each usable and none twice, and that nothing else has any.
func (d Declaration) checkChoices() error {
	if d.Type != TypeChoice {
		if len(d.Choices) > 0 {
			return errors.New("choices apply to choices only")
		}

		return nil
	}

	if len(d.Choices) == 0 {
		return errors.New("a choice needs choices")
	}

	for i, choice := range d.Choices {
		if choice == "" || strings.ContainsRune(choice, 0) {
			return errors.New("a choice is not empty and does not contain the character U+0000")
		}

		if slices.Contains(d.Choices[:i], choice) {
			return errors.New("a choice is listed twice")
		}
	}

	return nil
}

// checkLength checks that the length field is set only on a type that has a length, and is not negative.
func (d Declaration) checkLength() error {
	if hasLength := d.Type == TypeString || d.Type == TypeSecret; (hasLength && d.MaxLength < 0) ||
		(!hasLength && d.MaxLength != 0) {
		return errors.New("max length applies to strings and secrets only, and is not negative")
	}

	return nil
}

func declarationError(d Declaration, problem string) error {
	return fmt.Errorf("%w: %s setting %q: %s", ErrInvalidDeclaration, d.Scope, d.Key, problem)
}

// Registry is the set of declared settings. It is immutable: [NewRegistry] builds it, and everything it returns is a
// copy, so it is safe for concurrent use and nothing can change what is declared after start.
type Registry struct {
	// static holds, per scope, the declarations of single keys by key.
	static map[Scope]map[string]Declaration
	// sortedKeys holds, per scope, the static keys in order.
	sortedKeys map[Scope][]string
	// patterns holds, per scope, the pattern declarations ordered by key.
	patterns map[Scope][]Declaration
}

// NewRegistry checks the declarations and builds a registry from them. It returns an error wrapping
// [ErrInvalidDeclaration], and no registry, for a declaration that is invalid or a key declared twice in a scope.
func NewRegistry(declarations ...Declaration) (*Registry, error) {
	registry := &Registry{
		static:     map[Scope]map[string]Declaration{ScopeInstance: {}, ScopeUser: {}},
		sortedKeys: map[Scope][]string{},
		patterns:   map[Scope][]Declaration{},
	}

	seen := map[Scope]map[string]bool{ScopeInstance: {}, ScopeUser: {}}

	for i := range declarations {
		checked, err := declarations[i].check()
		if err != nil {
			return nil, err
		}

		if seen[checked.Scope][checked.Key] {
			return nil, declarationError(checked, "declared twice")
		}

		seen[checked.Scope][checked.Key] = true

		if checked.Pattern() {
			registry.patterns[checked.Scope] = append(registry.patterns[checked.Scope], checked)
		} else {
			registry.static[checked.Scope][checked.Key] = checked
		}
	}

	for scope, byKey := range registry.static {
		registry.sortedKeys[scope] = slices.Sorted(maps.Keys(byKey))
	}

	for _, list := range registry.patterns {
		slices.SortFunc(list, func(a, b Declaration) int { return strings.Compare(a.Key, b.Key) })
	}

	return registry, nil
}

// PasswordSignInKey is the instance setting that says whether users can sign in with a password: a boolean, on by
// default. Turning it off is guarded where identity providers are managed; [PasswordSignIn] reads it.
const PasswordSignInKey = "auth.password_sign_in"

// passwordSignInDeclaration declares [PasswordSignInKey], for the [Default] registry and for [PasswordSignIn].
func passwordSignInDeclaration() Declaration {
	return Declaration{Key: PasswordSignInKey, Scope: ScopeInstance, Type: TypeBoolean, Default: true, Guarded: true}
}

// AuthenticatorKeyKey is the user setting that holds the key of the authenticator app of a user: an internal secret.
const AuthenticatorKeyKey = "auth.authenticator_key"

// Default returns the registry of the settings the service declares: whether password sign-in is on
// ([PasswordSignInKey]), the client secret of each identity provider, an instance secret under
// `oidc.<slug>.client_secret`, and the key of an authenticator app ([AuthenticatorKeyKey]), which is internal.
// Features add their declarations here as they need settings.
func Default() *Registry {
	registry, err := NewRegistry(
		passwordSignInDeclaration(),
		Declaration{Key: "oidc." + SlugPlaceholder + ".client_secret", Scope: ScopeInstance, Type: TypeSecret},
		Declaration{Key: AuthenticatorKeyKey, Scope: ScopeUser, Type: TypeSecret, Internal: true},
	)
	if err != nil {
		panic(err) // a declaration of the product that is invalid is a programming error, caught by its test
	}

	return registry
}

// Lookup returns the declaration of key in scope: the declaration of exactly that key, or else the first pattern
// declaration, in key order, that covers it. A pattern declaration keeps its pattern as Key.
func (r *Registry) Lookup(scope Scope, key string) (Declaration, bool) {
	if declared, ok := r.static[scope][key]; ok {
		return declared.clone(), true
	}

	for i := range r.patterns[scope] {
		if declared := &r.patterns[scope][i]; declared.matches(key) {
			return declared.clone(), true
		}
	}

	return Declaration{}, false
}

// List returns the declarations of single keys of a scope ordered by key; the slice is empty when the scope declares
// none. Pattern declarations are not part of it, as they have no key of their own: see [Registry.Patterns].
func (r *Registry) List(scope Scope) []Declaration {
	keys := r.sortedKeys[scope]
	list := make([]Declaration, 0, len(keys))

	for _, key := range keys {
		list = append(list, r.static[scope][key].clone())
	}

	return list
}

// Patterns returns the pattern declarations of a scope ordered by key; the slice is empty when the scope has none.
func (r *Registry) Patterns(scope Scope) []Declaration {
	list := make([]Declaration, 0, len(r.patterns[scope]))
	for i := range r.patterns[scope] {
		list = append(list, r.patterns[scope][i].clone())
	}

	return list
}
