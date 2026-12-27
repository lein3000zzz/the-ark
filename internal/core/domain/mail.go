package domain

import (
	"errors"
	"net"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MailSecurity is how the connection to the mail server is secured.
type MailSecurity string

// The ways to secure the connection.
const (
	// MailSTARTTLS starts in the clear and refuses to go on without TLS.
	MailSTARTTLS MailSecurity = "starttls"
	// MailTLS uses TLS from the first byte.
	MailTLS MailSecurity = "tls"
	// MailPlain has no encryption at all.
	MailPlain MailSecurity = "none"
)

const (
	maxPort             = 65535
	maxHostLength       = 253
	maxMailUsername     = 320
	maxMailPasswordSize = 1024
)

// What can go wrong with mail.
var (
	ErrMailNotSetUp = errors.New("no mail server is set up")
	// ErrMailFailed is wrapped with the mail server's answer, which is for the admin alone.
	ErrMailFailed = errors.New("the mail was not sent")
	// ErrMailPasswordUnreadable means the password was stored under another ARK_SECRET_KEY.
	ErrMailPasswordUnreadable = errors.New("the saved mail password cannot be read, enter it again")
)

// MailSettings is how to reach the mail server and who mail comes from, apart from the
// password.
type MailSettings struct {
	Host        string
	Port        int
	Security    MailSecurity
	Username    string
	FromAddress string
	FromName    string
}

// MailServer is everything needed to send. It holds the password, so it never leaves the
// server.
type MailServer struct {
	MailSettings

	Password string
}

// Normalize returns the settings ready to be stored, or says what is wrong with them.
func (s MailSettings) Normalize() (MailSettings, error) {
	s.Host = strings.ToLower(strings.TrimSpace(s.Host))
	s.Username = strings.TrimSpace(s.Username)
	s.FromName = strings.TrimSpace(s.FromName)

	if !validHost(s.Host) {
		return MailSettings{}, Invalid("the mail server must be a host name or an address, without a port")
	}

	if s.Port < 1 || s.Port > maxPort {
		return MailSettings{}, Invalid("the mail server's port must be from 1 to %d", maxPort)
	}

	switch s.Security {
	case MailSTARTTLS, MailTLS, MailPlain:
	default:
		return MailSettings{}, Invalid("the security must be one of starttls, tls and none")
	}

	if len(s.Username) > maxMailUsername || strings.ContainsFunc(s.Username, unicode.IsControl) {
		return MailSettings{}, Invalid("the mail user name is too long or has control characters")
	}

	from, err := NormalizeEmail(s.FromAddress)
	if err != nil {
		return MailSettings{}, Invalid("the From address is not an email address")
	}

	s.FromAddress = from

	if utf8.RuneCountInString(s.FromName) > MaxNameLength || strings.ContainsFunc(s.FromName, unicode.IsControl) {
		return MailSettings{}, Invalid("the From name must be at most %d characters, on one line", MaxNameLength)
	}

	return s, nil
}

// ValidateMailPassword says what is wrong with a mail server's password, if anything.
func ValidateMailPassword(password string) error {
	if len(password) > maxMailPasswordSize || strings.ContainsAny(password, "\r\n\x00") {
		return Invalid("the mail password is too long or has line breaks")
	}

	return nil
}

func validHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}

	if host == "" || len(host) > maxHostLength || strings.HasPrefix(host, "-") {
		return false
	}

	return !strings.ContainsFunc(host, func(r rune) bool {
		return r != '.' && r != '-' && r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z')
	})
}
