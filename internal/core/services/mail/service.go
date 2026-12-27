package mail

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/messages"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// testTimeout is under the server's own limit on a response.
const testTimeout = 20 * time.Second

// auditTimeout is for the audit log, which is written even if the client has left.
const auditTimeout = 5 * time.Second

// Service is what an admin does with the mail settings.
type Service struct {
	store     ports.Store
	settings  *Settings
	mailer    ports.Mailer
	publicURL string
}

// New returns a Service.
func New(store ports.Store, settings *Settings, mailer ports.Mailer, publicURL string) *Service {
	return &Service{store: store, settings: settings, mailer: mailer, publicURL: publicURL}
}

// Get returns the settings, without the password.
func (s *Service) Get(ctx context.Context) (View, error) { return s.settings.Get(ctx) }

// Update stores new settings. An empty password keeps the saved one.
func (s *Service) Update(
	ctx context.Context, client domain.Client, actor uuid.UUID, settings domain.MailSettings, password string,
) (View, error) {
	var saved View

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		var err error

		saved, err = s.settings.Save(ctx, tx, settings, PasswordChange{New: password})
		if err != nil {
			return err
		}

		metadata := Metadata(saved)
		metadata["password_changed"] = password != ""

		return tx.AddAudit(ctx, domain.AuditFrom(client, &actor, domain.AuditMailUpdated).
			On(domain.TargetMail, saved.Host).
			With(metadata))
	})

	return saved, err
}

// Test sends a message to an address, or to the admin's own if it is empty, and returns
// where it went. An error that wraps domain.ErrMailFailed carries the mail server's answer.
func (s *Service) Test(ctx context.Context, client domain.Client, admin domain.User, to string) (string, error) {
	if to == "" {
		to = admin.Email
	}

	to, err := domain.NormalizeEmail(to)
	if err != nil {
		return "", err
	}

	message, err := messages.Test(to, s.publicURL)
	if err != nil {
		return "", err
	}

	sendCtx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()

	sendErr := s.mailer.Send(sendCtx, message)

	auditCtx, cancelAudit := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancelAudit()

	auditErr := s.store.AddAudit(auditCtx, domain.AuditFrom(client, &admin.ID, domain.AuditMailTested).
		On(domain.TargetMail, to).
		With(map[string]any{"sent": sendErr == nil}))

	return to, errors.Join(sendErr, auditErr)
}
