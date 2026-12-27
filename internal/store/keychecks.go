package store

import (
	"context"
	"fmt"

	"github.com/Toshik1978/tonesmith/internal/secrets"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// KeyChecks is the [secrets.KeyCheckStore] in the key_checks table.
type KeyChecks struct {
	queries *dbq.Queries
}

// NewKeyChecks returns the key check store on db, a pool, connection or transaction.
func NewKeyChecks(db dbq.DBTX) *KeyChecks {
	return &KeyChecks{queries: dbq.New(db)}
}

// List returns every stored key check in key ID order.
func (s *KeyChecks) List(ctx context.Context) ([]secrets.KeyCheck, error) {
	rows, err := s.queries.ListKeyChecks(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing key checks: %w", err)
	}

	checks := make([]secrets.KeyCheck, 0, len(rows))
	for _, row := range rows {
		checks = append(checks, secrets.KeyCheck{KeyID: row.KeyID, Canary: row.Canary, CreatedAt: row.CreatedAt})
	}

	return checks, nil
}

// Add stores check unless its key ID has a check already; the stored one is then kept.
func (s *KeyChecks) Add(ctx context.Context, check secrets.KeyCheck) error {
	err := s.queries.InsertKeyCheck(ctx, dbq.InsertKeyCheckParams{
		KeyID:     check.KeyID,
		Canary:    check.Canary,
		CreatedAt: check.CreatedAt,
	})
	if err != nil {
		return fmt.Errorf("inserting the key check of key %q: %w", check.KeyID, err)
	}

	return nil
}

// SettingKeys is the [secrets.KeyReferences] of the secret settings, the ciphertext in the settings table.
type SettingKeys struct {
	queries *dbq.Queries
}

// NewSettingKeys returns the key references of the settings on db, a pool, connection or transaction.
func NewSettingKeys(db dbq.DBTX) *SettingKeys {
	return &SettingKeys{queries: dbq.New(db)}
}

// KeyIDsInUse returns the IDs of the keys that stored secret settings are encrypted under.
func (s *SettingKeys) KeyIDsInUse(ctx context.Context) ([]string, error) {
	ids, err := s.queries.ListSettingKeyIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the encryption keys of stored settings: %w", err)
	}

	return ids, nil
}
