package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

var (
	// ErrUnknownSetting is returned for a key that the registry does not declare in the scope, and by
	// [Service.Secret] and the other readers for a key that is not of their type.
	ErrUnknownSetting = errors.New("settings: unknown setting")
	// ErrForbidden is returned when the actor may not read or change the settings of the scope: instance settings
	// are for administrators only, and user settings need a signed-in user.
	ErrForbidden = errors.New("settings: not allowed")
	// ErrUnguarded refuses a change that needs the [Guard] of its setting by a service that was built without one.
	ErrUnguarded = errors.New("settings: the setting has no guard to judge the change")
)

// Actor is the signed-in user on whose behalf settings are read or changed.
type Actor struct {
	// UserID is the signed-in user. User settings are always this user's own.
	UserID uuid.UUID
	// Admin is whether the user is an administrator, as the caller decided for this request.
	Admin bool
	// IP is the client address the user acts from, as the caller resolved it, which the security event of a change of
	// an instance setting records; the zero Addr when unknown.
	IP netip.Addr
	// Operator says that the change comes from the operator at the command line.
	Operator bool
}

// OperatorActor is the operator at the command line: no user, who may change the instance settings and nobody's own,
// and whose changes are recorded without an actor. Only a command of the operator may use it.
func OperatorActor() Actor { return Actor{Operator: true} }

// View is a setting as an interface may show it. A secret's view never carries its value, only whether one is
// stored and when it was last changed.
type View struct {
	// Key names the setting; for a pattern declaration it is the stored key, with the slug filled in.
	Key string
	// Type is the declared type.
	Type Type
	// Secret is whether the setting is a secret.
	Secret bool
	// Value is the value in effect for a plain setting: the stored one, else the default, else nil. It is a string,
	// a bool or an int64. It is always nil for a secret.
	Value any
	// Default is the declared default, nil where none is declared and always for a secret.
	Default any
	// Minimum and Maximum are the limits of an integer, nil for every other type.
	Minimum, Maximum *int64
	// Choices are the values of a choice in the order they are shown; nil for every other type.
	Choices []string
	// Retired is the stored value of a choice that is no longer among its choices, as after a release that dropped
	// one: the default applies in its place, and Set is false. Empty otherwise.
	Retired string
	// Set is whether a value is stored, rather than the default applying.
	Set bool
	// UpdatedAt is when the stored value was last changed; nil when none is stored.
	UpdatedAt *time.Time
}

// Config holds what a [Service] needs.
type Config struct {
	// DB is the database; every change runs in one transaction on it.
	DB *store.DB
	// Registry declares the settings.
	Registry *Registry
	// Keyring encrypts new secrets under its primary key and decrypts stored ones by their key ID. It must have
	// passed [secrets.Keyring.Verify]: what is encrypted under a key that does not fit the stored data would make
	// the next start fail.
	Keyring *secrets.Keyring
	// Clock times the changes and their security events.
	Clock clock.Clock
	// Guards check the changes of their settings; several guards of one setting run in order.
	Guards []Guard
	// Effects follow the changes of their settings; several effects of one setting run in order.
	Effects []Effect
}

// Service reads and changes instance and user settings. Only declared keys exist; a key without a stored value has its
// default. Plain values are validated against their declaration and stored as JSON. Secrets are encrypted, bound to
// their row ([secrets.Binding]), and are never part of a [View]. Instance settings are for administrators only, and
// each change of one records an instance_setting_changed security event, in the same transaction, naming the key and
// never the value. A setting with a [Guard] changes only when its guard allows it, one that its declaration calls
// guarded leaves its default through no service without a guard, and its [Effect] follows each change that was stored,
// in the same transaction. User settings are always the acting user's own. The service never
// logs a value. It is safe for concurrent use.
type Service struct {
	db       *store.DB
	registry *Registry
	keyring  *secrets.Keyring
	clock    clock.Clock
	guards   map[guardRef][]func(context.Context, store.Tx, Change) error
	effects  map[guardRef][]func(context.Context, store.Tx, Change) error
}

