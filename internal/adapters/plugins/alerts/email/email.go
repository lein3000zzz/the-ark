// Package email sends alerts by mail, through the mail server that The Ark has already.
package email

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/messages"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	defaultPrefix = "[The Ark]"
	maxPrefix     = 40
)

var _ ports.AlertChannelPlugin = (*Channel)(nil)

// Admins knows who gets the mail if nobody else is named.
type Admins interface {
	Admins(ctx context.Context) ([]domain.User, error)
}

// Channel sends alerts by mail.
type Channel struct {
	mailer ports.Mailer
	admins Admins
}

// New returns a Channel.
func New(mailer ports.Mailer, admins Admins) *Channel {
	return &Channel{mailer: mailer, admins: admins}
}

type config struct {
	To string `json:"to"`
	// SubjectPrefix is nil for the usual one. An empty one is none at all.
	SubjectPrefix *string `json:"subject_prefix"`
}

func (c config) prefix() string {
	if c.SubjectPrefix == nil {
		return defaultPrefix
	}

	return strings.TrimSpace(*c.SubjectPrefix)
}

func parseConfig(raw json.RawMessage) (config, error) {
	var cfg config
	if err := rest.Decode(raw, "config", &cfg); err != nil {
		return config{}, err
	}

	if cfg.To = strings.TrimSpace(cfg.To); cfg.To != "" {
		var err error
		if cfg.To, err = domain.NormalizeEmail(cfg.To); err != nil {
			return config{}, domain.InvalidIn("to", err)
		}
	}

	if prefix := cfg.prefix(); utf8.RuneCountInString(prefix) > maxPrefix || strings.ContainsFunc(prefix, unicode.IsControl) {
		return config{}, domain.Invalid("subject_prefix must have at most %d characters, on one line", maxPrefix)
	}

	return cfg, nil
}

// ValidateConfig says what is wrong with a config.
func (c *Channel) ValidateConfig(raw json.RawMessage) error {
	_, err := parseConfig(raw)

	return err
}

// ValidateSecret accepts {} alone: the credentials are those of the mail server, in the settings.
func (c *Channel) ValidateSecret(raw json.RawMessage) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return domain.Invalid("the secret must be an object")
	}

	return rest.Decode(raw, "secret", &struct{}{})
}

// Test sends a test alert, and says where it went.
func (c *Channel) Test(ctx context.Context, cfg, _ json.RawMessage) (ports.TestResult, error) {
	sent, missed, err := c.deliver(ctx, cfg, domain.AlertMessage{
		Event: domain.AlertTest, Severity: domain.SeverityWarning, Title: "Test alert",
		Text: "Alerts of this channel arrive here. There is nothing to do.", At: time.Now(),
	})
	if err != nil {
		return ports.TestResult{}, err
	}

	message := "Sent to " + strings.Join(sent, ", ")
	if len(missed) > 0 {
		message += ", but not to " + strings.Join(missed, ", ")
	}

	return ports.TestResult{Message: message}, nil
}

// Send mails the message. It fails only if nobody got it: to try again would tell the others twice.
func (c *Channel) Send(ctx context.Context, cfg, _ json.RawMessage, message domain.AlertMessage) (domain.AlertRefs, error) {
	_, _, err := c.deliver(ctx, cfg, message)

	return nil, err
}

// deliver returns who got the message and who did not, or an error if nobody got it.
func (c *Channel) deliver(ctx context.Context, raw json.RawMessage, message domain.AlertMessage) (sent, missed []string, err error) {
	cfg, err := parseConfig(raw)
	if err != nil {
		return nil, nil, err
	}

	recipients, err := c.recipients(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}

	var failure error

	for _, to := range recipients {
		mail, err := messages.Alert(to, cfg.prefix(), message)
		if err != nil {
			return sent, missed, err
		}

		if err := c.mailer.Send(ctx, mail); err != nil {
			missed = append(missed, to)

			// One error says enough, as the mail server is the same for all. One that may pass counts for
			// more than an address that never works.
			if failure == nil || (isInvalid(failure) && !isInvalid(err)) {
				failure = err
			}

			continue
		}

		sent = append(sent, to)
	}

	if len(sent) == 0 {
		return nil, missed, failure
	}

	return sent, missed, nil
}

func (c *Channel) recipients(ctx context.Context, cfg config) ([]string, error) {
	if cfg.To != "" {
		return []string{cfg.To}, nil
	}

	admins, err := c.admins.Admins(ctx)
	if err != nil {
		return nil, fmt.Errorf("list admins: %w", err)
	}

	if len(admins) == 0 {
		return nil, domain.Invalid("there is no admin to send it to, enter an address")
	}

	recipients := make([]string, 0, len(admins))
	for _, admin := range admins {
		recipients = append(recipients, admin.Email)
	}

	return recipients, nil
}

func isInvalid(err error) bool {
	var invalid *domain.InvalidError

	return errors.As(err, &invalid)
}
