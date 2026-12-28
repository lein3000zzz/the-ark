// Package system reports on the installation itself: how it is doing and what it is.
package system

import (
	"context"
	"fmt"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const pingTimeout = 2 * time.Second

// Accounts says whether the first-run setup is done.
type Accounts interface {
	HasUsers(ctx context.Context) (bool, error)
}

// Service answers health and metadata questions.
type Service struct {
	db           ports.DBPinger
	accounts     Accounts
	mailer       ports.Mailer
	installation domain.Installation
	log          logging.Logger
	now          func() time.Time
}

// New returns a Service that checks db and describes the installation.
func New(
	db ports.DBPinger, accounts Accounts, mailer ports.Mailer, installation domain.Installation, log logging.Logger,
) *Service {
	return &Service{
		db:           db,
		accounts:     accounts,
		mailer:       mailer,
		installation: installation,
		log:          log.With("component", "system"),
		now:          time.Now,
	}
}

// Health checks the dependencies now. The cause of a failure is logged, not returned:
// anyone may ask for health, and driver errors name hosts and users.
func (s *Service) Health(ctx context.Context) domain.Health {
	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()

	start := time.Now()
	err := s.db.Ping(pingCtx)

	health := domain.Health{
		Status:    domain.HealthOK,
		Database:  domain.ComponentHealth{Status: domain.ComponentUp, Latency: time.Since(start)},
		CheckedAt: s.now().UTC(),
	}

	if err != nil {
		health.Status = domain.HealthDegraded
		health.Database.Status = domain.ComponentDown
		s.log.Warn(ctx, "database does not answer", logging.Err(err))
	}

	return health
}

// Meta describes the installation. It needs the database, to say whether it is set up.
func (s *Service) Meta(ctx context.Context) (domain.SystemMeta, error) {
	done, err := s.accounts.HasUsers(ctx)
	if err != nil {
		return domain.SystemMeta{}, fmt.Errorf("look for accounts: %w", err)
	}

	mailReady, err := s.mailer.SetUp(ctx)
	if err != nil {
		return domain.SystemMeta{}, fmt.Errorf("read mail settings: %w", err)
	}

	meta := domain.SystemMeta{Installation: s.installation, Setup: domain.SetupPending, MailConfigured: mailReady}
	if done {
		meta.Setup = domain.SetupComplete
	}

	return meta, nil
}
