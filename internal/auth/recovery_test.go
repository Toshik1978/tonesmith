package auth_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/testutil"
)

var recoveryCodeFormat = regexp.MustCompile(`^[A-Z2-7]{4}(-[A-Z2-7]{4}){3}$`)

func (f *authenticatorFixture) useCode(code string) error {
	return f.db.InTx(context.Background(), func(tx store.Tx) error { //nolint:wrapcheck // compared with the sentinels
		return f.authenticators.UseRecoveryCodeIn(context.Background(), tx, f.ada, code)
	})
}

func (f *authenticatorFixture) left(t *testing.T) int {
	t.Helper()

	n, err := f.authenticators.RecoveryCodesLeft(context.Background(), f.ada)
	if err != nil {
		t.Fatalf("RecoveryCodesLeft: %v", err)
	}

	return n
}

func (f *authenticatorFixture) renew() ([]string, error) {
	codes, err := f.authenticators.RenewRecoveryCodes(context.Background(), f.ada, f.session.ID, authenticatorClient())
	f.registerCodes(codes)

	return codes, err //nolint:wrapcheck // compared with the sentinels
}

func (f *authenticatorFixture) storedCodes(t *testing.T) int {
	t.Helper()

	var n int

	err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM recovery_codes").Scan(&n)
	if err != nil {
		t.Fatalf("counting the recovery codes: %v", err)
	}

	return n
}

