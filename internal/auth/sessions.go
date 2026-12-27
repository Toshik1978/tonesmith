package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/securitylog"
	"github.com/Toshik1978/tonesmith/internal/store"
	"github.com/Toshik1978/tonesmith/internal/store/dbq"
)

const (
	// touchInterval is how stale a session's last use must be before a request records a new one, so a busy
	// session costs at most one write a minute.
	touchInterval = time.Minute
	// maxUserAgentLength is the most characters of the User-Agent header kept as a session's device description
	// (sessions.user_agent).
	maxUserAgentLength = 200
	// userStatusActive is the users.status of an account that may use its sessions.
	userStatusActive = "active"
)

// ErrNoSession is returned for a token that does not name a valid session (unknown, past either expiry, or
// belonging to a user who is not active), for a session ID that is not one of the given user's sessions, and for a
// session that ended before its use could be recorded. The cases are deliberately indistinguishable.
var ErrNoSession = errors.New("auth: no such session")

// SessionsConfig holds what a [Sessions] service needs.
type SessionsConfig struct {
	// DB is the database the sessions are stored in.
	DB *store.DB
	// Clock times creation, use and expiry.
	Clock clock.Clock
	// Random supplies the session tokens.
	Random clock.Random
	// IdleTimeout ends a session this long after its last use (SESSION_IDLE_TIMEOUT).
	IdleTimeout time.Duration
	// AbsoluteTimeout ends a session this long after it was created, however much it is used
	// (SESSION_ABSOLUTE_TIMEOUT).
	AbsoluteTimeout time.Duration
}

// Sessions creates, validates, touches and ends server-side sessions. A session is named by a random
// token that only the browser holds, in the session cookie; the database stores the token's SHA-256, so a leaked
// database yields no usable session. It is safe for concurrent use.
type Sessions struct {
	db              *store.DB
	clock           clock.Clock
	random          clock.Random
	idleTimeout     time.Duration
	absoluteTimeout time.Duration
}

// Session describes a stored session without its token. Times are in UTC.
type Session struct {
	// ID identifies the session to its owner; unlike the token it grants nothing.
	ID uuid.UUID
	// UserID is the user the session signs in.
	UserID uuid.UUID
	// CreatedAt is when the user signed in.
	CreatedAt time.Time
	// AuthenticatedAt is when the user last proved who they are in this session.
	AuthenticatedAt time.Time
	// LastUsedAt is when the session was last used, recorded at most once a minute.
	LastUsedAt time.Time
	// IdleExpiresAt is when the session ends unless used before; it never passes AbsoluteExpiresAt.
	IdleExpiresAt time.Time
	// AbsoluteExpiresAt is when the session ends however much it is used.
	AbsoluteExpiresAt time.Time
	// UserAgent describes the device: the client's User-Agent, cleaned and cut to 200 characters.
	UserAgent string
	// IP is the client address last seen using the session; the zero Addr when unknown.
	IP netip.Addr
}

// ClientInfo is what a request tells about the client using a session.
type ClientInfo struct {
	// UserAgent is the request's User-Agent header, as sent.
	UserAgent string
	// IP is the client address as the HTTP layer resolved it (honouring trusted proxies); the zero Addr when
	// unknown.
	IP netip.Addr
	// BrowserMark is the mark that the request carries in the cookie of a known browser ([KnownBrowsers]), unchecked;
	// empty when it carries none.
	BrowserMark string
}

// NewSessions returns a Sessions service built from cfg.
func NewSessions(cfg SessionsConfig) *Sessions {
	return &Sessions{
		db:              cfg.DB,
		clock:           cfg.Clock,
		random:          cfg.Random,
		idleTimeout:     cfg.IdleTimeout,
		absoluteTimeout: cfg.AbsoluteTimeout,
	}
}

// Create signs userID in: it stores a new session authenticated now, used by client, and returns it with its
// token. The token goes into the session cookie and nowhere else; it must never be logged or stored.
func (s *Sessions) Create(ctx context.Context, userID uuid.UUID, client ClientInfo) (Session, string, error) {
	return s.create(ctx, s.db, userID, client, s.clock.Now())
}

// CreateIn signs userID in like [Sessions.Create], in tx, so that the session exists only with what the sign-in stores
// beside it.
func (s *Sessions) CreateIn(ctx context.Context, tx store.Tx, userID uuid.UUID, client ClientInfo) (
	Session, string, error,
) {
	return s.create(ctx, tx, userID, client, s.clock.Now())
}

