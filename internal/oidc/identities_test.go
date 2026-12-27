package oidc_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/oidc"
	"github.com/Toshik1978/tonesmith/internal/store"
)

func TestIdentitiesListsTheUsersOwnLinkedIdentities(t *testing.T) {
	t.Parallel()

	f := newFlowFixture(t)
	ada := f.user(t, "ada@example.com", true)
	bob := f.user(t, "bob@example.com", true)
	f.linkIdentity(t, bob, f.provider, "bob-at-corp")

	if listed, err := f.flows.Identities(context.Background(), ada); err != nil || len(listed) != 0 {
		t.Fatalf("Identities before linking = %+v, %v; want none", listed, err)
	}

	session := f.session(t, ada)

	linked, err := f.run(t, linkInput(session), session)
	if err != nil {
		t.Fatalf("linking: %v", err)
	}

	f.clock.Advance(time.Hour)

	if _, err = f.run(t, signInInput(), nil); err != nil {
		t.Fatalf("signing in: %v", err)
	}

	listed, err := f.flows.Identities(context.Background(), ada)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}

	// The times come back from the database in its zone; compare them as instants.
	for i := range listed {
		listed[i].LinkedAt = listed[i].LinkedAt.UTC()
		if listed[i].LastUsedAt != nil {
			usedAt := listed[i].LastUsedAt.UTC()
			listed[i].LastUsedAt = &usedAt
		}
	}

	email, usedAt := fakeEmail, f.clock.Now().UTC()
	want := []oidc.LinkedIdentity{{
		ID: linked.IdentityID, ProviderSlug: corpSlug, ProviderName: "Corp ID", EmailHint: &email,
		LinkedAt: startedAt(), LastUsedAt: &usedAt,
	}}

	if !reflect.DeepEqual(listed, want) {
		t.Errorf("Identities = %+v, want %+v", listed, want)
	}
}

// An unlink and the removal of another way to sign in are made one at a time, so together they cannot take the last
// one.
func TestAnUnlinkBesideTheRemovalOfAnotherWayLeavesOne(t *testing.T) {
	t.Parallel()

	for _, way := range []string{"the password", "a passkey"} {
		for _, unlinkFirst := range []bool{true, false} {
			order := map[bool]string{true: ", the unlink first", false: ", the removal first"}[unlinkFirst]

			t.Run(way+order, func(t *testing.T) {
				t.Parallel()

				f := newProvidersFixture(t)
				acme := f.add(t, "acme", true)
				grace := f.user(t, "grace@example.com", false)
				identity := f.link(t, grace, acme.ID)
				session := f.session(t, grace)
				remove := f.removals(t)[way](grace, session.ID)
				flows := oidc.NewFlows(oidc.FlowsConfig{DB: store.NewDB(f.pool), Settings: f.settings, Clock: f.clock})
				unlink := func() error { return flows.Unlink(context.Background(), session, identity, adminClient()) }

				first, second := remove, unlink
				if unlinkFirst {
					first, second = unlink, remove
				}

				firstErr, secondErr := f.inTurn(t, first, second)
				requireNoError(t, firstErr)
				requireErrorIs(t, secondErr, auth.ErrLastSignInMethod)
			})
		}
	}
}