// NewService returns a settings service built from cfg.
func NewService(cfg Config) *Service {
	guards := make(map[guardRef][]func(context.Context, store.Tx, Change) error, len(cfg.Guards))
	for _, guard := range cfg.Guards {
		ref := guardRef{scope: guard.Scope, key: guard.Key}
		guards[ref] = append(guards[ref], guard.Check)
	}

	effects := make(map[guardRef][]func(context.Context, store.Tx, Change) error, len(cfg.Effects))
	for _, effect := range cfg.Effects {
		ref := guardRef{scope: effect.Scope, key: effect.Key}
		effects[ref] = append(effects[ref], effect.Follow)
	}

	return &Service{
		db: cfg.DB, registry: cfg.Registry, keyring: cfg.Keyring, clock: cfg.Clock, guards: guards, effects: effects,
	}
}

// List returns the settings of scope for actor: every key the registry declares for the scope, in key order. The
// keys of pattern declarations are left out: each belongs to the object its slug names, such as an identity
// provider's client secret, and is shown with that object. It returns [ErrForbidden] when the actor may not read the
// scope.
func (s *Service) List(ctx context.Context, actor Actor, scope Scope) ([]View, error) {
	return s.list(ctx, s.db, actor, scope)
}

// ListIn is [Service.List] in tx, the caller's transaction, so that it sees the caller's own changes and the same
// snapshot as the caller's other reads.
func (s *Service) ListIn(ctx context.Context, tx store.Tx, actor Actor, scope Scope) ([]View, error) {
	return s.list(ctx, tx, actor, scope)
}

// Get returns the setting key of scope for actor. It returns [ErrForbidden] when the actor may not read the scope
// and [ErrUnknownSetting] when the key is not declared in it.
func (s *Service) Get(ctx context.Context, actor Actor, scope Scope, key string) (View, error) {
	return s.get(ctx, s.db, actor, scope, key)
}

// GetIn is [Service.Get] in tx, the caller's transaction, so that a change is decided on the setting it changes.
func (s *Service) GetIn(ctx context.Context, tx store.Tx, actor Actor, scope Scope, key string) (View, error) {
	return s.get(ctx, tx, actor, scope, key)
}

// Put stores raw, a JSON value, as the setting key of scope on behalf of actor, replacing any stored value, and returns
// the setting. A secret is encrypted under the primary key. Put changes the fixed keys only: a key of a pattern
// declaration changes only together with the object its slug names, in its owner's transaction ([Service.PutIn]), so
// that no value is left for a slug that no object has, for an object made later under that slug to take up. It returns
// [ErrForbidden] when the actor may not change the scope, [ErrUnknownSetting] when the key is not a fixed key declared
// in it, an [InvalidValueError] (which matches [ErrInvalidValue]) whose reason never contains the value, when the
// value does not fit the declaration, and the refusal of the setting's [Guard].
func (s *Service) Put(ctx context.Context, actor Actor, scope Scope, key string, raw json.RawMessage) (View, error) {
	if err := s.refusePattern(actor, scope, key); err != nil {
		return View{}, err
	}

	change, err := s.preparePut(actor, scope, key, raw)
	if err != nil {
		return View{}, err
	}

	var stored View

	err = s.db.InTx(ctx, func(tx store.Tx) error {
		var txErr error

		stored, txErr = s.storePut(ctx, tx, actor, change)

		return txErr
	})
	if err != nil {
		return View{}, fmt.Errorf("setting %s: %w", key, err)
	}

	return stored, nil
}

// PutIn is [Service.Put] in tx, the caller's transaction, so that the setting and its security event are stored
// together with the caller's other changes, or not at all. It also stores the keys of pattern declarations, for the
// owner of the object a slug names.
func (s *Service) PutIn(
	ctx context.Context,
	tx store.Tx,
	actor Actor,
	scope Scope,
	key string,
	raw json.RawMessage,
) (View, error) {
	change, err := s.preparePut(actor, scope, key, raw)
	if err != nil {
		return View{}, err
	}

	stored, err := s.storePut(ctx, tx, actor, change)
	if err != nil {
		return View{}, fmt.Errorf("setting %s: %w", key, err)
	}

	return stored, nil
}

