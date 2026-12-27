// Package auth holds the account security rules of ToneSmith: for now the rules and the hashing of passwords, the
// server-side sessions of signed-in users with their cookie, signing in with a password, throttled, and what users do
// to the security of their own account.
//
// Passwords are stored only as argon2id hashes in the PHC string format
// ($argon2id$v=19$m=…,t=…,p=…$salt$key, unpadded standard base64), so the parameters travel with each hash and
// can be raised later: [Hasher.NeedsRehash] reports a stored hash made with other parameters. A [PasswordPolicy]
// accepts passwords of 12 to 256 characters that are not among the 10,000 most common of that length; there are no
// composition rules.
//
// A session is named by a random token that only the browser holds; [Sessions] stores its SHA-256 and
// [SessionCookie] carries it.
package auth

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/subtle"
	_ "embed" // The common-password list is embedded.
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/Toshik1978/tonesmith/internal/clock"
)

// Password length limits, counted in characters (Unicode code points), not bytes.
const (
	MinPasswordLength = 12
	MaxPasswordLength = 256
)

// checkWait is how long a password waits for its turn. It is well under the minute that a request has to answer, also
// for a request that needs two turns.
const checkWait = 10 * time.Second

// argon2Version is the only argon2 version this package reads or writes (0x13).
const argon2Version = argon2.Version

// Ceilings on what a stored hash may ask of Verify, well above [DefaultHashParams], so that a corrupt or
// hostile hash is rejected as malformed instead of exhausting memory or time in argon2.
const (
	maxMemoryKiB   = 1024 * 1024 // 1 GiB
	maxIterations  = 64
	maxParallelism = 16
	maxSaltLength  = 64
	maxKeyLength   = 1024
)

var (
	// ErrWeakPassword is matched (with errors.Is) by every password policy violation.
	ErrWeakPassword = errors.New("auth: weak password")
	// ErrPasswordTooShort is returned for a password shorter than [MinPasswordLength] characters.
	ErrPasswordTooShort = fmt.Errorf("%w: shorter than %d characters", ErrWeakPassword, MinPasswordLength)
	// ErrPasswordTooLong is returned for a password longer than [MaxPasswordLength] characters.
	ErrPasswordTooLong = fmt.Errorf("%w: longer than %d characters", ErrWeakPassword, MaxPasswordLength)
	// ErrPasswordTooCommon is returned for a password on the embedded common-password list.
	ErrPasswordTooCommon = fmt.Errorf("%w: among the most common passwords", ErrWeakPassword)
	// ErrBusy is returned when a password waited [checkWait] for its turn and got none, because so many others are
	// hashed or verified. Nothing was checked.
	ErrBusy = errors.New("auth: too many passwords are being checked")
	// ErrMalformedHash is returned when a stored hash is not an argon2id PHC string this package can read.
	ErrMalformedHash = errors.New("auth: malformed password hash")
)

// commonPasswordsGzip is the gzip-compressed list of the 10,000 most common passwords of at least [MinPasswordLength]
// characters, one per line (SecLists, MIT licence; see NOTICE). Shorter ones are refused for their length, and a list
// of the most common passwords of any length has hardly any that are long enough.
//
//go:embed commonpasswords.txt.gz
var commonPasswordsGzip []byte

// HashParams are the argon2id cost parameters and sizes of a password hash.
type HashParams struct {
	// Memory is the memory cost in KiB.
	Memory uint32
	// Iterations is the time cost (number of passes).
	Iterations uint32
	// Parallelism is the number of lanes.
	Parallelism uint8
	// SaltLength is the salt size in bytes.
	SaltLength uint32
	// KeyLength is the derived key size in bytes.
	KeyLength uint32
}

// DefaultHashParams returns the production parameters: 64 MiB, 3 passes, 2 lanes, a 16-byte salt and a 32-byte
// key.
func DefaultHashParams() HashParams {
	return HashParams{Memory: 64 * 1024, Iterations: 3, Parallelism: 2, SaltLength: 16, KeyLength: 32}
}