func TestConfirmingGivesTenRecoveryCodes(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)

	seen := map[string]bool{}

	for _, code := range f.codes {
		if !recoveryCodeFormat.MatchString(code) || seen[code] {
			t.Errorf("recovery code %q is malformed or repeated", code)
		}

		seen[code] = true
	}

	if len(f.codes) != 10 || f.left(t) != 10 {
		t.Errorf("got %d codes and %d left, want 10 and 10", len(f.codes), f.left(t))
	}

	var stored int

	err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM recovery_codes
		WHERE user_id = $1 AND code_hash = sha256(convert_to($2, 'UTF8'))`,
		f.ada, strings.ReplaceAll(f.codes[0], "-", "")).Scan(&stored)
	if err != nil || stored != 1 || f.storedCodes(t) != 10 {
		t.Errorf("hashes of the first code = %d, stored = %d, %v; want 1 and 10", stored, f.storedCodes(t), err)
	}
}

func TestARecoveryCodeWorksOnceAsTyped(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)

	typed := strings.ToLower(strings.ReplaceAll(f.codes[0], "-", " "))
	testutil.RegisterSecret(t, typed)
	if err := f.useCode(typed); err != nil {
		t.Fatalf("UseRecoveryCodeIn with %q: %v", typed, err)
	}

	for _, code := range []string{f.codes[0], strings.ReplaceAll(f.codes[0], "-", ""), "AAAA-AAAA-AAAA-AAAA", "123456"} {
		if err := f.useCode(code); !errors.Is(err, auth.ErrWrongCode) {
			t.Errorf("UseRecoveryCodeIn with %q = %v, want auth.ErrWrongCode", code, err)
		}
	}

	if n := f.left(t); n != 9 {
		t.Errorf("codes left = %d, want 9", n)
	}

	bob := f.createUser(t, bobEmail, adaPassword, f.hasher)

	err := f.db.InTx(context.Background(), func(tx store.Tx) error {
		return f.authenticators.UseRecoveryCodeIn(context.Background(), tx, bob, f.codes[1])
	})
	if !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("UseRecoveryCodeIn for another user = %v, want auth.ErrWrongCode", err)
	}
}

func TestNewRecoveryCodesReplaceTheEarlier(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)

	earlier := f.codes
	if err := f.useCode(earlier[0]); err != nil {
		t.Fatalf("UseRecoveryCodeIn: %v", err)
	}

	codes, err := f.renew()
	if err != nil || len(codes) != 10 || f.left(t) != 10 {
		t.Fatalf(
			"RenewRecoveryCodes = %d codes, %v, %d left; want 10 codes, no error, 10 left",
			len(codes),
			err,
			f.left(t),
		)
	}

	if err = f.useCode(earlier[1]); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("an earlier code after the renewal = %v, want auth.ErrWrongCode", err)
	}

	if err = f.useCode(codes[0]); err != nil {
		t.Errorf("a new code: %v", err)
	}

	events := f.events(t)
	if len(events) != 2 || events[1].Kind != "recovery_codes_created" || events[1].Actor != f.ada {
		t.Errorf("events = %+v, want authenticator_added and recovery_codes_created", events)
	}
}

func TestNewRecoveryCodesNeedARecentSignIn(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)
	f.clock.Advance(auth.ReconfirmationWindow + time.Second)

	if _, err := f.renew(); !errors.Is(err, auth.ErrReconfirmationRequired) {
		t.Errorf("RenewRecoveryCodes without a recent sign-in = %v, want auth.ErrReconfirmationRequired", err)
	}
}

func TestNewRecoveryCodesAndTheRemovalOfTheAuthenticatorEndTheOtherSessions(t *testing.T) {
	t.Parallel()

	for name, act := range map[string]func(f *authenticatorFixture) error{
		"new recovery codes": func(f *authenticatorFixture) error {
			_, err := f.renew()

			return err
		},
		"the removal": func(f *authenticatorFixture) error { return f.remove() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newAuthenticatorFixture(t)
			f.setUp(t)
			f.signedIn(t, f.ada, otherIP)

			if err := act(f); err != nil {
				t.Fatalf("%s: %v", name, err)
			}

			if ids := f.sessionIDs(t, f.ada); !ids[f.session.ID] || len(ids) != 1 {
				t.Errorf("ada's sessions = %v, want only the current one", ids)
			}
		})
	}
}

func TestNewRecoveryCodesNeedAConfirmedAuthenticator(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)

	if _, err := f.renew(); !errors.Is(err, auth.ErrNoAuthenticator) {
		t.Errorf("RenewRecoveryCodes without an authenticator = %v, want auth.ErrNoAuthenticator", err)
	}

	f.start(t)

	if _, err := f.renew(); !errors.Is(err, auth.ErrNoAuthenticator) {
		t.Errorf("RenewRecoveryCodes with a waiting setup = %v, want auth.ErrNoAuthenticator", err)
	}

	if n := f.left(t); n != 0 {
		t.Errorf("codes left = %d, want 0", n)
	}
}

func TestRemovingAnAuthenticatorDeletesItsRecoveryCodes(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)

	if err := f.remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	if n := f.left(t); n != 0 {
		t.Errorf("codes left after the removal = %d, want 0", n)
	}

	if err := f.useCode(f.codes[0]); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("a code after the removal = %v, want auth.ErrWrongCode", err)
	}
}

func TestOfTwoRequestsWithOneRecoveryCodeOneSucceeds(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)

	f.raceOnce(t, func(tx store.Tx) error {
		return f.authenticators.UseRecoveryCodeIn(context.Background(), tx, f.ada, f.codes[0])
	})

	if n := f.left(t); n != 9 {
		t.Errorf("codes left = %d, want 9", n)
	}
}

// Of two renewals at once the later one's codes stay, ten in all.
func TestRenewalsAtOnceLeaveTheCodesOfOne(t *testing.T) {
	t.Parallel()

	f := newAuthenticatorFixture(t)
	f.setUp(t)

	var codes [2][]string

	var errs [2]error

	f.overlap(t, f.ada,
		func() { codes[0], errs[0] = f.renew() },
		func() { codes[1], errs[1] = f.renew() },
	)

	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("RenewRecoveryCodes = %v and %v", errs[0], errs[1])
	}

	if err := f.useCode(codes[0][0]); !errors.Is(err, auth.ErrWrongCode) {
		t.Errorf("a code of the earlier renewal = %v, want auth.ErrWrongCode", err)
	}

	if err := f.useCode(codes[1][0]); err != nil || f.left(t) != 9 {
		t.Errorf("a code of the later renewal: %v, %d left; want 9", err, f.left(t))
	}
}
