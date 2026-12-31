// Package export builds the archive of what the service stores about one user, in the format of docs/DATA-EXPORT.md:
// a ZIP of JSON files with the account, its sessions, linked identities and passkeys, the user's settings, their own
// libraries with entries and decisions, their songs with links and search sites, and the security events by or about
// them.
//
// The archive holds nothing that would let anyone act as the user or read what is kept secret: no password hash, no
// session or link token or the hash of one, and a secret setting only as set or not set. Nor does it hold other
// people's data: a security event says whether another person acted or was acted upon, never who. Of shared libraries
// it holds only what the user's songs have from them: the entries that are or were attached to a song, by the user
// or by the folder of their files, each with its id, kind and title, and the names of songs that come from their
// folders. The files of a library are named, not included.
package export

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/accounts"
	"github.com/Toshik1978/tonesmith/internal/auth"
	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/settings"
	"github.com/Toshik1978/tonesmith/internal/songs"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

// The name of the format and its version, which changes only for incompatible changes.
const (
	formatName    = "tonesmith-export"
	formatVersion = 1
)

// The files of the archive.
const (
	manifestFile       = "manifest.json"
	accountFile        = "account.json"
	sessionsFile       = "sessions.json"
	identitiesFile     = "identities.json"
	passkeysFile       = "passkeys.json"
	settingsFile       = "settings.json"
	libraryFile        = "library.json"
	songsFile          = "songs.json"
	securityEventsFile = "security-events.json"
)

// The parties of a security event as the archive names them: the user, or someone else, never who.
const (
	partySelf  = "self"
	partyOther = "other"
)

// Config holds what a [Builder] needs.
type Config struct {
	// DB is the database; each archive is read from one snapshot of it.
	DB *store.DB
	// Settings lists the user's settings.
	Settings *settings.Service
	// Songs brings the songs of the user up to date with the files before they are read.
	Songs *songs.Songs
	// Clock times the archive and the security event of the export.
	Clock clock.Clock
}

// Builder builds the archives. It is safe for concurrent use.
type Builder struct {
	db       *store.DB
	settings *settings.Service
	songs    *songs.Songs
	clock    clock.Clock
}

// NewBuilder returns a Builder built from cfg.
func NewBuilder(cfg Config) *Builder {
	return &Builder{db: cfg.DB, settings: cfg.Settings, songs: cfg.Songs, clock: cfg.Clock}
}

// Request is a signed-in user's request for the archive of their data.
type Request struct {
	// UserID is the signed-in user, whose data the archive holds.
	UserID uuid.UUID
	// SessionID is the session the request comes from, which the archive marks as the current one.
	SessionID uuid.UUID
	// Client is the client making the request; its address is recorded.
	Client auth.ClientInfo
}

// Archive is a built archive.
type Archive struct {
	// FileName is the name to download the archive under, with the date of the export in UTC.
	FileName string
	// Content is the ZIP archive.
	Content []byte
}

// Build builds the archive of req.UserID's data and records data_exported by and about the user, in the transaction
// the data is read in, so that an export is recorded if and only if it was built. The data is read from one snapshot,
// so the files agree with each other; the event of this export is not among them. The songs follow the files before the
// snapshot is taken, so that they are as the app would show them. It returns [accounts.ErrUserNotFound], recording
// nothing, when there is no such user.
func (b *Builder) Build(ctx context.Context, req Request) (Archive, error) {
	var (
		now     time.Time
		content []byte
	)

	if err := b.songs.Follow(ctx, req.UserID); err != nil {
		return Archive{}, fmt.Errorf("exporting a user's data: %w", err)
	}

	err := b.db.InSnapshot(ctx, func(tx store.Tx) error {
		// Taken here, as the transaction may start over: the date must not be older than the data.
		now = b.clock.Now().UTC()

		files, err := b.collect(ctx, tx, req, now)
		if err != nil {
			return err
		}

		if content, err = pack(files, now); err != nil {
			return err
		}

		err = securitylog.NewRecorder(tx, b.clock).Record(ctx, securitylog.Event{
			Kind: securitylog.DataExported, ActorUserID: req.UserID, TargetUserID: req.UserID, IP: req.Client.IP,
		})
		if err != nil {
			return fmt.Errorf("recording the export: %w", err)
		}

		return nil
	})
	if err != nil {
		return Archive{}, fmt.Errorf("exporting a user's data: %w", err)
	}

	return Archive{FileName: formatName + "-" + now.Format("20060102") + ".zip", Content: content}, nil
}

