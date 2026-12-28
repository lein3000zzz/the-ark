package ports

import (
	"context"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Mail is a message to one address: its subject, and its body as plain text and as HTML.
// Subjects are logged and shown on locked screens, so they must not hold a code.
type Mail struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

// Mailer sends mail.
type Mailer interface {
	// SetUp says whether a mail server is configured.
	SetUp(ctx context.Context) (bool, error)
	// Send delivers one message, or says why it could not: domain.ErrMailNotSetUp, or an
	// error that wraps domain.ErrMailFailed.
	Send(ctx context.Context, m Mail) error
}

// MailServerSource gives the mail server as it is configured now, or domain.ErrMailNotSetUp.
type MailServerSource interface {
	MailServer(ctx context.Context) (domain.MailServer, error)
}
