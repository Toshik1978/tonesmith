// Package securitylog records security events: the audit trail of who did what to whom, when and from where.
//
// A [Recorder] writes one row per event. It works on whatever database handle it is given, so a caller that changes
// something security-relevant (disables a user, ends sessions, changes a setting) builds the recorder on its own
// transaction and the event is stored atomically with the change: both happen or neither does.
package securitylog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/observability"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// Kind says what happened. The values are the kinds of the security_events table, which accepts no other.
type Kind string

// The kinds of security events.
const (
	SignInSucceeded        Kind = "sign_in_succeeded"
	SignInFailed           Kind = "sign_in_failed"
	SignedOut              Kind = "signed_out"
	SessionsEnded          Kind = "sessions_ended"
	InviteIssued           Kind = "invite_issued"
	InviteRevoked          Kind = "invite_revoked"
	InviteUsed             Kind = "invite_used"
	SetupLinkIssued        Kind = "setup_link_issued"
	ResetLinkIssued        Kind = "reset_link_issued"
	ResetLinkRevoked       Kind = "reset_link_revoked"
	PasswordChanged        Kind = "password_changed"
	DisplayNameChanged     Kind = "display_name_changed"
	UserDisabled           Kind = "user_disabled"
	UserEnabled            Kind = "user_enabled"
	UserDeleted            Kind = "user_deleted"
	IdentityLinked         Kind = "identity_linked"
	IdentityUnlinked       Kind = "identity_unlinked"
	InstanceSettingChanged Kind = "instance_setting_changed"
	ProviderChanged        Kind = "provider_changed"
	AccountDeleted         Kind = "account_deleted"
	DataExported           Kind = "data_exported"
)

// The kinds about the ways a user signs in: about and by the user, and never with the name of a passkey, a key or a
// code. An authenticator may also be removed by an administrator, or by the operator, who is no actor.
const (
	// AuthenticatorAdded says that a user confirmed an authenticator app.
	AuthenticatorAdded Kind = "authenticator_added"
	// AuthenticatorRemoved says that the authenticator app of a user was removed, by the user, an administrator or the
	// operator.
	AuthenticatorRemoved Kind = "authenticator_removed"
	// RecoveryCodesCreated says that new recovery codes were made, in place of all earlier ones.
	RecoveryCodesCreated Kind = "recovery_codes_created"
	// RecoveryCodeUsed says that a user signed in with a recovery code.
	RecoveryCodeUsed Kind = "recovery_code_used"
	// PasskeyAdded says that a user added a passkey.
	PasskeyAdded Kind = "passkey_added"
	// PasskeyRemoved says that a user removed a passkey.
	PasskeyRemoved Kind = "passkey_removed"
	// PasswordRemoved says that a user removed their password.
	PasswordRemoved Kind = "password_removed"
)

// The kinds about libraries: by an administrator, about the user whose library it is, and never with its folder.
const (
	// LibraryConnected says that a folder was connected as a library.
	LibraryConnected Kind = "library_connected"
	// LibraryShared says that a library was shared with everyone, by an actor who confirmed the right to do so.
	LibraryShared Kind = "library_shared"
	// LibraryUnshared says that a library that was shared became that of the target alone.
	LibraryUnshared Kind = "library_unshared"
	// LibraryDisconnected says that a library was removed, with its entries.
	LibraryDisconnected Kind = "library_disconnected"
	// LibraryAddingAllowed says that the target may add files to the folder of their library.
	LibraryAddingAllowed Kind = "library_adding_allowed"
	// LibraryAddingEnded says that the target may not do so any more.
	LibraryAddingEnded Kind = "library_adding_ended"
)

var (
	// ErrUnknownKind is returned by [Recorder.Record] for an event whose kind is not one of the documented kinds.
	ErrUnknownKind = errors.New("securitylog: unknown event kind")
	// ErrTargetEmailNotAllowed is returned by [Recorder.Record] for an event that carries a target email though its
	// kind is neither about a setup link or an invite nor a failed sign-in: those alone can concern somebody without
	// an account, and every other event identifies its target by user ID.
	ErrTargetEmailNotAllowed = errors.New(
		"securitylog: target email is only for setup link, invite and failed sign-in events",
	)
	// ErrAddressInDetail is returned by [Recorder.Record] for an event whose detail holds an email address.
	ErrAddressInDetail = errors.New("securitylog: the detail must not hold an email address")
)

