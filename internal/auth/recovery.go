package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// recoveryCodeCount is how many recovery codes a user gets at a time.
	recoveryCodeCount = 10
	// recoveryCodeBytes is the randomness of a recovery code: 80 bits, 16 characters of base32.
	recoveryCodeBytes = 10
	// recoveryCodeGroup is the number of characters between the hyphens of a recovery code.
	recoveryCodeGroup = 4
)

// RenewRecoveryCodes makes ten new recovery codes for userID from session sessionID in place of all earlier ones,
// ends their other sessions, records recovery_codes_created and returns the codes, which are shown once. It returns
// [ErrNoSession] or
// [ErrReconfirmationRequired] without a recent sign-in and [ErrNoAuthenticator] without a confirmed authenticator.
func (a *Authenticators) RenewRecoveryCodes(
	ctx context.Context,
	userID, sessionID uuid.UUID,
	client ClientInfo,
) ([]string, error) {
	var codes []string

	err := a.db.InTx(ctx, func(tx store.Tx) error {
		if err := lockRecentSession(ctx, tx, userID, sessionID, a.clock.Now()); err != nil {
			return err
		}

		confirmed, err := dbq.New(tx).IsAuthenticatorConfirmed(ctx, userID)
		if err != nil {
			return fmt.Errorf("looking up the authenticator: %w", err)
		}

		if !confirmed {
			return ErrNoAuthenticator
		}

		if endErr := EndOtherSessions(ctx, tx, userID, sessionID); endErr != nil {
			return endErr
		}

		if codes, err = a.makeRecoveryCodes(ctx, tx, userID); err != nil {
			return err
		}

		return a.record(ctx, tx, securitylog.RecoveryCodesCreated, userID, client)
	})
	if err != nil {
		return nil, fmt.Errorf("making new recovery codes: %w", err)
	}

	return codes, nil
}

// UseRecoveryCodeIn accepts code as an unused recovery code of userID in tx, the caller's transaction, and uses it up.
// Case, spaces and hyphens do not matter. It returns [ErrWrongCode] for any other code. Of two transactions with one
// code, one succeeds. The caller locks the user's row first, limits the attempts and records recovery_code_used.
func (a *Authenticators) UseRecoveryCodeIn(ctx context.Context, tx store.Tx, userID uuid.UUID, code string) error {
	rows, err := dbq.New(tx).UseRecoveryCode(ctx, dbq.UseRecoveryCodeParams{
		UserID: userID, UsedAt: a.clock.Now(), CodeHash: hashRecoveryCode(code),
	})
	if err != nil {
		return fmt.Errorf("using the recovery code: %w", err)
	}

	if rows == 0 {
		return ErrWrongCode
	}

	return nil
}

// RecoveryCodesLeft returns how many recovery codes of userID are not used.
func (a *Authenticators) RecoveryCodesLeft(ctx context.Context, userID uuid.UUID) (int, error) {
	n, err := dbq.New(a.db).CountRecoveryCodesLeft(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("counting the recovery codes: %w", err)
	}

	return int(n), nil
}

// makeRecoveryCodes stores the hashes of ten new codes of userID in place of all earlier in tx and returns the codes as
// shown to the user, XXXX-XXXX-XXXX-XXXX.
func (a *Authenticators) makeRecoveryCodes(ctx context.Context, tx store.Tx, userID uuid.UUID) ([]string, error) {
	codes := make([]string, recoveryCodeCount)
	hashes := make([][]byte, recoveryCodeCount)

	for i := range codes {
		random, err := a.random.Bytes(recoveryCodeBytes)
		if err != nil {
			return nil, fmt.Errorf("making a recovery code: %w", err)
		}

		plain := base32.StdEncoding.EncodeToString(random)
		codes[i] = strings.Join([]string{
			plain[:recoveryCodeGroup], plain[recoveryCodeGroup : 2*recoveryCodeGroup],
			plain[2*recoveryCodeGroup : 3*recoveryCodeGroup], plain[3*recoveryCodeGroup:],
		}, "-")
		hashes[i] = hashRecoveryCode(plain)
	}

	queries := dbq.New(tx)

	if err := queries.DeleteRecoveryCodes(ctx, userID); err != nil {
		return nil, fmt.Errorf("deleting the earlier recovery codes: %w", err)
	}

	err := queries.CreateRecoveryCodes(ctx, dbq.CreateRecoveryCodesParams{UserID: userID, CodeHashes: hashes})
	if err != nil {
		return nil, fmt.Errorf("storing the recovery codes: %w", err)
	}

	return codes, nil
}

// hashRecoveryCode returns the SHA-256 of code in upper case without spaces and hyphens.
func hashRecoveryCode(code string) []byte {
	sum := sha256.Sum256([]byte(strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))))

	return sum[:]
}