// PutInternalIn stores raw, a JSON value, as the internal setting key of the user owner in tx, the caller's
// transaction, replacing any stored value, so that it is stored together with the caller's other changes or not at
// all. It is the only way to write an internal setting: the settings API cannot, and answers for the key as for one
// that does not exist. The value is encrypted under the primary key, as every secret is, and the user is recorded as
// the one who changed it. It returns [ErrForbidden] for no user, [ErrUnknownSetting] when key is no internal setting,
// an [InvalidValueError] when the value does not fit the declaration, and the refusal of the setting's [Guard].
func (s *Service) PutInternalIn(
	ctx context.Context,
	tx store.Tx,
	owner uuid.UUID,
	key string,
	raw json.RawMessage,
) error {
	decl, err := s.resolveInternal(owner, key)
	if err != nil {
		return err
	}

	actor := Actor{UserID: owner}

	change, err := s.buildPut(actor, decl, owner, key, raw)
	if err != nil {
		return err
	}

	if _, err = s.storePut(ctx, tx, actor, change); err != nil {
		return fmt.Errorf("setting %s: %w", key, err)
	}

	return nil
}

// DeleteInternalIn removes the stored value of the internal setting key of the user owner in tx, the caller's
// transaction; a setting that is not stored is left as it is, with no error. It returns [ErrForbidden] for no user,
// [ErrUnknownSetting] when key is no internal setting, and the refusal of the setting's [Guard].
func (s *Service) DeleteInternalIn(ctx context.Context, tx store.Tx, owner uuid.UUID, key string) error {
	decl, err := s.resolveInternal(owner, key)
	if err != nil {
		return err
	}

	if err = s.remove(ctx, tx, Actor{UserID: owner}, decl, owner, key); err != nil {
		return fmt.Errorf("removing setting %s: %w", key, err)
	}

	return nil
}

// Delete removes the stored value of the setting key of scope on behalf of actor, so that its default applies
// again; a removed secret is gone. Removing a setting that has no stored value changes and records nothing. Like
// [Service.Put] it changes the fixed keys only. It returns [ErrForbidden] when the actor may not change the scope,
// [ErrUnknownSetting] when the key is not a fixed key declared in it, and the refusal of the setting's [Guard], which
// checks the default.
func (s *Service) Delete(ctx context.Context, actor Actor, scope Scope, key string) error {
	if err := s.refusePattern(actor, scope, key); err != nil {
		return err
	}

	owner, decl, err := s.resolve(actor, scope, key)
	if err != nil {
		return err
	}

	err = s.db.InTx(ctx, func(tx store.Tx) error {
		return s.remove(ctx, tx, actor, decl, owner, key)
	})
	if err != nil {
		return fmt.Errorf("removing setting %s: %w", key, err)
	}

	return nil
}

// DeleteIn is [Service.Delete] in tx, the caller's transaction, so that the removal and its security event are
// stored together with the caller's other changes, or not at all. It also removes the keys of pattern declarations,
// for the owner of the object a slug names.
func (s *Service) DeleteIn(ctx context.Context, tx store.Tx, actor Actor, scope Scope, key string) error {
	owner, decl, err := s.resolve(actor, scope, key)
	if err != nil {
		return err
	}

	if err = s.remove(ctx, tx, actor, decl, owner, key); err != nil {
		return fmt.Errorf("removing setting %s: %w", key, err)
	}

	return nil
}

// Secret returns the decrypted value of the secret setting key of scope, owned by owner for a user setting (owner
// is ignored for an instance setting), and whether one is stored. It is for the service's own use, such as calling
// an integration with a stored credential: its result MUST NOT be returned through any interface or logged. It returns
// [ErrUnknownSetting] when the key is not a declared secret of the scope, an error wrapping [secrets.ErrUnknownKey]
// when the key it was encrypted under is not configured, and one wrapping [secrets.ErrDecrypt] when the ciphertext
// does not authenticate for this row.
func (s *Service) Secret(ctx context.Context, scope Scope, owner uuid.UUID, key string) (string, bool, error) {
	return s.secret(ctx, s.db, scope, owner, key)
}

// SecretIn is [Service.Secret] in tx, the caller's transaction, so that it sees the caller's own changes.
func (s *Service) SecretIn(ctx context.Context, tx store.Tx, scope Scope, owner uuid.UUID, key string,
) (string, bool, error) {
	return s.secret(ctx, tx, scope, owner, key)
}