// SignInIn completes a sign-in of userID, who proved who they are at authenticatedAt, in tx, which has locked their
// row: it records
// the time of the sign-in, creates the session and records sign_in_succeeded with detail, which says how they did. It
// returns [ErrAccountNotActive], changing nothing, when the account is disabled or gone.
func (s *Sessions) SignInIn(
	ctx context.Context,
	tx store.Tx,
	userID uuid.UUID,
	client ClientInfo,
	authenticatedAt time.Time,
	detail map[string]string,
) (Session, string, error) {
	rows, err := dbq.New(tx).SetUserLastSignIn(ctx, dbq.SetUserLastSignInParams{
		ID: userID, LastSignInAt: s.clock.Now(),
	})
	if err != nil {
		return Session{}, "", fmt.Errorf("recording the sign-in time: %w", err)
	}

	if rows == 0 {
		return Session{}, "", ErrAccountNotActive
	}

	session, token, err := s.create(ctx, tx, userID, client, authenticatedAt)
	if err != nil {
		return Session{}, "", err
	}

	err = securitylog.NewRecorder(tx, s.clock).Record(ctx, securitylog.Event{
		Kind: securitylog.SignInSucceeded, ActorUserID: userID, TargetUserID: userID, IP: client.IP, Detail: detail,
	})
	if err != nil {
		return Session{}, "", fmt.Errorf("recording the sign-in: %w", err)
	}

	return session, token, nil
}

// Validate returns the session that token names if it is valid now: both expiry times are in the future and its
// user is active. Otherwise it returns [ErrNoSession]. It does not record the use; see [Sessions.Touch].
func (s *Sessions) Validate(ctx context.Context, token string) (Session, error) {
	if token == "" {
		return Session{}, ErrNoSession
	}

	row, err := dbq.New(s.db).GetSessionAndUserStatusByTokenHash(ctx, hashToken(token))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNoSession
	}

	if err != nil {
		return Session{}, fmt.Errorf("looking up the session: %w", err)
	}

	now := s.clock.Now()
	if row.UserStatus != userStatusActive || !now.Before(row.Session.IdleExpiresAt) ||
		!now.Before(row.Session.AbsoluteExpiresAt) {
		return Session{}, ErrNoSession
	}

	return describeSession(row.Session), nil
}

// Touch records that client used session now, which [Sessions.Validate] returned: the last use, the client
// address, and the idle expiry that follows (never past the absolute expiry). To keep writes rare it does nothing
// while the recorded last use is less than a minute old. An unknown client address keeps the recorded one. It
// returns the session as now recorded, or [ErrNoSession] when a write finds that the session no longer exists or
// has expired.
func (s *Sessions) Touch(ctx context.Context, session Session, client ClientInfo) (Session, error) {
	now := s.clock.Now()
	if now.Sub(session.LastUsedAt) < touchInterval {
		return session, nil
	}

	session.LastUsedAt = now
	session.IdleExpiresAt = s.idleExpiry(now, session.AbsoluteExpiresAt)

	if ip := storedIP(client.IP); ip != nil {
		session.IP = *ip
	}

	rows, err := dbq.New(s.db).TouchSession(ctx, dbq.TouchSessionParams{
		ID:            session.ID,
		UserID:        session.UserID,
		LastUsedAt:    session.LastUsedAt,
		IdleExpiresAt: session.IdleExpiresAt,
		Ip:            storedIP(session.IP),
	})
	if err != nil {
		return Session{}, fmt.Errorf("recording the session use: %w", err)
	}

	if rows == 0 {
		return Session{}, ErrNoSession
	}

	return session, nil
}

// Delete ends session id of userID, for example on sign-out. It returns [ErrNoSession] when id is not one of
// userID's sessions, so no user can end another's.
func (s *Sessions) Delete(ctx context.Context, userID, id uuid.UUID) error {
	rows, err := dbq.New(s.db).DeleteSession(ctx, dbq.DeleteSessionParams{ID: id, UserID: userID})
	if err != nil {
		return fmt.Errorf("deleting the session: %w", err)
	}

	if rows == 0 {
		return ErrNoSession
	}

	return nil
}

