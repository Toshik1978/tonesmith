package oidc_test

// The tests in this file prove the password sign-in switch: turning it off needs an enabled provider and an acting
// administrator who can sign in without a password, and counts who cannot (001/FR-033), and no race with a removal of
// a way to sign in leaves a stale decision behind (001/FR-025, 001/FR-030).

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/passkey"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// guarded returns a settings service on the fixture's database with the guard of password sign-in, as the service
// runs it.
func (f *flowFixture) guarded(t *testing.T) *settings.Service {
	t.Helper()

	return settings.NewService(settings.Config{
		DB: store.NewDB(f.pool), Registry: settings.Default(), Keyring: newKeyring(t), Clock: f.clock,
		Guards: []settings.Guard{oidc.PasswordSignInGuard()},
	})
}

func (f *flowFixture) adminActor() settings.Actor {
	return settings.Actor{UserID: f.admin, Admin: true}
}

// switchEvent returns the one recorded change of password sign-in.
func (f *flowFixture) switchEvent(t *testing.T) flowEvent {
	t.Helper()

	var found []flowEvent

	for _, event := range f.events(t, "instance_setting_changed") {
		if event.Detail["key"] == settings.PasswordSignInKey {
			found = append(found, event)
		}
	}

	if len(found) != 1 {
		t.Fatalf("events of the switch = %+v, want one", found)
	}

	return found[0]
}

// turn stores on as password sign-in through service on behalf of actor.
func turn(service *settings.Service, actor settings.Actor, on bool) error {
	raw, err := json.Marshal(on)
	if err != nil {
		return err //nolint:wrapcheck // a bool always encodes
	}

	_, err = service.Put(context.Background(), actor, settings.ScopeInstance, settings.PasswordSignInKey, raw)

	return err //nolint:wrapcheck // compared by the tests
}

func (f *flowFixture) requireSwitch(t *testing.T, want bool) {
	t.Helper()

	got, err := f.settings.Boolean(context.Background(), settings.ScopeInstance, uuid.Nil(), settings.PasswordSignInKey)
	if err != nil || got != want {
		t.Errorf("password sign-in = %v, %v; want %v", got, err, want)
	}
}

func TestAnAdministratorWithALinkedIdentityCanTurnPasswordSignInOffAndTheirSessionStays(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")
	ada := f.user(t, "ada@example.com", true)
	f.session(t, f.admin)
	f.session(t, ada)

	if err := turn(f.guarded(t), f.adminActor(), false); err != nil {
		t.Fatalf("turning password sign-in off: %v", err)
	}

	f.requireSwitch(t, false)

	if n := f.sessionCount(t, ada) + f.sessionCount(t, f.admin); n != 2 {
		t.Errorf("%d sessions, want both kept", n)
	}

	if n := f.count(t, "SELECT count(*) FROM password_credentials"); n != 2 {
		t.Errorf("%d passwords, want both kept", n)
	}

	event := f.switchEvent(t)
	if event.Actor == nil || *event.Actor != f.admin ||
		!reflect.DeepEqual(event.Detail, map[string]any{"key": settings.PasswordSignInKey}) {
		t.Errorf("event = %+v, want the key and the administrator", event)
	}
}

func TestPasswordSignInCannotBeTurnedOffWithoutAnEnabledProvider(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	service := f.guarded(t)
	f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")
	f.withPasskey(t, f.admin)
	f.disableProvider(t)

	// Said first, also to the operator, who has no way to sign in at all.
	for _, actor := range []settings.Actor{f.adminActor(), settings.OperatorActor()} {
		if err := turn(service, actor, false); !errors.Is(err, oidc.ErrNoEnabledProvider) {
			t.Errorf("turning it off as %+v = %v, want ErrNoEnabledProvider", actor, err)
		}
	}

	f.requireSwitch(t, true)

	for _, event := range f.events(t, "instance_setting_changed") {
		if event.Detail["key"] == settings.PasswordSignInKey {
			t.Errorf("event = %+v, want none", event)
		}
	}
}