// file is one file of the archive: its name, and the data that becomes its JSON.
type file struct {
	name string
	data any
}

// collect reads the user's data in tx and returns the files of the archive, the manifest first.
func (b *Builder) collect(ctx context.Context, tx store.Tx, req Request, now time.Time) ([]file, error) {
	queries := dbq.New(tx)

	user, err := readAccount(ctx, queries, req.UserID)
	if err != nil {
		return nil, err
	}

	sessions, err := readSessions(ctx, queries, req, now)
	if err != nil {
		return nil, err
	}

	identities, err := readIdentities(ctx, queries, req.UserID)
	if err != nil {
		return nil, err
	}

	passkeys, err := readPasskeys(ctx, queries, req.UserID)
	if err != nil {
		return nil, err
	}

	userSettings, err := b.readSettings(ctx, tx, req.UserID)
	if err != nil {
		return nil, err
	}

	userLibrary, err := readLibrary(ctx, queries, req.UserID)
	if err != nil {
		return nil, err
	}

	userSongs, err := readSongs(ctx, queries, req.UserID)
	if err != nil {
		return nil, err
	}

	events, err := readSecurityEvents(ctx, queries, req.UserID, user.Email)
	if err != nil {
		return nil, err
	}

	data := []file{
		{name: accountFile, data: user},
		{name: sessionsFile, data: sessions},
		{name: identitiesFile, data: identities},
		{name: passkeysFile, data: passkeys},
		{name: settingsFile, data: userSettings},
		{name: libraryFile, data: userLibrary},
		{name: songsFile, data: userSongs},
		{name: securityEventsFile, data: events},
	}

	return withManifest(data, now), nil
}

// withManifest returns data after the manifest that names its files.
func withManifest(data []file, now time.Time) []file {
	names := make([]string, len(data))
	for i := range data {
		names[i] = data[i].name
	}

	contents := manifest{Format: formatName, Version: formatVersion, ExportedAt: now, Files: names}

	return append([]file{{name: manifestFile, data: contents}}, data...)
}

// pack encodes files as indented JSON into a ZIP archive, in order, each dated now.
func pack(files []file, now time.Time) ([]byte, error) {
	var buf bytes.Buffer

	archive := zip.NewWriter(&buf)

	for _, f := range files {
		writer, err := archive.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: now})
		if err != nil {
			return nil, fmt.Errorf("adding %s to the archive: %w", f.name, err)
		}

		encoder := json.NewEncoder(writer)
		encoder.SetIndent("", "  ")

		if err = encoder.Encode(f.data); err != nil {
			return nil, fmt.Errorf("writing %s to the archive: %w", f.name, err)
		}
	}

	if err := archive.Close(); err != nil {
		return nil, fmt.Errorf("closing the archive: %w", err)
	}

	return buf.Bytes(), nil
}

// manifest is manifest.json: what the archive is and which files it holds besides this one.
type manifest struct {
	Format     string    `json:"format"`
	Version    int       `json:"version"`
	ExportedAt time.Time `json:"exported_at"`
	Files      []string  `json:"files"`
}

