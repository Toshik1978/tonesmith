package auth

import (
	"context"
	"fmt"

	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// RequirePasswordSignIn returns [ErrPasswordSignInOff] while password sign-in is off, read in db. Whatever checks,
// hashes or sets a password asks first, so that nothing is done in vain, and asks again in the transaction that stores
// what the password did, under the lock of the user's row: turning password sign-in off locks the users, so it either
// waits for that transaction or is seen by it.
func RequirePasswordSignIn(ctx context.Context, db dbq.DBTX) error {
	on, err := settings.PasswordSignIn(ctx, db)
	if err != nil {
		return fmt.Errorf("reading whether password sign-in is on: %w", err)
	}

	if !on {
		return ErrPasswordSignInOff
	}

	return nil
}