func TestPasswordSignInCannotBeTurnedOffByAnAdministratorWhoWouldLoseTheirWayIn(t *testing.T) {
	t.Parallel()

	for name, prepare := range map[string]func(*testing.T, *flowFixture){
		"a password only": func(*testing.T, *flowFixture) {},
		"an identity at a disabled provider": func(t *testing.T, f *flowFixture) {
			t.Helper()

			f.linkIdentity(t, f.admin, f.addProvider(t, "old", "https://old.example.com", false), "admin-at-old")
		},
		"only the ways of another user": func(t *testing.T, f *flowFixture) {
			t.Helper()

			grace := f.user(t, "grace@example.com", false)
			f.linkIdentity(t, grace, f.provider, "grace-at-corp")
			f.withPasskey(t, grace)
		},
		"an account that is disabled meanwhile": func(t *testing.T, f *flowFixture) {
			t.Helper()

			f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")

			if _, err := f.pool.Exec(context.Background(), "UPDATE users SET status = 'disabled'"); err != nil {
				t.Fatalf("disabling: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			prepare(t, f)

			err := turn(f.guarded(t), f.adminActor(), false)
			if !errors.Is(err, oidc.ErrAdminIdentityRequired) {
				t.Errorf("turning it off = %v, want ErrAdminIdentityRequired", err)
			}

			f.requireSwitch(t, true)
		})
	}
}

func TestAPasskeyOfTheAdministratorIsEnoughToTurnPasswordSignInOff(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	f.withPasskey(t, f.admin)

	if err := turn(f.guarded(t), f.adminActor(), false); err != nil {
		t.Fatalf("turning password sign-in off with a passkey: %v", err)
	}

	f.requireSwitch(t, false)
}

func TestOnlyTheSwitchOffIsRefusedAndTheOperatorIsNoActor(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	service := f.guarded(t)
	f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")

	if err := turn(service, settings.OperatorActor(), false); !errors.Is(err, oidc.ErrAdminIdentityRequired) {
		t.Errorf("turning it off as the operator = %v, want ErrAdminIdentityRequired", err)
	}

	testutil.SetPasswordSignIn(t, f.pool, false)

	if _, err := f.pool.Exec(context.Background(), "DELETE FROM identity_providers"); err != nil {
		t.Fatalf("deleting the providers: %v", err)
	}

	if err := turn(service, settings.OperatorActor(), true); err != nil {
		t.Fatalf("turning it on as the operator: %v", err)
	}

	f.requireSwitch(t, true)

	event := f.switchEvent(t)
	if event.Actor != nil {
		t.Errorf("actor = %v, want none", event.Actor)
	}

	testutil.SetPasswordSignIn(t, f.pool, false)

	// Back to the default, which is on.
	err := service.Delete(context.Background(), f.adminActor(), settings.ScopeInstance, settings.PasswordSignInKey)
	if err != nil {
		t.Errorf("removing the stored value: %v", err)
	}

	f.requireSwitch(t, true)
}

func TestSeveralSettingsSavedAtOnceRunTheGuardToo(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)

	_, err := f.guarded(t).PutAll(context.Background(), f.adminActor(), []settings.Write{
		{Key: settings.PasswordSignInKey, Value: json.RawMessage("false")},
	})
	if !errors.Is(err, oidc.ErrAdminIdentityRequired) {
		t.Errorf("PutAll = %v, want ErrAdminIdentityRequired", err)
	}

	f.requireSwitch(t, true)
}

func TestTheStatusSaysWhyItCannotBeTurnedOffAndCountsWhoCouldNotSignIn(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ctx := context.Background()
	old := f.addProvider(t, "old", "https://old.example.com", false)

	status, err := f.providers().PasswordSignInStatus(ctx, f.admin)
	if err != nil || !status.On || !errors.Is(status.Refusal, oidc.ErrAdminIdentityRequired) {
		t.Fatalf("status = %+v, %v; want on and ErrAdminIdentityRequired", status, err)
	}

	f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")
	f.requireCounted(t, old)

	testutil.SetPasswordSignIn(t, f.pool, false)
	f.disableProvider(t)

	status, err = f.providers().PasswordSignInStatus(ctx, f.admin)
	if err != nil || status.On || !errors.Is(status.Refusal, oidc.ErrNoEnabledProvider) {
		t.Errorf("status = %+v, %v; want off and ErrNoEnabledProvider", status, err)
	}
}

