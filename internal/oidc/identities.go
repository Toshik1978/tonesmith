package oidc

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// LinkedIdentity is an identity linked to a user's account as that user sees it: never with its subject.
type LinkedIdentity struct {
	ID           uuid.UUID
	ProviderSlug string
	ProviderName string
	// EmailHint is the email the provider reported when the identity was linked, for display only; nil when none.
	EmailHint  *string
	LinkedAt   time.Time
	LastUsedAt *time.Time
}

// Identities returns the identities linked to the account of userID, the first linked first.
func (f *Flows) Identities(ctx context.Context, userID uuid.UUID) ([]LinkedIdentity, error) {
	rows, err := dbq.New(f.db).ListExternalIdentitiesForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("listing the linked identities: %w", err)
	}

	list := make([]LinkedIdentity, len(rows))
	for i := range rows {
		identity := &rows[i].ExternalIdentity
		list[i] = LinkedIdentity{
			ID: identity.ID, ProviderSlug: rows[i].ProviderSlug, ProviderName: rows[i].ProviderName,
			EmailHint: identity.EmailHint, LinkedAt: identity.LinkedAt, LastUsedAt: identity.LastUsedAt,
		}
	}

	return list, nil
}