// Integer returns the value in effect of the whole-number setting key of scope, owned by owner for a user setting
// (owner is ignored for an instance setting): the stored one, else the default. Like every reader of a value it is
// for the service's own use, on behalf of somebody who may not read the setting themselves. It returns
// [ErrUnknownSetting] when the key is not declared in the scope as a whole number with a default, and [ErrForbidden]
// for a user setting of no user.
func (s *Service) Integer(ctx context.Context, scope Scope, owner uuid.UUID, key string) (int64, error) {
	return valueInEffect[int64](ctx, s, s.db, scope, owner, key, TypeInteger)
}

// Boolean is [Service.Integer] for a yes/no setting.
func (s *Service) Boolean(ctx context.Context, scope Scope, owner uuid.UUID, key string) (bool, error) {
	return valueInEffect[bool](ctx, s, s.db, scope, owner, key, TypeBoolean)
}

// BooleanIn is [Service.Boolean] read in tx, for a change that depends on the value and must not wait for a second
// connection while it holds its own.
func (s *Service) BooleanIn(
	ctx context.Context,
	tx store.Tx,
	scope Scope,
	owner uuid.UUID,
	key string,
) (bool, error) {
	return valueInEffect[bool](ctx, s, tx, scope, owner, key, TypeBoolean)
}

// Choice is [Service.Integer] for a choice.
func (s *Service) Choice(ctx context.Context, scope Scope, owner uuid.UUID, key string) (string, error) {
	return valueInEffect[string](ctx, s, s.db, scope, owner, key, TypeChoice)
}

// Text is [Service.Integer] for a text.
func (s *Service) Text(ctx context.Context, scope Scope, owner uuid.UUID, key string) (string, error) {
	return valueInEffect[string](ctx, s, s.db, scope, owner, key, TypeString)
}

// valueInEffect returns the value in effect of the setting key of scope declared with the type typ, as
// [Service.Integer] describes it.
//
//nolint:ireturn // A value of the type parameter, not an interface.
func valueInEffect[T bool | int64 | string](
	ctx context.Context, s *Service, db dbq.DBTX, scope Scope, owner uuid.UUID, key string, typ Type,
) (T, error) {
	var none T

	decl, found := s.registry.Lookup(scope, key)
	if !found || decl.Type != typ {
		return none, fmt.Errorf("%w: %s %s %q", ErrUnknownSetting, scope, typ, key)
	}

	owner, err := ownerOf(scope, owner, key)
	if err != nil {
		return none, err
	}

	row, err := getSetting(ctx, dbq.New(db), scope, owner, key)
	if err != nil {
		return none, err
	}

	value, ok := view(decl, key, row).Value.(T)
	if !ok {
		return none, fmt.Errorf("%w: %s %s %q has no default", ErrUnknownSetting, scope, typ, key)
	}

	return value, nil
}

// get is [Service.Get] on db, a pool or the caller's transaction.
func (s *Service) get(ctx context.Context, db dbq.DBTX, actor Actor, scope Scope, key string) (View, error) {
	owner, decl, err := s.resolve(actor, scope, key)
	if err != nil {
		return View{}, err
	}

	row, err := getSetting(ctx, dbq.New(db), scope, owner, key)
	if err != nil {
		return View{}, err
	}

	return view(decl, key, row), nil
}

// list is [Service.List] on db, a pool or the caller's transaction.
func (s *Service) list(ctx context.Context, db dbq.DBTX, actor Actor, scope Scope) ([]View, error) {
	owner, err := authorize(actor, scope)
	if err != nil {
		return nil, err
	}

	rows, err := dbq.New(db).ListSettings(ctx, dbq.ListSettingsParams{Scope: string(scope), Owner: owner})
	if err != nil {
		return nil, fmt.Errorf("listing the %s settings: %w", scope, err)
	}

	stored := make(map[string]*dbq.Setting, len(rows))
	for i := range rows {
		stored[rows[i].Key] = &rows[i]
	}

	declared := s.registry.List(scope)
	views := make([]View, 0, len(declared))

	for i := range declared {
		if !declared[i].Internal {
			views = append(views, view(declared[i], declared[i].Key, stored[declared[i].Key]))
		}
	}

	return views, nil
}

