package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const bootstrapName = "Admin"

// NewAccount is what the first account is made from.
type NewAccount struct {
	Email       string
	DisplayName string
	Password    string
}

// SetupResult is the first admin, signed in. The recovery codes are shown once and cannot be
// asked for again.
type SetupResult struct {
	User          domain.User
	Session       Token
	RecoveryCodes []string
}

// Setup creates the first account. Once there is one, it returns domain.ErrSetupDone.
func (s *Service) Setup(ctx context.Context, client domain.Client, account NewAccount) (SetupResult, error) {
	var result SetupResult

	err := s.createFirst(ctx, account, func(tx ports.Store, user domain.User) error {
		codes, err := s.replaceRecoveryCodes(ctx, tx, user.ID)
		if err != nil {
			return err
		}

		session, err := s.startSession(ctx, tx, client, user.ID)
		if err != nil {
			return err
		}

		result = SetupResult{User: user, Session: session, RecoveryCodes: codes}

		return audit(ctx, tx, domain.AuditFrom(client, &user.ID, domain.AuditSetup).
			On(domain.TargetUser, user.ID.String()))
	})
	if err != nil {
		return SetupResult{}, err
	}

	s.log.Info(ctx, "the first account was created", "user_id", result.User.ID.String())

	return result, nil
}

// Bootstrap creates the first account from the server's settings, and says whether it did:
// with an account already there it changes nothing. There is nobody to show recovery codes
// to, so the account has none yet.
func (s *Service) Bootstrap(ctx context.Context, email, password string) (bool, error) {
	err := s.createFirst(ctx, NewAccount{Email: email, DisplayName: bootstrapName, Password: password},
		func(tx ports.Store, user domain.User) error {
			return audit(ctx, tx, domain.AuditEntry{Action: domain.AuditBootstrap}.
				On(domain.TargetUser, user.ID.String()))
		})
	if errors.Is(err, domain.ErrSetupDone) {
		return false, nil
	}

	return err == nil, err
}

// createFirst creates the first account and runs finish in the same transaction. Of several
// at the same time, one succeeds.
func (s *Service) createFirst(
	ctx context.Context, account NewAccount, finish func(tx ports.Store, user domain.User) error,
) error {
	// Checked again below. This spares the work once the setup is done.
	if err := requireNoUsers(ctx, s.store); err != nil {
		return err
	}

	email, err := domain.NormalizeEmail(account.Email)
	if err != nil {
		return err
	}

	name, err := domain.NormalizeName(account.DisplayName)
	if err != nil {
		return err
	}

	if err := domain.ValidatePassword(account.Password); err != nil {
		return err
	}

	hash, err := s.passwords.hash(ctx, account.Password)
	if err != nil {
		return err
	}

	return s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockSetup(ctx); err != nil {
			return fmt.Errorf("lock setup: %w", err)
		}

		if err := requireNoUsers(ctx, tx); err != nil {
			return err
		}

		user, err := tx.CreateUser(ctx, domain.User{
			ID:           uuid.New(),
			Email:        email,
			DisplayName:  name,
			PasswordHash: hash,
			Role:         domain.RoleAdmin,
			Security:     domain.DefaultSecurity(),
		})
		if err != nil {
			return fmt.Errorf("store account: %w", err)
		}

		return finish(tx, user)
	})
}

func requireNoUsers(ctx context.Context, store ports.UserStore) error {
	exists, err := store.HasUsers(ctx)
	if err != nil {
		return fmt.Errorf("look for accounts: %w", err)
	}

	if exists {
		return domain.ErrSetupDone
	}

	return nil
}
