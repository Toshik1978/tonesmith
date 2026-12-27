package accounts_test

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store"
)

// The tests in this file prove the account of a visitor whom a login in front of the service let in: 001/FR-001,
// 001/FR-037, 001/FR-042.

const visitor = "visitor@example.com"

// visit is a request of email that the login in front of the service let in at.
func (f *fixture) visit(email string, at time.Time) (accounts.User, error) {
	service := accounts.NewExternalSignIn(accounts.ExternalSignInConfig{
		DB: store.NewDB(f.pool), Clock: f.clock, Method: "cloudflare_access",
	})

	return service.Open(context.Background(), accounts.ExternalVisit{ //nolint:wrapcheck // compared with the sentinels
		Email: email, SignedInAt: at, Client: auth.ClientInfo{IP: netip.MustParseAddr("203.0.113.9")},
	})
}

func (f *fixture) mustVisit(t *testing.T, email string, at time.Time) accounts.User {
	t.Helper()

	user, err := f.visit(email, at)
	if err != nil {
		t.Fatalf("Open(%q): %v", email, err)
	}

	return user
}

func TestExternalSignInCreatesTheAccountOnTheFirstVisit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	created := f.mustVisit(t, visitor, issuedAt())

	if created.Email != visitor || created.DisplayName != "visitor" || !created.CreatedAt.Equal(issuedAt()) {
		t.Errorf("created %+v, want an account of %s named visitor", created, visitor)
	}

	if again := f.mustVisit(t, "Visitor@Example.com", issuedAt()); again != created {
		t.Errorf("the second visit opened %+v, want %+v", again, created)
	}

	if got := f.signIns(t); got != 1 {
		t.Fatalf("%d sign-ins recorded for two requests with one token, want 1", got)
	}

	if got, want := f.signInDetail(t), `{"method": "cloudflare_access"}`; got != want {
		t.Errorf("the event has the detail %s, want %s", got, want)
	}
}

func TestExternalSignInOpensAnAccountThatExists(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, token := f.issue(t, adminEmail)

	completion, err := f.links.CompleteLink(context.Background(), accounts.CompleteLinkInput{
		Token: token, DisplayName: goodName, Password: goodPassword,
	})
	if err != nil {
		t.Fatalf("CompleteLink: %v", err)
	}

	if user := f.mustVisit(t, adminEmail, issuedAt()); user.ID != completion.UserID || user.DisplayName != goodName {
		t.Errorf("opened %+v, want the account %v", user, completion.UserID)
	}
}

func TestExternalSignInRecordsEachNewSignIn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.mustVisit(t, visitor, issuedAt())

	later := issuedAt().Add(24 * time.Hour)
	f.clock.Set(later.Add(time.Minute))
	f.mustVisit(t, visitor, later)
	f.mustVisit(t, visitor, later)
	// Another device still has the older token.
	f.mustVisit(t, visitor, issuedAt())

	if got := f.signIns(t); got != 2 {
		t.Errorf("%d sign-ins recorded, want 2", got)
	}

	if f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND last_sign_in_at = $2", user.ID, later) != 1 {
		t.Errorf("the last sign-in is not at %v", later)
	}
}

// The clock of the login may run ahead of ours, by which the requests with one token must not each look like a new
// sign-in.
func TestExternalSignInIsRecordedOnceWhenItsClockRunsAhead(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for range 3 {
		f.mustVisit(t, visitor, issuedAt().Add(time.Minute))
		f.clock.Advance(time.Second)
	}

	if got := f.signIns(t); got != 1 {
		t.Errorf("%d sign-ins recorded for one token, want 1", got)
	}
}

func TestExternalSignInRefusesADisabledAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.mustVisit(t, visitor, issuedAt())

	f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", user.ID)

	f.clock.Advance(time.Hour)

	if _, err := f.visit(visitor, issuedAt().Add(time.Hour)); !errors.Is(err, accounts.ErrAccountDisabled) {
		t.Errorf("Open of a disabled account: error %v, want ErrAccountDisabled", err)
	}

	if got := f.signIns(t); got != 1 {
		t.Errorf("%d sign-ins recorded, want only the first", got)
	}
}

// A browser asks for the page and what is on it at once, so the first visit is several requests.
func TestExternalSignInCreatesOneAccountForRequestsAtOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	const requests = 8

	var wg sync.WaitGroup

	users, errs := make([]accounts.User, requests), make([]error, requests)

	for i := range requests {
		wg.Go(func() { users[i], errs[i] = f.visit(visitor, issuedAt()) })
	}

	wg.Wait()

	for i := range requests {
		if errs[i] != nil || users[i] != users[0] {
			t.Errorf("request %d opened %+v (error %v), want %+v", i, users[i], errs[i], users[0])
		}
	}

	if got := f.signIns(t); got != 1 {
		t.Errorf("%d sign-ins recorded, want 1", got)
	}
}

func TestExternalSignInNamesALongAddressInTheLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	user := f.mustVisit(t, strings.Repeat("a", 100)+"@example.com", issuedAt())

	if user.DisplayName != strings.Repeat("a", 80) {
		t.Errorf("display name %q, want the first 80 characters", user.DisplayName)
	}
}
