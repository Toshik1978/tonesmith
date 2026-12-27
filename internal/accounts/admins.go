// Package accounts is the domain core of ToneSmith accounts: the accounts, who is an administrator, and the one-time
// setup link that creates an administrator's account.
package accounts

import (
	"slices"

	"github.com/Toshik1978/tonesmith/internal/auth"
)

// Admins decides who is an administrator. Administrator rights are never stored: a user is an administrator exactly
// when their email is in the configured list, and callers ask again each time, so a change of the list takes effect
// without touching any account.
type Admins struct {
	emails []string
}

// NewAdmins returns the administrators named by emails, the configured addresses. Later changes to the slice have no
// effect.
func NewAdmins(emails []string) Admins {
	normalized := make([]string, 0, len(emails))
	for _, email := range emails {
		normalized = append(normalized, auth.NormalizeEmail(email))
	}

	return Admins{emails: normalized}
}

// IsAdmin reports whether email is a configured administrator address, both taken in the spelling under which
// accounts are stored ([auth.NormalizeEmail]).
func (a Admins) IsAdmin(email string) bool {
	return slices.Contains(a.emails, auth.NormalizeEmail(email))
}