// refusePattern returns [ErrUnknownSetting] when key is a key of a pattern declaration of scope, which only the
// transactional changes of its owner may store or remove; like any change, it returns [ErrForbidden] first when
// the actor may not change the scope.
func (s *Service) refusePattern(actor Actor, scope Scope, key string) error {
	if _, err := authorize(actor, scope); err != nil {
		return err
	}

	if decl, found := s.registry.Lookup(scope, key); found && decl.Pattern() {
		return fmt.Errorf("%w: %s setting %q belongs to the object its slug names", ErrUnknownSetting, scope, key)
	}

	return nil
}

// pendingPut is a validated value of a setting, ready to be stored.
type pendingPut struct {
	decl  Declaration
	scope Scope
	// value is the value as a guard sees it: nil for a secret.
	value  any
	params dbq.UpsertSettingParams
}

// preparePut checks that actor may store raw as the setting key of scope and that it fits the declaration, and
// returns the row to store, with a secret encrypted.
func (s *Service) preparePut(actor Actor, scope Scope, key string, raw json.RawMessage) (pendingPut, error) {
	owner, decl, err := s.resolve(actor, scope, key)
	if err != nil {
		return pendingPut{}, err
	}

	return s.buildPut(actor, decl, owner, key, raw)
}

// buildPut checks that raw fits the declaration decl of the setting key of scope, owned by owner, and returns the row
// to store, with a secret encrypted.
func (s *Service) buildPut(actor Actor, decl Declaration, owner uuid.UUID, key string, raw json.RawMessage,
) (pendingPut, error) {
	scope := decl.Scope

	value, err := decl.Validate(raw)
	if err != nil {
		return pendingPut{}, fmt.Errorf("setting %s: %w", key, err)
	}

	params := dbq.UpsertSettingParams{
		Scope:     string(scope),
		UserID:    userID(scope, owner),
		Key:       key,
		UpdatedAt: s.clock.Now(),
	}

	if actor.UserID != uuid.Nil() {
		params.UpdatedBy = &actor.UserID
	}

	if err = s.setPayload(&params, decl, value); err != nil {
		return pendingPut{}, fmt.Errorf("setting %s: %w", key, err)
	}

	if decl.Secret() {
		value = nil
	}

	return pendingPut{decl: decl, scope: scope, value: value, params: params}, nil
}

// storePut stores change in tx, once its guards allow it, and records the change of an instance setting.
func (s *Service) storePut(ctx context.Context, tx store.Tx, actor Actor, change pendingPut) (View, error) {
	changed := Change{Actor: actor, Scope: change.scope, Key: change.params.Key, Value: change.value}

	err := s.check(ctx, tx, changed)
	if err != nil {
		return View{}, err
	}

	row, err := dbq.New(tx).UpsertSetting(ctx, change.params)
	if err != nil {
		return View{}, fmt.Errorf("storing the value: %w", err)
	}

	if err := s.recordChange(ctx, tx, actor, change.scope, change.params.Key); err != nil {
		return View{}, err
	}

	if err := s.follow(ctx, tx, changed); err != nil {
		return View{}, err
	}

	return view(change.decl, change.params.Key, &row), nil
}

// remove deletes the stored value of the setting key, declared by decl, of owner in tx, once its guards allow the
// default back, recording the change of an instance setting when there was a value.
func (s *Service) remove(
	ctx context.Context,
	tx store.Tx,
	actor Actor,
	decl Declaration,
	owner uuid.UUID,
	key string,
) error {
	scope := decl.Scope
	changed := Change{Actor: actor, Scope: scope, Key: key, Value: decl.Default}

	if err := s.check(ctx, tx, changed); err != nil {
		return err
	}

	params := dbq.DeleteSettingParams{Scope: string(scope), Owner: owner, Key: key}

	removed, err := dbq.New(tx).DeleteSetting(ctx, params)
	if err != nil {
		return fmt.Errorf("removing the value: %w", err)
	}

	if removed == 0 {
		return nil
	}

	if err := s.recordChange(ctx, tx, actor, scope, key); err != nil {
		return err
	}

	return s.follow(ctx, tx, changed)
}