// Hasher hashes and verifies passwords with argon2id, only so many at once: each takes [HashParams.Memory] while it
// runs, and anybody can send sign-ins, so without the limit a burst of them takes all the memory there is. It is safe
// for concurrent use.
type Hasher struct {
	random clock.Random
	params HashParams
	// places has room for as many values as passwords may be hashed or verified at once.
	places chan struct{}
}

// NewHasher returns a Hasher that writes hashes with params and draws salts from random. Production code passes
// [DefaultHashParams]; Iterations and Parallelism must be at least 1. At most checks passwords, at least 1, are
// hashed or verified at once.
func NewHasher(random clock.Random, params HashParams, checks int) *Hasher {
	return &Hasher{random: random, params: params, places: make(chan struct{}, checks)}
}

// Hash returns the argon2id PHC string of password under a fresh random salt. It waits for its turn while as many
// passwords as may be are hashed or verified, and returns [ErrBusy] when it gets none in time, or the error of ctx when
// that ends first.
func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	if err := h.takePlace(ctx); err != nil {
		return "", err
	}
	defer h.givePlace()

	salt, err := h.random.Bytes(int(h.params.SaltLength))
	if err != nil {
		return "", fmt.Errorf("read password salt: %w", err)
	}

	key := argon2.IDKey([]byte(password), salt, h.params.Iterations, h.params.Memory, h.params.Parallelism,
		h.params.KeyLength)

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2Version, h.params.Memory, h.params.Iterations,
		h.params.Parallelism, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// Verify reports whether password matches the stored hash encoded, using the parameters recorded in encoded and
// a constant-time comparison. It returns [ErrMalformedHash] when encoded cannot be read, and waits for its turn as
// [Hasher.Hash] does.
func (h *Hasher) Verify(ctx context.Context, password, encoded string) (bool, error) {
	stored, err := parseHash(encoded)
	if err != nil {
		return false, err
	}

	if err := h.takePlace(ctx); err != nil {
		return false, err
	}
	defer h.givePlace()

	key := argon2.IDKey([]byte(password), stored.salt, stored.params.Iterations, stored.params.Memory,
		stored.params.Parallelism, stored.params.KeyLength)

	return subtle.ConstantTimeCompare(key, stored.key) == 1, nil
}

// NeedsRehash reports whether the stored hash encoded was made with parameters other than the Hasher's, so the
// password should be hashed again once it has been verified. It returns [ErrMalformedHash] when encoded cannot
// be read.
func (h *Hasher) NeedsRehash(encoded string) (bool, error) {
	stored, err := parseHash(encoded)
	if err != nil {
		return false, err
	}

	return stored.params != h.params, nil
}

// takePlace waits for a place to hash or verify a password. Those that wait hold no memory of argon2 and are served in
// the order they came. The caller gives the place back with givePlace when it returns nil.
func (h *Hasher) takePlace(ctx context.Context) error {
	timeout := time.NewTimer(checkWait)
	defer timeout.Stop()

	select {
	case h.places <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting to check a password: %w", ctx.Err())
	case <-timeout.C:
		return ErrBusy
	}
}

// givePlace frees the memory of the password that is done and gives back the place that takePlace took. The collector
// would come by itself only once the heap has doubled, so without this the memory of several finished passwords is held
// beside those that run, and a small container dies of it. It is a few milliseconds next to the hundred of a hash.
func (h *Hasher) givePlace() {
	runtime.GC() //nolint:revive // See above: the memory must be free before the next password takes its own.

	<-h.places
}

// storedHash is a parsed argon2id PHC string.
type storedHash struct {
	salt   []byte
	key    []byte
	params HashParams
}