// requireCounted adds users with and without a way to sign in while password sign-in is off, old being a disabled
// provider, and fails unless the status counts just those without one.
func (f *flowFixture) requireCounted(t *testing.T, old dbq.IdentityProvider) {
	t.Helper()

	ctx := context.Background()

	// A password only, and an identity at a disabled provider only: these two cannot sign in while it is off.
	f.user(t, "bob@example.com", true)
	f.linkIdentity(t, f.user(t, "carol@example.com", false), old, "carol-at-old")
	// A passkey signs in either way, so dave is not counted.
	f.withPasskey(t, f.user(t, "dave@example.com", true))
	// A disabled account signs in by no way.
	erin := f.user(t, "erin@example.com", true)

	if _, err := f.pool.Exec(ctx, "UPDATE users SET status = 'disabled' WHERE id = $1", erin); err != nil {
		t.Fatalf("disabling erin: %v", err)
	}

	status, err := f.providers().PasswordSignInStatus(ctx, f.admin)
	if err != nil || status.Refusal != nil || status.UsersWithoutIdentity != 2 {
		t.Errorf("status = %+v, %v; want no refusal and 2 users", status, err)
	}
}

// switchRace is one change that takes a way to sign in away from the administrator, who turns password sign-in off
// at the same time.
type switchRace struct {
	// change prepares what it needs and returns it.
	change func(t *testing.T, f *flowFixture) func() error
	// refused is what the change answers when the switch was turned first.
	refused error
}

func switchRaces() map[string]switchRace {
	return map[string]switchRace{
		"unlinking their identity": {
			refused: auth.ErrLastSignInMethod,
			change: func(t *testing.T, f *flowFixture) func() error {
				t.Helper()

				identity := f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")
				session := *f.session(t, f.admin)

				return func() error {
					return f.flows.Unlink(context.Background(), session, identity.ID, testClient())
				}
			},
		},
		"removing their passkey": {
			refused: auth.ErrLastSignInMethod,
			change: func(t *testing.T, f *flowFixture) func() error {
				t.Helper()

				f.withPasskey(t, f.admin)
				session := *f.session(t, f.admin)

				var id uuid.UUID
				if err := f.pool.QueryRow(context.Background(), "SELECT id FROM passkeys").Scan(&id); err != nil {
					t.Fatalf("reading the passkey: %v", err)
				}

				passkeys, err := passkey.New(passkey.Config{
					DB: store.NewDB(f.pool), Sessions: f.sessions, Settings: f.settings, PublicURL: flowPublicURL,
					Clock: f.clock,
				})
				if err != nil {
					t.Fatalf("passkey.New: %v", err)
				}

				return func() error {
					return passkeys.Remove(context.Background(), f.admin, session.ID, id, testClient())
				}
			},
		},
		"disabling the provider": {
			refused: auth.ErrPasswordSignInOff,
			change: func(t *testing.T, f *flowFixture) func() error {
				t.Helper()

				// The administrator keeps a passkey, so only the provider itself is in question.
				f.withPasskey(t, f.admin)

				return func() error {
					_, err := f.providers().Update(context.Background(), f.admin, f.provider.ID, oidc.ProviderInput{
						Slug: corpSlug, DisplayName: "Corp ID", ClientID: f.provider.ClientID,
						Scopes: f.provider.Scopes, Enabled: new(false),
					}, testClient())

					return err //nolint:wrapcheck // compared by the test
				}
			},
		},
	}
}

// holding runs first and second while a transaction of its own holds what hold locks, so that first is under way and
// waits when second starts, and both finish once it is released.
func (f *flowFixture) holding(t *testing.T, hold string, first, second func() error) (error, error) {
	t.Helper()

	ctx := context.Background()

	holder, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	t.Cleanup(func() { _ = holder.Rollback(ctx) })

	if _, err = holder.Exec(ctx, hold); err != nil {
		t.Fatalf("holding: %v", err)
	}

	firstDone, secondDone := make(chan error, 1), make(chan error, 1)

	go func() { firstDone <- first() }()

	testutil.AwaitLockWaiters(t, f.pool, 1)

	go func() { secondDone <- second() }()

	testutil.AwaitLockWaiters(t, f.pool, 2)

	if err = holder.Rollback(ctx); err != nil {
		t.Fatalf("releasing: %v", err)
	}

	return <-firstDone, <-secondDone
}

