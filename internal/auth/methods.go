package auth

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

var (
	// ErrLastSignInMethod is returned for a removal that would leave its user with no way to sign in.
	ErrLastSignInMethod = errors.New("auth: the last sign-in method cannot be removed")
	// ErrPasswordSignInOff is returned for what cannot be done while password sign-in is off: anything with a
	// password, and taking away the last enabled identity provider.
	ErrPasswordSignInOff = errors.New("auth: password sign-in is off")
)

// CanSignIn reports whether userID has a way to sign in: a password while passwordsCount, which is whether password
// sign-in is on; a passkey, which counts whether it is on or off; or an identity at an enabled provider. It is the one
// rule on what a way to sign in is, so that everything that takes one away agrees.
//
// Who takes a way away locks the user's row first, removes, asks here and undoes the removal on false: the lock makes
// two removals run one after another, so that the later one sees what the earlier one left. queries is of a pool or of
// a transaction.
func CanSignIn(ctx context.Context, queries *dbq.Queries, userID uuid.UUID, passwordsCount bool) (bool, error) {
	can, err := queries.CanSignIn(ctx, dbq.CanSignInParams{UserID: userID, PasswordsCount: passwordsCount})
	if err != nil {
		return false, fmt.Errorf("looking up the ways to sign in: %w", err)
	}

	return can, nil
}