// parseHash reads an argon2id PHC string: $argon2id$v=19$m=<KiB>,t=<passes>,p=<lanes>$<salt>$<key>.
func parseHash(encoded string) (storedHash, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" ||
		parts[2] != "v="+strconv.Itoa(argon2Version) {
		return storedHash{}, ErrMalformedHash
	}

	params, err := parseCosts(parts[3])
	if err != nil {
		return storedHash{}, err
	}

	salt, saltErr := decodeSegment(parts[4], maxSaltLength)
	key, keyErr := decodeSegment(parts[5], maxKeyLength)

	if saltErr != nil || keyErr != nil {
		return storedHash{}, ErrMalformedHash
	}

	params.SaltLength = uint32(len(salt)) //nolint:gosec // At most maxSaltLength.
	params.KeyLength = uint32(len(key))   //nolint:gosec // At most maxKeyLength.

	return storedHash{salt: salt, key: key, params: params}, nil
}

// decodeSegment decodes an unpadded base64 salt or key segment of 1 to maxLength bytes.
func decodeSegment(segment string, maxLength int) ([]byte, error) {
	decoded, err := base64.RawStdEncoding.Strict().DecodeString(segment)
	if err != nil || len(decoded) == 0 || len(decoded) > maxLength {
		return nil, ErrMalformedHash
	}

	return decoded, nil
}

// parseCosts reads the "m=<KiB>,t=<passes>,p=<lanes>" segment of a PHC string, in that order. Argon2 needs at
// least one pass, one lane and 8 KiB per lane; costs above the ceilings are rejected too.
func parseCosts(segment string) (HashParams, error) {
	fields := strings.Split(segment, ",")
	if len(fields) != 3 {
		return HashParams{}, ErrMalformedHash
	}

	memory, memoryErr := parseCost(fields[0], "m=", 32)
	iterations, iterationsErr := parseCost(fields[1], "t=", 32)
	parallelism, parallelismErr := parseCost(fields[2], "p=", 8)

	if err := errors.Join(memoryErr, iterationsErr, parallelismErr); err != nil {
		return HashParams{}, ErrMalformedHash
	}

	if iterations < 1 || iterations > maxIterations || parallelism < 1 || parallelism > maxParallelism ||
		memory < 8*parallelism || memory > maxMemoryKiB {
		return HashParams{}, ErrMalformedHash
	}

	return HashParams{
		Memory:      uint32(memory),
		Iterations:  uint32(iterations),
		Parallelism: uint8(parallelism),
	}, nil
}

// parseCost reads one "<name>=<decimal>" field that must start with prefix and fit in bits.
func parseCost(field, prefix string, bits int) (uint64, error) {
	digits, ok := strings.CutPrefix(field, prefix)
	if !ok {
		return 0, ErrMalformedHash
	}

	value, err := strconv.ParseUint(digits, 10, bits)
	if err != nil {
		return 0, ErrMalformedHash
	}

	return value, nil
}

// PasswordPolicy decides whether a new password is acceptable. It is safe for concurrent use.
type PasswordPolicy struct {
	common map[string]struct{}
}

// NewPasswordPolicy returns a PasswordPolicy with the embedded common-password list loaded.
func NewPasswordPolicy() (*PasswordPolicy, error) {
	reader, err := gzip.NewReader(bytes.NewReader(commonPasswordsGzip))
	if err != nil {
		return nil, fmt.Errorf("open common password list: %w", err)
	}

	common := make(map[string]struct{}, 10_000)

	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		if line := scanner.Text(); line != "" {
			common[line] = struct{}{}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read common password list: %w", err)
	}

	return &PasswordPolicy{common: common}, nil
}

// Check returns nil when password is acceptable, or [ErrPasswordTooShort], [ErrPasswordTooLong] or
// [ErrPasswordTooCommon], all of which match [ErrWeakPassword]. Length counts characters, not bytes, and the
// common-password list is matched exactly, letter case included.
func (p *PasswordPolicy) Check(password string) error {
	switch length := utf8.RuneCountInString(password); {
	case length < MinPasswordLength:
		return ErrPasswordTooShort
	case length > MaxPasswordLength:
		return ErrPasswordTooLong
	}

	if _, common := p.common[password]; common {
		return ErrPasswordTooCommon
	}

	return nil
}