// SignOut ends session id of userID at the user's request from client, and records the signed_out security event, both
// or neither. It returns [ErrNoSession], recording nothing, when id is not one of userID's sessions.
func (s *Sessions) SignOut(ctx context.Context, userID, id uuid.UUID, client ClientInfo) error {
	err := s.db.InTx(ctx, func(tx store.Tx) error {
		rows, txErr := dbq.New(tx).DeleteSession(ctx, dbq.DeleteSessionParams{ID: id, UserID: userID})
		if txErr != nil {
			return fmt.Errorf("deleting the session: %w", txErr)
		}

		if rows == 0 {
			return ErrNoSession
		}

		return securitylog.NewRecorder(tx, s.clock).Record(ctx, securitylog.Event{
			Kind: securitylog.SignedOut, ActorUserID: userID, TargetUserID: userID, IP: client.IP,
		})
	})
	if err != nil {
		return fmt.Errorf("signing out: %w", err)
	}

	return nil
}

// create stores a new session of userID on db, who proved who they are at authenticatedAt.
func (s *Sessions) create(
	ctx context.Context,
	db dbq.DBTX,
	userID uuid.UUID,
	client ClientInfo,
	authenticatedAt time.Time,
) (Session, string, error) {
	token, err := clock.NewToken(s.random)
	if err != nil {
		return Session{}, "", fmt.Errorf("generating the session token: %w", err)
	}

	now := s.clock.Now()
	absoluteExpiresAt := now.Add(s.absoluteTimeout)

	row, err := dbq.New(db).CreateSession(ctx, dbq.CreateSessionParams{
		ID:                uuid.NewV7(),
		TokenHash:         hashToken(token),
		UserID:            userID,
		CreatedAt:         now,
		AuthenticatedAt:   authenticatedAt,
		LastUsedAt:        now,
		IdleExpiresAt:     s.idleExpiry(now, absoluteExpiresAt),
		AbsoluteExpiresAt: absoluteExpiresAt,
		UserAgent:         deviceDescription(client.UserAgent),
		Ip:                storedIP(client.IP),
	})
	if err != nil {
		return Session{}, "", fmt.Errorf("storing the session: %w", err)
	}

	return describeSession(row), token, nil
}

// idleExpiry returns when a session used at usedAt ends without further use: one idle timeout later, but never
// after its absolute expiry.
func (s *Sessions) idleExpiry(usedAt, absoluteExpiresAt time.Time) time.Time {
	expiry := usedAt.Add(s.idleTimeout)
	if expiry.After(absoluteExpiresAt) {
		return absoluteExpiresAt
	}

	return expiry
}

// deviceDescription cleans a User-Agent header for storage and display: invalid UTF-8 and control characters
// removed, surrounding space trimmed, and cut to 200 characters (sessions.user_agent).
func deviceDescription(userAgent string) string {
	cleaned := strings.ToValidUTF8(userAgent, "")
	cleaned = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}

		return r
	}, cleaned))

	if utf8.RuneCountInString(cleaned) <= maxUserAgentLength {
		return cleaned
	}

	return string([]rune(cleaned)[:maxUserAgentLength])
}

// storedIP returns ip as the sessions.ip column holds it: an IPv4-mapped IPv6 address as IPv4, without an IPv6
// zone, and nil (NULL) when ip is unknown.
func storedIP(ip netip.Addr) *netip.Addr {
	if !ip.IsValid() {
		return nil
	}

	stored := ip.Unmap().WithZone("")

	return &stored
}

// describeSession returns the token-free description of a stored session, with its times in UTC like the clock's.
func describeSession(row dbq.Session) Session {
	session := Session{
		ID:                row.ID,
		UserID:            row.UserID,
		CreatedAt:         row.CreatedAt.UTC(),
		AuthenticatedAt:   row.AuthenticatedAt.UTC(),
		LastUsedAt:        row.LastUsedAt.UTC(),
		IdleExpiresAt:     row.IdleExpiresAt.UTC(),
		AbsoluteExpiresAt: row.AbsoluteExpiresAt.UTC(),
		UserAgent:         row.UserAgent,
	}

	if row.Ip != nil {
		session.IP = *row.Ip
	}

	return session
}

// hashToken returns the SHA-256 of a session token, the only form in which tokens are stored.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))

	return sum[:]
}