// Kinds returns every kind, in the order of the table.
func Kinds() []Kind {
	return []Kind{
		SignInSucceeded,
		SignInFailed,
		SignedOut,
		SessionsEnded,
		InviteIssued,
		InviteRevoked,
		InviteUsed,
		SetupLinkIssued,
		ResetLinkIssued,
		ResetLinkRevoked,
		PasswordChanged,
		DisplayNameChanged,
		UserDisabled,
		UserEnabled,
		UserDeleted,
		IdentityLinked,
		IdentityUnlinked,
		InstanceSettingChanged,
		ProviderChanged,
		AccountDeleted,
		DataExported,
		AuthenticatorAdded,
		AuthenticatorRemoved,
		RecoveryCodesCreated,
		RecoveryCodeUsed,
		PasskeyAdded,
		PasskeyRemoved,
		PasswordRemoved,
		LibraryConnected,
		LibraryShared,
		LibraryUnshared,
		LibraryDisconnected,
		LibraryAddingAllowed,
		LibraryAddingEnded,
	}
}

// allowsTargetEmail reports whether events of kind may concern someone who has no account, and so may carry their
// email.
func (k Kind) allowsTargetEmail() bool {
	return slices.Contains([]Kind{SetupLinkIssued, InviteIssued, InviteRevoked, InviteUsed, SignInFailed}, k)
}

// Event is one security event to record. Only Kind is required.
type Event struct {
	// Kind says what happened.
	Kind Kind
	// ActorUserID is the user who did it; [uuid.Nil] when no user did, such as a failed sign-in or a job.
	ActorUserID uuid.UUID
	// TargetUserID is the user it was done to; [uuid.Nil] when there is none.
	TargetUserID uuid.UUID
	// TargetEmail is the email of somebody without an account: whom a setup link or an invite is for, or the address
	// of a failed sign-in that no account has. A user who has an account is named by TargetUserID instead. It is
	// accepted only for the kinds of those events.
	TargetEmail string
	// IP is the address the action came from; the zero value when unknown.
	IP netip.Addr
	// Detail holds extras such as a setting key or a provider slug. It MUST NOT contain personal data, secret
	// values, passwords, tokens, one-time links or personal settings values: every administrator may read it and it
	// is not encrypted. It is flat text so that no record of a user or of a configuration can be put in whole, and
	// an email address in a key or a value is refused; the rest is up to the caller.
	Detail map[string]string
}

// Recorder writes security events to the database it was built on.
type Recorder struct {
	queries *dbq.Queries
	clock   clock.Clock
}

// NewRecorder returns a Recorder on db, a pool, connection or transaction; build it on a transaction to store the
// events together with the change they describe. The event time comes from c.
func NewRecorder(db dbq.DBTX, c clock.Clock) *Recorder {
	return &Recorder{queries: dbq.New(db), clock: c}
}

// Record stores event, timed by the recorder's clock and labelled with the correlation ID found in ctx, if any.
// It returns [ErrUnknownKind], [ErrTargetEmailNotAllowed] or [ErrAddressInDetail] for an event that must not be
// stored, and an error when the write fails. Nothing is stored in those cases.
func (r *Recorder) Record(ctx context.Context, event Event) error {
	if !slices.Contains(Kinds(), event.Kind) {
		return fmt.Errorf("%w: %q", ErrUnknownKind, event.Kind)
	}

	if event.TargetEmail != "" && !event.Kind.allowsTargetEmail() {
		return fmt.Errorf("%w: %s", ErrTargetEmailNotAllowed, event.Kind)
	}

	detail, err := encodeDetail(event.Detail)
	if err != nil {
		return fmt.Errorf("encoding the detail of a %s event: %w", event.Kind, err)
	}

	id := uuid.NewV7()

	err = r.queries.InsertSecurityEvent(ctx, dbq.InsertSecurityEventParams{
		ID:            id,
		OccurredAt:    r.clock.Now(),
		Kind:          string(event.Kind),
		ActorUserID:   optionalID(event.ActorUserID),
		TargetUserID:  optionalID(event.TargetUserID),
		TargetEmail:   optionalText(event.TargetEmail),
		Ip:            optionalAddr(event.IP),
		CorrelationID: observability.CorrelationID(ctx),
		Detail:        detail,
	})
	if err != nil {
		return fmt.Errorf("storing a %s event: %w", event.Kind, err)
	}

	return nil
}

// encodeDetail returns detail as a JSON object; no detail is an empty object.
func encodeDetail(detail map[string]string) ([]byte, error) {
	if len(detail) == 0 {
		return []byte("{}"), nil
	}

	for key, value := range detail {
		// The error repeats neither: the address must not reach the logs through it.
		if strings.Contains(key, "@") || strings.Contains(value, "@") {
			return nil, ErrAddressInDetail
		}
	}

	encoded, err := json.Marshal(detail)
	if err != nil {
		return nil, fmt.Errorf("marshaling JSON: %w", err)
	}

	return encoded, nil
}

func optionalID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil() {
		return nil
	}

	return &id
}

func optionalText(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

func optionalAddr(addr netip.Addr) *netip.Addr {
	if !addr.IsValid() {
		return nil
	}

	return &addr
}