// secret is [Service.Secret] on db.
func (s *Service) secret(ctx context.Context, db dbq.DBTX, scope Scope, owner uuid.UUID, key string,
) (string, bool, error) {
	decl, found := s.registry.Lookup(scope, key)
	if !found || !decl.Secret() {
		return "", false, fmt.Errorf("%w: %s secret %q", ErrUnknownSetting, scope, key)
	}

	owner, err := ownerOf(scope, owner, key)
	if err != nil {
		return "", false, err
	}

	row, err := getSetting(ctx, dbq.New(db), scope, owner, key)
	if err != nil || row == nil || row.Ciphertext == nil || row.KeyID == nil {
		return "", false, err
	}

	// The binding comes from the row that was read, not from what was asked for: a row moved to another owner or key
	// then does not open.
	plaintext, err := s.keyring.Decrypt(*row.KeyID, row.Ciphertext, binding(row.Scope, row.UserID, row.Key))
	if err != nil {
		return "", false, fmt.Errorf("reading secret %s: %w", key, err)
	}

	return string(plaintext), true, nil
}

// ownerOf returns the owner that a setting of scope is stored for when a reader names owner: nobody (the nil UUID) for
// an instance setting, and otherwise owner, which must be a user.
func ownerOf(scope Scope, owner uuid.UUID, key string) (uuid.UUID, error) {
	switch {
	case scope == ScopeInstance:
		return uuid.Nil(), nil
	case owner == uuid.Nil():
		return uuid.Nil(), fmt.Errorf("reading setting %s: %w: no user", key, ErrForbidden)
	default:
		return owner, nil
	}
}

// authorize returns the owner of the settings of scope that actor may read and change: nobody (the nil UUID) for
// instance settings, which only administrators may touch, and the actor for user settings.
func authorize(actor Actor, scope Scope) (uuid.UUID, error) {
	switch {
	case actor.Operator && scope == ScopeInstance:
		return uuid.Nil(), nil
	case actor.UserID == uuid.Nil():
		return uuid.Nil(), fmt.Errorf("%w: no signed-in user", ErrForbidden)
	case scope == ScopeInstance && !actor.Admin:
		return uuid.Nil(), fmt.Errorf("%w: instance settings are for administrators only", ErrForbidden)
	case scope == ScopeInstance:
		return uuid.Nil(), nil
	case scope == ScopeUser:
		return actor.UserID, nil
	default:
		return uuid.Nil(), fmt.Errorf("%w: unknown scope %q", ErrUnknownSetting, scope)
	}
}

// resolve authorizes actor for scope, then looks key up. Authorizing first keeps those who may not read a scope
// from learning which keys it declares.
func (s *Service) resolve(actor Actor, scope Scope, key string) (uuid.UUID, Declaration, error) {
	owner, err := authorize(actor, scope)
	if err != nil {
		return uuid.Nil(), Declaration{}, err
	}

	decl, found := s.registry.Lookup(scope, key)
	if !found || decl.Internal {
		return uuid.Nil(), Declaration{}, fmt.Errorf("%w: %s setting %q", ErrUnknownSetting, scope, key)
	}

	return owner, decl, nil
}

// resolveInternal looks key up among the internal settings of the users: it returns [ErrForbidden] for nobody and
// [ErrUnknownSetting] for a key that is no internal setting, which only the methods of internal settings may touch.
func (s *Service) resolveInternal(owner uuid.UUID, key string) (Declaration, error) {
	if owner == uuid.Nil() {
		return Declaration{}, fmt.Errorf("%w: an internal setting belongs to a user", ErrForbidden)
	}

	decl, found := s.registry.Lookup(ScopeUser, key)
	if !found || !decl.Internal {
		return Declaration{}, fmt.Errorf("%w: internal %s setting %q", ErrUnknownSetting, ScopeUser, key)
	}

	return decl, nil
}

