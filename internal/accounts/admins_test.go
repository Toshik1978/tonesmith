package accounts_test

import (
	"testing"

	"github.com/Toshik1978/tonesmith/internal/accounts"
)

// Administrator rights follow from the configured addresses alone (001/FR-002). An address is compared in the one
// spelling under which accounts are stored and found.
func TestAdminsIsAdminMatchesTheConfiguredListIgnoringCase(t *testing.T) {
	t.Parallel()

	admins := accounts.NewAdmins([]string{"admin@example.com", "ops@example.com"})

	tests := []struct {
		email string
		want  bool
	}{
		{"admin@example.com", true},
		{"Admin@Example.COM", true},
		{"ops@example.com", true},
		{"user@example.com", false},
		{"", false},
		{" admin@example.com\t", true},
		{"adm in@example.com", false},
		{"admin@example.com.evil.example", false},
	}

	for _, tt := range tests {
		if got := admins.IsAdmin(tt.email); got != tt.want {
			t.Errorf("IsAdmin(%q) = %v, want %v", tt.email, got, tt.want)
		}
	}
}

func TestAdminsWithNoConfiguredEmailsHasNoAdministrator(t *testing.T) {
	t.Parallel()

	if accounts.NewAdmins(nil).IsAdmin("admin@example.com") {
		t.Error("IsAdmin = true with an empty administrator list")
	}
}

func TestAdminsKeepsItsOwnCopyOfTheList(t *testing.T) {
	t.Parallel()

	emails := []string{"admin@example.com"}
	admins := accounts.NewAdmins(emails)
	emails[0] = "intruder@example.com"

	if !admins.IsAdmin("admin@example.com") || admins.IsAdmin("intruder@example.com") {
		t.Error("changing the caller's slice changed who is an administrator")
	}
}
