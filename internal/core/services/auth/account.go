package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// confirm checks the password of someone who is signed in already, with a limit of its own:
// a stolen session must not become a way to guess the password.
func (s *Service) confirm(ctx context.Context, user domain.User, password string) error {
	key := user.ID.String()

	if err := s.confirmations.take(key); err != nil {
		return err
	}

	ok, err := s.passwords.verify(ctx, password, user.PasswordHash)
	if err != nil {
		return fmt.Errorf("check password: %w", err)
	}

	if !ok {
		return domain.ErrWrongPassword
	}

	s.confirmations.forget(key)

	return nil
}

// ChangePassword sets a new password and signs out everywhere else.
func (s *Service) ChangePassword(ctx context.Context, client domain.Client, who Identity, current, next string) error {
	if err := domain.ValidatePassword(next); err != nil {
		return err
	}

	if err := s.confirm(ctx, who.User, current); err != nil {
		return err
	}

	if next == current {
		return domain.Invalid("the new password is the same as the current one")
	}

	hash, err := s.passwords.hash(ctx, next)
	if err != nil {
		return err
	}

	return s.store.InTx(ctx, func(tx ports.Store) error {
		if err := requireSamePassword(ctx, tx, who.User); err != nil {
			return err
		}

		revoked, err := replacePassword(ctx, tx, who.User.ID, hash, who.Session.ID)
		if err != nil {
			return err
		}

		return audit(ctx, tx, domain.AuditFrom(client, &who.User.ID, domain.AuditPasswordChanged).
			On(domain.TargetUser, who.User.ID.String()).
			With(map[string]any{"sessions_revoked": revoked}))
	})
}

// requireSamePassword makes sure that the password that was checked is still the current
// one, and that it stays so until the transaction ends.
func requireSamePassword(ctx context.Context, tx ports.Store, checked domain.User) error {
	current, err := tx.LockUser(ctx, checked.ID)
	if err != nil {
		return fmt.Errorf("read account: %w", err)
	}

	if current.PasswordHash != checked.PasswordHash {
		return domain.ErrWrongPassword
	}

	return nil
}

// replacePassword ends what the old password had opened: the sessions, except for one, and
// the sign-ins that wait for a code.
func replacePassword(ctx context.Context, tx ports.Store, user uuid.UUID, hash string, keep uuid.UUID) (int64, error) {
	if err := tx.UpdatePassword(ctx, user, hash); err != nil {
		return 0, fmt.Errorf("store password: %w", err)
	}

	revoked, err := tx.DeleteOtherSessions(ctx, user, keep)
	if err != nil {
		return 0, fmt.Errorf("end sessions: %w", err)
	}

	if err := tx.DeleteChallenges(ctx, user); err != nil {
		return 0, fmt.Errorf("end challenges: %w", err)
	}

	return revoked, nil
}

// SecurityPatch changes what is set and leaves the rest as it is.
type SecurityPatch struct {
	Email2FAEnabled        *bool
	TailnetFastPathEnabled *bool
	TrustedDeviceDays      *int
}

// Apply returns the settings with the changes made.
func (p SecurityPatch) Apply(settings domain.SecuritySettings) domain.SecuritySettings {
	if p.Email2FAEnabled != nil {
		settings.Email2FAEnabled = *p.Email2FAEnabled
	}

	if p.TailnetFastPathEnabled != nil {
		settings.TailnetFastPathEnabled = *p.TailnetFastPathEnabled
	}

	if p.TrustedDeviceDays != nil {
		settings.TrustedDeviceDays = *p.TrustedDeviceDays
	}

	return settings
}

// UpdateSecurity changes how the account signs in.
func (s *Service) UpdateSecurity(
	ctx context.Context, client domain.Client, user uuid.UUID, patch SecurityPatch,
) (domain.User, error) {
	var updated domain.User

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		var err error

		updated, err = SaveSecurity(ctx, tx, user, patch)
		if err != nil {
			return err
		}

		return audit(ctx, tx, domain.AuditFrom(client, &user, domain.AuditSecurityUpdated).
			On(domain.TargetUser, user.String()).
			With(SecurityMetadata(updated.Security)))
	})

	return updated, err
}

// SaveSecurity changes how an account signs in, within a transaction. The caller writes the
// audit log.
func SaveSecurity(ctx context.Context, tx ports.Store, id uuid.UUID, patch SecurityPatch) (domain.User, error) {
	user, err := tx.LockUser(ctx, id)
	if err != nil {
		return domain.User{}, fmt.Errorf("read account: %w", err)
	}

	user.Security = patch.Apply(user.Security)

	if err := user.Security.Validate(); err != nil {
		return domain.User{}, err
	}

	if err := tx.UpdateSecurity(ctx, id, user.Security); err != nil {
		return domain.User{}, fmt.Errorf("store security settings: %w", err)
	}

	return user, nil
}

// SecurityMetadata is the settings as the audit log shows them.
func SecurityMetadata(settings domain.SecuritySettings) map[string]any {
	return map[string]any{
		"email_2fa_enabled":         settings.Email2FAEnabled,
		"tailnet_fast_path_enabled": settings.TailnetFastPathEnabled,
		"trusted_device_days":       settings.TrustedDeviceDays,
	}
}