// The events table is what both sides write last: holding it keeps the first one inside its transaction, with all its
// locks taken and nothing committed.
const holdEvents = "LOCK TABLE security_events IN EXCLUSIVE MODE"

func TestARemovalUnderWayMakesTurningPasswordSignInOffSeeWhatItLeft(t *testing.T) {
	t.Parallel()

	for name, race := range switchRaces() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			change := race.change(t, f)
			service := f.guarded(t)

			changed, turned := f.holding(t, holdEvents, change, func() error {
				return turn(service, f.adminActor(), false)
			})
			if changed != nil {
				t.Errorf("the change = %v, want done", changed)
			}

			// Without a provider the refusal names that; otherwise the administrator has no way left.
			if !errors.Is(turned, oidc.ErrAdminIdentityRequired) && !errors.Is(turned, oidc.ErrNoEnabledProvider) {
				t.Errorf("turning it off = %v, want a refusal", turned)
			}

			f.requireSwitch(t, true)
		})
	}
}

func TestAChangeThatStartsWhilePasswordSignInIsTurnedOffSeesItOff(t *testing.T) {
	t.Parallel()

	for name, race := range switchRaces() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFlowFixture(t)
			change := race.change(t, f)
			service := f.guarded(t)

			turned, changed := f.holding(t, holdEvents, func() error {
				return turn(service, f.adminActor(), false)
			}, change)
			if turned != nil {
				t.Errorf("turning it off = %v, want done", turned)
			}

			requireError(t, changed, race.refused)
			f.requireSwitch(t, false)
		})
	}
}

// An account that joins by an invite with a password has no row to lock yet; the switch waits for it, or it for the
// switch.
func TestAnInviteCompletedWithAPasswordAndTheSwitchRunOneAfterAnother(t *testing.T) {
	t.Parallel()

	join := func(f *flowFixture, invite issuedInvite) func() error {
		return func() error {
			_, err := f.links.CompleteLink(context.Background(), accounts.CompleteLinkInput{
				Token: invite.token, DisplayName: "Newcomer", Password: "a long enough passphrase",
				Client: testClient(),
			})

			return err //nolint:wrapcheck // compared by the test
		}
	}

	for _, joinFirst := range []bool{true, false} {
		f := newFlowFixture(t)
		testutil.RegisterSecret(t, "a long enough passphrase")
		f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")
		invite := f.invite(t, inviteeEmail)
		service := f.guarded(t)
		off := func() error { return turn(service, f.adminActor(), false) }

		if joinFirst {
			joined, turned := f.holding(t, holdEvents, join(f, invite), off)
			if joined != nil || turned != nil {
				t.Errorf("join = %v, turn off = %v; want both done", joined, turned)
			}

			continue
		}

		turned, joined := f.holding(t, holdEvents, off, join(f, invite))
		if turned != nil {
			t.Errorf("turning it off = %v, want done", turned)
		}

		requireError(t, joined, auth.ErrPasswordSignInOff)

		if !f.inviteOpen(t, invite) {
			t.Error("the invite is used up")
		}
	}
}

// passwordUse is something done with a password while an administrator turns password sign-in off.
type passwordUse struct {
	// prepare makes what the use needs and returns it.
	prepare func(t *testing.T, f *flowFixture) func() error
}

