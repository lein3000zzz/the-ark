package memstore

import (
	"context"
	"regexp"
	"sync"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

var _ ports.Mailer = (*Mailbox)(nil)

var codePattern = regexp.MustCompile(`(?m)^\d{6}$`)

// Mailbox is a mailer that keeps what it is given. It starts out without a mail server.
type Mailbox struct {
	mu    sync.Mutex
	ready bool
	err   error
	mails []ports.Mail
}

// Connect gives the mailbox a server. With an error, every message fails with it.
func (b *Mailbox) Connect(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.ready, b.err = true, err
}

// SetUp says whether Connect was called.
func (b *Mailbox) SetUp(context.Context) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.ready, nil
}

// Send keeps the message.
func (b *Mailbox) Send(_ context.Context, m ports.Mail) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.ready {
		return domain.ErrMailNotSetUp
	}

	if b.err != nil {
		return b.err
	}

	b.mails = append(b.mails, m)

	return nil
}

// Mails returns what was sent.
func (b *Mailbox) Mails() []ports.Mail {
	b.mu.Lock()
	defer b.mu.Unlock()

	return append([]ports.Mail(nil), b.mails...)
}

// LastCode returns the sign-in code of the last message, or nothing.
func (b *Mailbox) LastCode() string {
	mails := b.Mails()
	if len(mails) == 0 {
		return ""
	}

	return codePattern.FindString(mails[len(mails)-1].Text)
}