// RegenerateRecoveryCodes replaces all recovery codes and returns the new ones, once.
func (s *Service) RegenerateRecoveryCodes(
	ctx context.Context, client domain.Client, who Identity, password string,
) ([]string, error) {
	if err := s.confirm(ctx, who.User, password); err != nil {
		return nil, err
	}

	var codes []string

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		if err := requireSamePassword(ctx, tx, who.User); err != nil {
			return err
		}

		var err error

		codes, err = s.replaceRecoveryCodes(ctx, tx, who.User.ID)
		if err != nil {
			return err
		}

		return audit(ctx, tx, domain.AuditFrom(client, &who.User.ID, domain.AuditRecoveryRegenerated).
			On(domain.TargetUser, who.User.ID.String()))
	})
	if err != nil {
		return nil, err
	}

	return codes, nil
}

// RecoveryCodesLeft counts the codes that have not been used.
func (s *Service) RecoveryCodesLeft(ctx context.Context, user uuid.UUID) (int, error) {
	return s.store.CountRecoveryCodes(ctx, user)
}

// Sessions lists where the user is signed in.
func (s *Service) Sessions(ctx context.Context, user uuid.UUID) ([]domain.Session, error) {
	return s.store.Sessions(ctx, user, s.now())
}

// RevokeSession ends one of the user's sessions.
func (s *Service) RevokeSession(ctx context.Context, client domain.Client, user, session uuid.UUID) error {
	return s.store.InTx(ctx, func(tx ports.Store) error {
		if err := lockAccount(ctx, tx, user); err != nil {
			return err
		}

		if err := tx.DeleteSession(ctx, user, session); err != nil {
			return err
		}

		return audit(ctx, tx, domain.AuditFrom(client, &user, domain.AuditSessionRevoked).
			On(domain.TargetSession, session.String()))
	})
}

// Devices lists the browsers that sign in without a code.
func (s *Service) Devices(ctx context.Context, user uuid.UUID) ([]domain.TrustedDevice, error) {
	return s.store.Devices(ctx, user, s.now())
}

// RevokeDevice makes a browser ask for a code again. Where it is signed in, it stays so.
func (s *Service) RevokeDevice(ctx context.Context, client domain.Client, user, device uuid.UUID) error {
	return s.store.InTx(ctx, func(tx ports.Store) error {
		if err := lockAccount(ctx, tx, user); err != nil {
			return err
		}

		if err := tx.DeleteDevice(ctx, user, device); err != nil {
			return err
		}

		return audit(ctx, tx, domain.AuditFrom(client, &user, domain.AuditDeviceRevoked).
			On(domain.TargetDevice, device.String()))
	})
}

// commandLine marks what was done on the server itself, where there is no client.
const commandLine = "command line"

// Reset2FA is for an admin who can no longer get a code. It turns codes off, or replaces the
// recovery codes and returns the new ones.
func (s *Service) Reset2FA(ctx context.Context, email string, disable bool) ([]string, error) {
	var codes []string

	err := s.breakGlass(ctx, email, func(tx ports.Store, user domain.User) error {
		if err := tx.DeleteChallenges(ctx, user.ID); err != nil {
			return fmt.Errorf("end challenges: %w", err)
		}

		if disable {
			off := false
			if _, err := SaveSecurity(ctx, tx, user.ID, SecurityPatch{Email2FAEnabled: &off}); err != nil {
				return err
			}
		} else {
			var err error
			if codes, err = s.replaceRecoveryCodes(ctx, tx, user.ID); err != nil {
				return err
			}
		}

		return audit(ctx, tx, domain.AuditEntry{Action: domain.Audit2FAReset}.
			On(domain.TargetUser, user.ID.String()).
			With(map[string]any{"source": commandLine, "disabled": disable}))
	})
	if err != nil {
		return nil, err
	}

	return codes, nil
}

// ResetPassword is for an admin who can no longer sign in. It signs out everywhere.
func (s *Service) ResetPassword(ctx context.Context, email, password string) error {
	if err := domain.ValidatePassword(password); err != nil {
		return err
	}

	hash, err := s.passwords.hash(ctx, password)
	if err != nil {
		return err
	}

	return s.breakGlass(ctx, email, func(tx ports.Store, user domain.User) error {
		if _, err := replacePassword(ctx, tx, user.ID, hash, uuid.Nil); err != nil {
			return err
		}

		return audit(ctx, tx, domain.AuditEntry{Action: domain.AuditPasswordReset}.
			On(domain.TargetUser, user.ID.String()).
			With(map[string]any{"source": commandLine}))
	})
}

func (s *Service) breakGlass(ctx context.Context, email string, fn func(tx ports.Store, user domain.User) error) error {
	normalized, err := domain.NormalizeEmail(email)
	if err != nil {
		return err
	}

	return s.store.InTx(ctx, func(tx ports.Store) error {
		user, err := tx.UserByEmail(ctx, normalized)
		if errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("there is no account with the address %s", normalized)
		}

		if err != nil {
			return fmt.Errorf("find account: %w", err)
		}

		if user, err = tx.LockUser(ctx, user.ID); err != nil {
			return fmt.Errorf("read account: %w", err)
		}

		return fn(tx, user)
	})
}

// AuditPage returns entries of the audit log older than before, newest first, and where the
// next page starts, or 0 if this is the last.
func (s *Service) AuditPage(ctx context.Context, before int64, limit int) ([]domain.AuditEntry, int64, error) {
	if limit < 1 || limit > domain.MaxAuditPage {
		limit = domain.DefaultAuditPage
	}

	// One more than asked for tells whether there is another page.
	entries, err := s.store.AuditPage(ctx, before, limit+1)
	if err != nil {
		return nil, 0, fmt.Errorf("read audit log: %w", err)
	}

	if len(entries) <= limit {
		return entries, 0, nil
	}

	entries = entries[:limit]

	return entries, entries[limit-1].ID, nil
}
