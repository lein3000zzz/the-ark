package domain

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Limits on what an account may hold.
const (
	MinPasswordLength = 12
	MaxPasswordLength = 256
	MaxEmailLength    = 254
	MaxNameLength     = 100

	MinTrustedDeviceDays     = 1
	MaxTrustedDeviceDays     = 90
	DefaultTrustedDeviceDays = 30
)

// RoleAdmin may do everything. It is the only role so far.
const RoleAdmin = "admin"

// What can go wrong with accounts and sign-in.
var (
	// ErrNotFound means there is no such thing, or it belongs to someone else.
	ErrNotFound = errors.New("not found")
	// ErrChanged means that a result is about something as it was before someone changed it.
	ErrChanged = errors.New("this was changed in the meantime, try again")
	// ErrSetupDone means the first account exists already.
	ErrSetupDone = errors.New("the first account exists already")
	// ErrBadCredentials does not say which of the two was wrong.
	ErrBadCredentials = errors.New("email or password is wrong")
	// ErrWrongPassword is for someone signed in who confirms with their password.
	ErrWrongPassword = errors.New("the current password is wrong")
	// ErrSignedOut means there is no session, or it has ended.
	ErrSignedOut = errors.New("not signed in")
	// ErrWrongCode means the code was wrong and another may be tried.
	ErrWrongCode = errors.New("the code is wrong")
	// ErrChallengeOver means the sign-in has to start again from the password.
	ErrChallengeOver = errors.New("this sign-in has expired or had too many wrong codes, start again")
)

// InvalidError is input that cannot be accepted. Its text is for the person who sent it.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// Invalid returns an InvalidError.
func Invalid(format string, args ...any) error {
	return &InvalidError{Reason: fmt.Sprintf(format, args...)}
}

// InvalidIn says which of several things an InvalidError is about. Other errors are wrapped.
func InvalidIn(what string, err error) error {
	var invalid *InvalidError
	if errors.As(err, &invalid) {
		return Invalid("%s: %s", what, invalid.Reason)
	}

	return fmt.Errorf("%s: %w", what, err)
}

// RateLimitError means there were too many tries.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string { return "too many attempts, try again later" }

// Client is who a request came from and which way.
type Client struct {
	IP        string
	UserAgent string
	// DirectTailnet means a device on the tailnet connected by itself.
	DirectTailnet bool
	// ViaCloudflare and ViaTunnelProxy mean the request came from the public internet.
	ViaCloudflare  bool
	ViaTunnelProxy bool
}

// OnTailnet says whether the client may be trusted as a device of the tailnet. Any sign of
// the public internet rules it out.
func (c Client) OnTailnet() bool {
	return c.DirectTailnet && !c.ViaCloudflare && !c.ViaTunnelProxy
}

// SecuritySettings is how an account signs in.
type SecuritySettings struct {
	Email2FAEnabled        bool
	TailnetFastPathEnabled bool
	TrustedDeviceDays      int
}

// DefaultSecurity is what a new account starts with.
func DefaultSecurity() SecuritySettings {
	return SecuritySettings{Email2FAEnabled: true, TrustedDeviceDays: DefaultTrustedDeviceDays}
}

// Validate says what is wrong with the settings, if anything.
func (s SecuritySettings) Validate() error {
	if s.TrustedDeviceDays < MinTrustedDeviceDays || s.TrustedDeviceDays > MaxTrustedDeviceDays {
		return Invalid("a device can be trusted for %d to %d days", MinTrustedDeviceDays, MaxTrustedDeviceDays)
	}

	return nil
}

// User is an account.
type User struct {
	ID           uuid.UUID
	Email        string
	DisplayName  string
	PasswordHash string
	Role         string
	Security     SecuritySettings
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Session is one signed-in browser. Only a hash of its token is kept.
type Session struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	TokenHash  []byte
	UserAgent  string
	IP         string
	ViaTailnet bool
	ExpiresAt  time.Time
	LastSeenAt time.Time
	CreatedAt  time.Time
}

// Challenge is a sign-in whose password was right and that waits for a code.
type Challenge struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	TokenHash   []byte
	CodeHash    []byte
	Attempts    int
	MaxAttempts int
	ExpiresAt   time.Time
	CreatedAt   time.Time
}

// TrustedDevice is a browser that signs in without a code.
type TrustedDevice struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	TokenHash  []byte
	Label      string
	IP         string
	ExpiresAt  time.Time
	LastUsedAt time.Time
	CreatedAt  time.Time
}

// NormalizeEmail returns the address in the one form it is stored and looked up in.
func NormalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))

	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > MaxEmailLength {
		return "", Invalid("this is not an email address")
	}

	return email, nil
}

// NormalizeName returns a name that is fit to be shown on one line.
func NormalizeName(raw string) (string, error) {
	name := strings.TrimSpace(raw)

	if name == "" || utf8.RuneCountInString(name) > MaxNameLength || strings.ContainsFunc(name, unicode.IsControl) {
		return "", Invalid("a name has 1 to %d characters, on one line", MaxNameLength)
	}

	return name, nil
}

// ValidatePassword says what is wrong with a new password, if anything.
func ValidatePassword(password string) error {
	// Such as a file in another encoding. The sign-in page could never send it.
	if !utf8.ValidString(password) {
		return Invalid("a password must be UTF-8 text")
	}

	length := utf8.RuneCountInString(password)
	if length < MinPasswordLength || length > MaxPasswordLength {
		return Invalid("a password has %d to %d characters", MinPasswordLength, MaxPasswordLength)
	}

	return nil
}