func passwordUses() map[string]passwordUse {
	const password = "a long enough passphrase"

	hasher := auth.NewHasher(
		clock.NewFakeRandom(),
		auth.HashParams{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32},
		2,
	)

	return map[string]passwordUse{
		"signing in": {prepare: func(t *testing.T, f *flowFixture) func() error {
			t.Helper()

			testutil.RegisterSecret(t, password)
			ada := f.user(t, "ada@example.com", false)

			hash, err := hasher.Hash(t.Context(), password)
			if err != nil {
				t.Fatalf("Hash: %v", err)
			}

			err = f.queries.UpsertPasswordCredential(t.Context(), dbq.UpsertPasswordCredentialParams{
				UserID: ada, Hash: hash, UpdatedAt: startedAt(),
			})
			if err != nil {
				t.Fatalf("UpsertPasswordCredential: %v", err)
			}

			signIn, err := auth.NewPasswordSignIn(t.Context(), auth.PasswordSignInConfig{
				DB: store.NewDB(f.pool), Hasher: hasher, Throttle: auth.NewThrottle(store.NewDB(f.pool), f.clock, nil),
				Sessions: f.sessions, Clock: f.clock,
				Authenticators: auth.NewAuthenticators(auth.AuthenticatorsConfig{
					DB: store.NewDB(f.pool), Settings: f.settings, Clock: f.clock, Random: clock.NewFakeRandom(),
				}),
			})
			if err != nil {
				t.Fatalf("NewPasswordSignIn: %v", err)
			}

			return func() error {
				result, err := signIn.SignIn(context.Background(), auth.SignInInput{
					Email: "ada@example.com", Password: password, Client: testClient(),
				})
				if result.Token != "" {
					testutil.RegisterSecret(t, result.Token)
				}

				return err //nolint:wrapcheck // compared by the test
			}
		}},
		"setting a first password": {prepare: func(t *testing.T, f *flowFixture) func() error {
			t.Helper()

			testutil.RegisterSecret(t, password)

			policy, err := auth.NewPasswordPolicy()
			if err != nil {
				t.Fatalf("NewPasswordPolicy: %v", err)
			}

			account := auth.NewAccount(auth.AccountConfig{
				DB: store.NewDB(f.pool), Hasher: hasher, Policy: policy,
				Throttle: auth.NewThrottle(store.NewDB(f.pool), f.clock, nil), Clock: f.clock,
			})
			session := f.session(t, f.user(t, "ada@example.com", false))

			return func() error {
				return account.ChangePassword(context.Background(), auth.ChangePasswordInput{
					UserID: session.UserID, SessionID: session.ID, NewPassword: password, Client: testClient(),
				})
			}
		}},
		"issuing a reset link": {prepare: func(t *testing.T, f *flowFixture) func() error {
			t.Helper()

			ada := f.user(t, "ada@example.com", true)

			return func() error {
				_, url, err := f.links.IssueResetLink(context.Background(), f.issuing(t, f.admin), ada, testClient())
				if _, token, found := strings.Cut(url, "#"); found {
					testutil.RegisterSecret(t, token)
				}

				return err //nolint:wrapcheck // compared by the test
			}
		}},
		"completing a reset link": {prepare: func(t *testing.T, f *flowFixture) func() error {
			t.Helper()

			testutil.RegisterSecret(t, password)
			ada := f.user(t, "ada@example.com", true)

			_, url, err := f.links.IssueResetLink(t.Context(), f.issuing(t, f.admin), ada, testClient())
			if err != nil {
				t.Fatalf("IssueResetLink: %v", err)
			}

			_, token, _ := strings.Cut(url, "#")
			testutil.RegisterSecret(t, token)

			return func() error {
				completion, err := f.links.CompleteLink(context.Background(), accounts.CompleteLinkInput{
					Token: token, Password: password, Client: testClient(),
				})
				if completion.Token != "" {
					testutil.RegisterSecret(t, completion.Token)
				}

				return err //nolint:wrapcheck // compared by the test
			}
		}},
	}
}

// A use of a password that is under way is done before the switch is turned, and one that starts while it is being
// turned waits for it and is refused.
func TestAUseOfAPasswordAndTheSwitchRunOneAfterAnother(t *testing.T) {
	t.Parallel()

	for name, use := range passwordUses() {
		for _, useFirst := range []bool{true, false} {
			order := map[bool]string{true: "the use first", false: "the switch first"}[useFirst]

			t.Run(name+", "+order, func(t *testing.T) {
				t.Parallel()

				f := newFlowFixture(t)
				f.linkIdentity(t, f.admin, f.provider, "admin-at-corp")
				act := use.prepare(t, f)
				service := f.guarded(t)
				off := func() error { return turn(service, f.adminActor(), false) }

				var used, turned, want error

				if useFirst {
					used, turned = f.holding(t, holdEvents, act, off)
				} else {
					turned, used = f.holding(t, holdEvents, off, act)
					want = auth.ErrPasswordSignInOff
				}

				if turned != nil {
					t.Errorf("turning it off = %v, want done", turned)
				}

				if !errors.Is(used, want) {
					t.Errorf("the use = %v, want %v", used, want)
				}

				f.requireSwitch(t, false)
			})
		}
	}
}
