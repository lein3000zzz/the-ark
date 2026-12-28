// Package mailer sends mail through an SMTP server, such as Stalwart, with go-mail.
package mailer

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	gomail "github.com/wneessen/go-mail"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	sendTimeout   = 30 * time.Second
	maxAnswerText = 300
	messageIDSize = 16
)

var _ ports.Mailer = (*SMTP)(nil)

// SMTP serves ports.Mailer. It asks for the mail server's settings for each message, so a
// change applies to the next one. The server's certificate is always checked.
type SMTP struct {
	source  ports.MailServerSource
	rootCAs *x509.CertPool // nil: the system's
	timeout time.Duration
	log     logging.Logger
}

// New returns a mailer that sends through the server that source names.
func New(source ports.MailServerSource, log logging.Logger) *SMTP {
	return &SMTP{source: source, timeout: sendTimeout, log: log.With("component", "mailer")}
}

// SetUp says whether there is a mail server to send through. A password that cannot be read
// counts: there is a server, and sending says what is wrong.
func (s *SMTP) SetUp(ctx context.Context) (bool, error) {
	_, err := s.source.MailServer(ctx)

	switch {
	case err == nil, errors.Is(err, domain.ErrMailPasswordUnreadable):
		return true, nil
	case errors.Is(err, domain.ErrMailNotSetUp):
		return false, nil
	default:
		return false, err
	}
}

// Send delivers one message.
func (s *SMTP) Send(ctx context.Context, m ports.Mail) error {
	server, err := s.source.MailServer(ctx)
	if errors.Is(err, domain.ErrMailPasswordUnreadable) {
		return fmt.Errorf("%w: %w", domain.ErrMailFailed, err)
	}

	if err != nil {
		return err
	}

	msg, err := compose(server, m)
	if err != nil {
		return err
	}

	client, err := gomail.NewClient(server.Host, s.options(server)...)
	if err != nil {
		return fmt.Errorf("%w: %s", domain.ErrMailFailed, answer(err, server.Password))
	}

	start := time.Now()

	if err := s.deliver(ctx, client, msg); err != nil {
		reason := answer(err, server.Password)
		s.log.Warn(ctx, "mail not sent", "host", server.Host, "subject", m.Subject, logging.KeyError, reason)

		return fmt.Errorf("%w: %s", domain.ErrMailFailed, reason)
	}

	s.log.Info(ctx, "mail sent", "host", server.Host, "subject", m.Subject, "took", time.Since(start).String())

	return nil
}

// deliver gives up when ctx ends. The library heeds it only while it connects: after that, a
// server that says nothing would hold the caller for as long as its own limits allow. What is
// left behind ends with those.
func (s *SMTP) deliver(ctx context.Context, client *gomail.Client, msg *gomail.Msg) error {
	done := make(chan error, 1)

	go func() {
		err := client.DialAndSendWithContext(ctx, msg)
		if err != nil && msg.IsDelivered() {
			// The server has taken the message and only the goodbye failed.
			s.log.Debug(ctx, "the mail server closed the connection early")

			err = nil
		}

		done <- err
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return errors.New("the mail server took too long to answer")
	}
}

func compose(server domain.MailServer, m ports.Mail) (*gomail.Msg, error) {
	msg := gomail.NewMsg()
	if err := msg.FromFormat(server.FromName, server.FromAddress); err != nil {
		return nil, fmt.Errorf("%w: the From address is not one", domain.ErrMailFailed)
	}

	if err := msg.To(m.To); err != nil {
		return nil, domain.Invalid("the recipient is not an email address")
	}

	msg.Subject(m.Subject)
	msg.SetDate()
	msg.SetMessageIDWithValue(messageID(server.FromAddress))
	msg.SetGenHeader("Auto-Submitted", "auto-generated") // RFC 3834: no replies from robots
	msg.SetBodyString(gomail.TypeTextPlain, m.Text)

	if m.HTML != "" {
		msg.AddAlternativeString(gomail.TypeTextHTML, m.HTML)
	}

	return msg, nil
}

func (s *SMTP) options(server domain.MailServer) []gomail.Option {
	opts := []gomail.Option{
		gomail.WithPort(server.Port),
		gomail.WithTimeout(s.timeout),
		gomail.WithTLSConfig(&tls.Config{ServerName: server.Host, MinVersion: tls.VersionTLS12, RootCAs: s.rootCAs}),
	}

	switch server.Security {
	case domain.MailTLS:
		opts = append(opts, gomail.WithSSL())
	case domain.MailPlain:
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	default:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	}

	// Over TLS, the strongest mechanism the server offers. Over a plain connection, PLAIN,
	// which go-mail refuses to use unless the server is this very machine.
	if server.Username != "" {
		auth := gomail.SMTPAuthAutoDiscover
		if server.Security == domain.MailPlain {
			auth = gomail.SMTPAuthPlain
		}

		opts = append(opts,
			gomail.WithSMTPAuth(auth), gomail.WithUsername(server.Username), gomail.WithPassword(server.Password))
	}

	return opts
}

// messageID is a new Message-ID on the From address's domain, which names no machine.
func messageID(from string) string {
	raw := make([]byte, messageIDSize)
	_, _ = rand.Read(raw)

	return hex.EncodeToString(raw) + "@" + from[strings.LastIndex(from, "@")+1:]
}

// answer is what went wrong, for the admin: the server's reply, on one line. A server may
// repeat what it was sent, so the password is taken out.
func answer(err error, password string) string {
	text := strings.Join(strings.Fields(err.Error()), " ")

	if password != "" {
		text = strings.ReplaceAll(text, password, "[redacted]")
	}

	if len(text) > maxAnswerText {
		text = strings.ToValidUTF8(text[:maxAnswerText], "") + "…"
	}

	return strings.ToValidUTF8(text, "")
}