// account is account.json. Whether the user has a password and an authenticator app is part of it; the password hash,
// the key of the app and the recovery codes never are.
type account struct {
	ID           uuid.UUID  `json:"id"`
	Email        string     `json:"email"`
	DisplayName  string     `json:"display_name"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
	LastSignInAt *time.Time `json:"last_sign_in_at"`
	HasPassword  bool       `json:"has_password"`
	// HasAuthenticator is false while a setup waits for its first code.
	HasAuthenticator bool `json:"has_authenticator"`
}

func readAccount(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) (account, error) {
	user, err := queries.GetUserByID(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return account{}, accounts.ErrUserNotFound
	}

	if err != nil {
		return account{}, fmt.Errorf("reading the account: %w", err)
	}

	credential, err := queries.GetPasswordChangeAccount(ctx, userID)
	if err != nil {
		return account{}, fmt.Errorf("reading whether the account has a password: %w", err)
	}

	hasAuthenticator, err := queries.IsAuthenticatorConfirmed(ctx, userID)
	if err != nil {
		return account{}, fmt.Errorf("reading whether the account has an authenticator: %w", err)
	}

	return account{
		ID:           user.ID,
		Email:        user.Email,
		DisplayName:  user.DisplayName,
		Status:       user.Status,
		CreatedAt:    user.CreatedAt.UTC(),
		LastSignInAt: utc(user.LastSignInAt),
		HasPassword:  credential.Hash != nil,

		HasAuthenticator: hasAuthenticator,
	}, nil
}

// session is an entry of sessions.json: never the token or its hash.
type session struct {
	ID                uuid.UUID `json:"id"`
	Current           bool      `json:"current"`
	CreatedAt         time.Time `json:"created_at"`
	AuthenticatedAt   time.Time `json:"authenticated_at"`
	LastUsedAt        time.Time `json:"last_used_at"`
	IdleExpiresAt     time.Time `json:"idle_expires_at"`
	AbsoluteExpiresAt time.Time `json:"absolute_expires_at"`
	Device            string    `json:"device"`
	IP                *string   `json:"ip"`
}

// readSessions returns the user's sessions that are valid at now, most recently used first.
func readSessions(ctx context.Context, queries *dbq.Queries, req Request, now time.Time) ([]session, error) {
	rows, err := queries.ListValidSessionsForUser(ctx, dbq.ListValidSessionsForUserParams{
		UserID: req.UserID, Now: now,
	})
	if err != nil {
		return nil, fmt.Errorf("reading the sessions: %w", err)
	}

	sessions := make([]session, len(rows))
	for i := range rows {
		row := &rows[i]
		sessions[i] = session{
			ID:                row.ID,
			Current:           row.ID == req.SessionID,
			CreatedAt:         row.CreatedAt.UTC(),
			AuthenticatedAt:   row.AuthenticatedAt.UTC(),
			LastUsedAt:        row.LastUsedAt.UTC(),
			IdleExpiresAt:     row.IdleExpiresAt.UTC(),
			AbsoluteExpiresAt: row.AbsoluteExpiresAt.UTC(),
			Device:            row.UserAgent,
		}

		if row.Ip != nil {
			ip := row.Ip.String()
			sessions[i].IP = &ip
		}
	}

	return sessions, nil
}

// identity is an entry of identities.json: a linked identity with the issuer and subject by which its provider knows
// the user.
type identity struct {
	ID           uuid.UUID  `json:"id"`
	ProviderSlug string     `json:"provider_slug"`
	ProviderName string     `json:"provider_name"`
	Issuer       string     `json:"issuer"`
	Subject      string     `json:"subject"`
	EmailHint    *string    `json:"email_hint"`
	LinkedAt     time.Time  `json:"linked_at"`
	LastUsedAt   *time.Time `json:"last_used_at"`
}

// readIdentities returns the user's linked identities, the first linked first.
func readIdentities(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) ([]identity, error) {
	rows, err := queries.ListExternalIdentitiesForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("reading the linked identities: %w", err)
	}

	identities := make([]identity, len(rows))
	for i := range rows {
		linked := &rows[i].ExternalIdentity
		identities[i] = identity{
			ID:           linked.ID,
			ProviderSlug: rows[i].ProviderSlug,
			ProviderName: rows[i].ProviderName,
			Issuer:       linked.Issuer,
			Subject:      linked.Subject,
			EmailHint:    linked.EmailHint,
			LinkedAt:     linked.LinkedAt.UTC(),
			LastUsedAt:   utc(linked.LastUsedAt),
		}
	}

	return identities, nil
}

// passkey is an entry of passkeys.json. The credential of the device, its ID and public key, stays out: it is of use to
// this service only.
type passkey struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// readPasskeys returns the user's passkeys, the first added first.
func readPasskeys(ctx context.Context, queries *dbq.Queries, userID uuid.UUID) ([]passkey, error) {
	rows, err := queries.ListPasskeys(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("reading the passkeys: %w", err)
	}

	passkeys := make([]passkey, len(rows))
	for i := range rows {
		passkeys[i] = passkey{
			ID: rows[i].ID, Name: rows[i].Name, CreatedAt: rows[i].CreatedAt.UTC(), LastUsedAt: utc(rows[i].LastUsedAt),
		}
	}

	return passkeys, nil
}

// setting is an entry of settings.json. The value of a secret is always null.
type setting struct {
	Key       string     `json:"key"`
	Type      string     `json:"type"`
	Secret    bool       `json:"secret"`
	Set       bool       `json:"set"`
	Value     any        `json:"value"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// readSettings returns the user's settings as they themselves see them: without the internal ones, and with the value
// in effect of each plain one. The view of a secret never has its value.
func (b *Builder) readSettings(ctx context.Context, tx store.Tx, userID uuid.UUID) ([]setting, error) {
	views, err := b.settings.ListIn(ctx, tx, settings.Actor{UserID: userID}, settings.ScopeUser)
	if err != nil {
		return nil, fmt.Errorf("reading the settings: %w", err)
	}

	list := make([]setting, len(views))
	for i := range views {
		view := &views[i]
		list[i] = setting{
			Key:       view.Key,
			Type:      string(view.Type),
			Secret:    view.Secret,
			Set:       view.Set,
			Value:     view.Value,
			UpdatedAt: utc(view.UpdatedAt),
		}
	}

	return list, nil
}

// securityEvent is an entry of security-events.json. Actor and Target are "self" when the user is that party, "other"
// when someone else is and null when there is none, or when that account has been deleted since.
type securityEvent struct {
	ID            uuid.UUID      `json:"id"`
	OccurredAt    time.Time      `json:"occurred_at"`
	Kind          string         `json:"kind"`
	Actor         *string        `json:"actor"`
	Target        *string        `json:"target"`
	IP            *string        `json:"ip"`
	CorrelationID string         `json:"correlation_id"`
	Detail        map[string]any `json:"detail"`
}

// readSecurityEvents returns the events by or about the user, oldest first: those that name them by ID, and those
// that name them by email, their address, from before they had an account.
func readSecurityEvents(ctx context.Context, queries *dbq.Queries, userID uuid.UUID, email string) (
	[]securityEvent, error,
) {
	rows, err := queries.ListSecurityEventsAboutUser(ctx, dbq.ListSecurityEventsAboutUserParams{
		UserID: userID, Email: auth.NormalizeEmail(email),
	})
	if err != nil {
		return nil, fmt.Errorf("reading the security events: %w", err)
	}

	events := make([]securityEvent, len(rows))
	for i := range rows {
		row := &rows[i]

		var detail map[string]any
		if err := json.Unmarshal(row.Detail, &detail); err != nil {
			return nil, fmt.Errorf("reading the detail of security event %s: %w", row.ID, err)
		}

		events[i] = securityEvent{
			ID:            row.ID,
			OccurredAt:    row.OccurredAt.UTC(),
			Kind:          row.Kind,
			Actor:         party(row.ActorUserID, userID, false, false),
			Target:        party(row.TargetUserID, userID, row.HasTargetEmail, row.NamesEmail),
			CorrelationID: row.CorrelationID,
			Detail:        detail,
		}

		if row.Ip != nil && showsAddress(row.ActorUserID, userID) {
			ip := row.Ip.String()
			events[i].IP = &ip
		}
	}

	return events, nil
}

// showsAddress reports whether the address of an event, whose actor is actor, is the user's to have: when they acted,
// or nobody did, as with a failed sign-in. The address of another person who acted is theirs, also once they are
// deleted.
func showsAddress(actor *uuid.UUID, userID uuid.UUID) bool {
	return actor == nil || *actor == userID
}

// party names a party of an event as userID sees it: "self" when it is them, by id or by their address
// (ownEmail), "other" when it is someone else, by id or by any address (byEmail), and nil when there is none.
func party(id *uuid.UUID, userID uuid.UUID, byEmail, ownEmail bool) *string {
	var name string

	switch {
	case ownEmail || (id != nil && *id == userID):
		name = partySelf
	case byEmail || id != nil:
		name = partyOther
	default:
		return nil
	}

	return &name
}

// utc returns t in UTC; nil stays nil.
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}

	u := t.UTC()

	return &u
}