// setPayload sets the payload of params from value, a value valid for decl: the ciphertext of a secret, bound to
// its row, or the JSON of a plain value.
func (s *Service) setPayload(params *dbq.UpsertSettingParams, decl Declaration, value any) error {
	if decl.Secret() {
		plaintext, ok := value.(string)
		if !ok {
			return &InvalidValueError{Reason: "a secret is a string"}
		}

		keyID, ciphertext, err := s.keyring.Encrypt([]byte(plaintext), binding(params.Scope, params.UserID, params.Key))
		if err != nil {
			return fmt.Errorf("encrypting the value: %w", err)
		}

		params.Ciphertext, params.KeyID = ciphertext, &keyID

		return nil
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encoding the value: %w", err)
	}

	params.Value = encoded

	return nil
}

// recordChange records instance_setting_changed, with the key only, when actor changed an instance setting. A user's
// change of their own settings is not a security event.
func (s *Service) recordChange(ctx context.Context, tx store.Tx, actor Actor, scope Scope, key string) error {
	if scope != ScopeInstance {
		return nil
	}

	err := securitylog.NewRecorder(tx, s.clock).Record(ctx, securitylog.Event{
		Kind:        securitylog.InstanceSettingChanged,
		ActorUserID: actor.UserID,
		IP:          actor.IP,
		Detail:      map[string]string{"key": key},
	})
	if err != nil {
		return fmt.Errorf("recording the %s event: %w", securitylog.InstanceSettingChanged, err)
	}

	return nil
}

// getSetting returns the stored setting, or nil when none is stored.
func getSetting(ctx context.Context, queries *dbq.Queries, scope Scope, owner uuid.UUID, key string,
) (*dbq.Setting, error) {
	row, err := queries.GetSetting(ctx, dbq.GetSettingParams{Scope: string(scope), Owner: owner, Key: key})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // no stored value is not an error: the default applies
	}

	if err != nil {
		return nil, fmt.Errorf("reading setting %s: %w", key, err)
	}

	return &row, nil
}

// view returns the view of the setting key declared by decl with its stored row, nil when none is stored. A stored
// row that does not fit the declaration, as when a declaration changed since it was written, is ignored and the
// default applies; a choice that is no longer offered is named (View.Retired).
func view(decl Declaration, key string, row *dbq.Setting) View {
	decl = decl.clone()
	result := View{
		Key: key, Type: decl.Type, Secret: decl.Secret(), Default: decl.Default,
		Choices: decl.Choices,
	}

	if decl.Type == TypeInteger {
		result.Minimum, result.Maximum = &decl.Minimum, &decl.Maximum
	}

	if decl.Secret() {
		if row != nil && row.Ciphertext != nil {
			result.Set, result.UpdatedAt = true, &row.UpdatedAt
		}

		return result
	}

	result.Value = decl.Default

	if row == nil || row.Value == nil {
		return result
	}

	if value, err := decl.Validate(row.Value); err == nil {
		result.Value, result.Set, result.UpdatedAt = value, true, &row.UpdatedAt
	} else if decl.Type == TypeChoice {
		result.Retired = storedText(row.Value)
	}

	return result
}

// storedText returns the text that raw, a stored value, holds, or none when it holds anything else.
func storedText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return ""
	}

	return text
}

// userID returns the user_id column of a setting of scope owned by owner: none for an instance setting.
func userID(scope Scope, owner uuid.UUID) *uuid.UUID {
	if scope == ScopeInstance {
		return nil
	}

	return &owner
}

// binding names the setting of a row for its ciphertext: the scope, the owner's ID in its canonical form, empty for
// the instance, and the key.
func binding(scope string, owner *uuid.UUID, key string) secrets.Binding {
	bound := secrets.Binding{Scope: scope, Name: key}
	if owner != nil {
		bound.Owner = owner.String()
	}

	return bound
}

// PasswordSignIn reports whether password sign-in is on, read in db, a pool or a transaction: the stored value of
// [PasswordSignInKey], or its default, on. It is for those who have no [Service], which needs nothing else of one.
func PasswordSignIn(ctx context.Context, db dbq.DBTX) (bool, error) {
	row, err := getSetting(ctx, dbq.New(db), ScopeInstance, uuid.Nil(), PasswordSignInKey)
	if err != nil {
		return false, err
	}

	// Read as every view of a setting is, so that this and [Service.BooleanIn] cannot disagree.
	on, ok := view(passwordSignInDeclaration(), PasswordSignInKey, row).Value.(bool)

	return on || !ok, nil
}
