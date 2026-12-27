package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres/sqlcgen"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// setupLock is the advisory lock for creating the first account. The number only has to
// differ from the application's other locks.
const setupLock = 0x61726b5f73657475

var _ ports.Store = (*Store)(nil)

// Store serves ports.Store with the queries sqlc generated.
type Store struct {
	pool    *pgxpool.Pool
	queries *sqlcgen.Queries
	// inTx means the queries already run in a transaction.
	inTx bool
}

// Store returns the application's storage.
func (db *DB) Store() *Store {
	return &Store{pool: db.pool, queries: sqlcgen.New(db.pool)}
}

// InTx runs fn in a transaction. Inside another one, fn becomes part of that.
func (s *Store) InTx(ctx context.Context, fn func(tx ports.Store) error) error {
	if s.inTx {
		return fn(s)
	}

	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return fn(&Store{pool: s.pool, queries: s.queries.WithTx(tx), inTx: true})
	})
}

// PurgeExpired removes the sessions, challenges and devices that have expired.
func (s *Store) PurgeExpired(ctx context.Context, now time.Time) error {
	return errors.Join(
		s.queries.DeleteExpiredSessions(ctx, now),
		s.queries.DeleteExpiredChallenges(ctx, now),
		s.queries.DeleteExpiredDevices(ctx, now),
	)
}

// LockSetup waits for its turn and keeps it until the transaction ends.
func (s *Store) LockSetup(ctx context.Context) error { return s.queries.LockSetup(ctx, setupLock) }

// HasUsers says whether there is any account.
func (s *Store) HasUsers(ctx context.Context) (bool, error) { return s.queries.HasUsers(ctx) }

// CreateUser stores a new account.
func (s *Store) CreateUser(ctx context.Context, user domain.User) (domain.User, error) {
	row, err := s.queries.CreateUser(ctx, sqlcgen.CreateUserParams{
		ID:                     user.ID,
		Email:                  user.Email,
		DisplayName:            user.DisplayName,
		PasswordHash:           user.PasswordHash,
		Role:                   user.Role,
		Email2faEnabled:        user.Security.Email2FAEnabled,
		TailnetFastPathEnabled: user.Security.TailnetFastPathEnabled,
		TrustedDeviceDays:      int32(user.Security.TrustedDeviceDays), //nolint:gosec // G115: at most 90.
	})
	if err != nil {
		return domain.User{}, err
	}

	return toUser(row), nil
}

// User finds an account by its ID.
func (s *Store) User(ctx context.Context, id uuid.UUID) (domain.User, error) {
	return found(toUser)(s.queries.GetUser(ctx, id))
}

// LockUser finds an account and keeps it from changing until the transaction ends.
func (s *Store) LockUser(ctx context.Context, id uuid.UUID) (domain.User, error) {
	return found(toUser)(s.queries.LockUser(ctx, id))
}

// UserByEmail finds an account by its normalized address.
func (s *Store) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	return found(toUser)(s.queries.GetUserByEmail(ctx, email))
}

// Admins lists the accounts that may do everything, the oldest first.
func (s *Store) Admins(ctx context.Context) ([]domain.User, error) {
	return all(toUser)(s.queries.ListAdmins(ctx))
}

// UpdatePassword replaces the password's hash.
func (s *Store) UpdatePassword(ctx context.Context, id uuid.UUID, hash string) error {
	return changed(s.queries.UpdateUserPassword(ctx, sqlcgen.UpdateUserPasswordParams{ID: id, PasswordHash: hash}))
}

// UpdateSecurity replaces how the account signs in.
func (s *Store) UpdateSecurity(ctx context.Context, id uuid.UUID, settings domain.SecuritySettings) error {
	return changed(s.queries.UpdateUserSecurity(ctx, sqlcgen.UpdateUserSecurityParams{
		ID:                     id,
		Email2faEnabled:        settings.Email2FAEnabled,
		TailnetFastPathEnabled: settings.TailnetFastPathEnabled,
		TrustedDeviceDays:      int32(settings.TrustedDeviceDays), //nolint:gosec // G115: at most 90.
	}))
}

// CreateSession stores a session.
func (s *Store) CreateSession(ctx context.Context, session domain.Session) error {
	return s.queries.CreateSession(ctx, sqlcgen.CreateSessionParams{
		ID:         session.ID,
		UserID:     session.UserID,
		TokenHash:  session.TokenHash,
		UserAgent:  session.UserAgent,
		IpAddress:  session.IP,
		ViaTailnet: session.ViaTailnet,
		ExpiresAt:  session.ExpiresAt,
		LastSeenAt: session.LastSeenAt,
	})
}

// SessionByToken finds a session that has not expired, and whose it is.
func (s *Store) SessionByToken(
	ctx context.Context, tokenHash []byte, now time.Time,
) (domain.Session, domain.User, error) {
	row, err := s.queries.GetSessionByToken(ctx, sqlcgen.GetSessionByTokenParams{TokenHash: tokenHash, Now: now})
	if err != nil {
		return domain.Session{}, domain.User{}, notFound(err)
	}

	return toSession(row.Session), toUser(row.User), nil
}

// TouchSession notes that a session was used, and from where.
func (s *Store) TouchSession(ctx context.Context, id uuid.UUID, now time.Time, ip string, viaTailnet bool) error {
	return s.queries.TouchSession(ctx, sqlcgen.TouchSessionParams{ID: id, Now: now, IpAddress: ip, ViaTailnet: viaTailnet})
}

// Sessions lists a user's sessions, the last used first.
func (s *Store) Sessions(ctx context.Context, userID uuid.UUID, now time.Time) ([]domain.Session, error) {
	return all(toSession)(s.queries.ListSessions(ctx, sqlcgen.ListSessionsParams{UserID: userID, Now: now}))
}

// DeleteSession ends one of a user's sessions.
func (s *Store) DeleteSession(ctx context.Context, userID, id uuid.UUID) error {
	return changed(s.queries.DeleteSession(ctx, sqlcgen.DeleteSessionParams{ID: id, UserID: userID}))
}

// DeleteOtherSessions ends a user's sessions except for one.
func (s *Store) DeleteOtherSessions(ctx context.Context, userID, keep uuid.UUID) (int64, error) {
	return s.queries.DeleteOtherSessions(ctx, sqlcgen.DeleteOtherSessionsParams{UserID: userID, Keep: keep})
}

// CreateChallenge stores a sign-in that waits for a code.
func (s *Store) CreateChallenge(ctx context.Context, challenge domain.Challenge) error {
	return s.queries.CreateChallenge(ctx, sqlcgen.CreateChallengeParams{
		ID:          challenge.ID,
		UserID:      challenge.UserID,
		TokenHash:   challenge.TokenHash,
		OtpHash:     challenge.CodeHash,
		MaxAttempts: int32(challenge.MaxAttempts), //nolint:gosec // G115: a small constant.
		ExpiresAt:   challenge.ExpiresAt,
		CreatedAt:   challenge.CreatedAt,
	})
}

// Challenge finds a challenge that can still be answered.
func (s *Store) Challenge(ctx context.Context, tokenHash []byte, now time.Time) (domain.Challenge, error) {
	return found(toChallenge)(s.queries.GetChallenge(ctx, sqlcgen.GetChallengeParams{TokenHash: tokenHash, Now: now}))
}

// CountAttempt takes one of a challenge's attempts.
func (s *Store) CountAttempt(ctx context.Context, tokenHash []byte, now time.Time) (domain.Challenge, error) {
	return found(toChallenge)(s.queries.CountAttempt(ctx, sqlcgen.CountAttemptParams{TokenHash: tokenHash, Now: now}))
}

// UseChallenge ends a challenge, once.
func (s *Store) UseChallenge(ctx context.Context, id uuid.UUID, codeHash []byte, now time.Time) error {
	return changed(s.queries.UseChallenge(ctx, sqlcgen.UseChallengeParams{ID: id, OtpHash: codeHash, Now: now}))
}

// ReplaceCode gives a challenge that can still be answered another code.
func (s *Store) ReplaceCode(ctx context.Context, id uuid.UUID, codeHash []byte, expiresAt, now time.Time) error {
	return changed(s.queries.ReplaceChallengeCode(ctx, sqlcgen.ReplaceChallengeCodeParams{
		ID: id, OtpHash: codeHash, ExpiresAt: expiresAt, Now: now,
	}))
}

// DeleteChallenges ends all of a user's challenges.
func (s *Store) DeleteChallenges(ctx context.Context, userID uuid.UUID) error {
	_, err := s.queries.DeleteChallenges(ctx, userID)

	return err
}

// CreateDevice stores a trusted device.
func (s *Store) CreateDevice(ctx context.Context, device domain.TrustedDevice) error {
	return s.queries.CreateDevice(ctx, sqlcgen.CreateDeviceParams{
		ID:         device.ID,
		UserID:     device.UserID,
		TokenHash:  device.TokenHash,
		Label:      device.Label,
		IpAddress:  device.IP,
		ExpiresAt:  device.ExpiresAt,
		LastUsedAt: device.LastUsedAt,
	})
}

// UseDevice finds a user's device that has not expired and notes that it was used.
func (s *Store) UseDevice(
	ctx context.Context, userID uuid.UUID, tokenHash []byte, ip string, now time.Time,
) (domain.TrustedDevice, error) {
	return found(toDevice)(s.queries.UseDevice(ctx, sqlcgen.UseDeviceParams{
		UserID: userID, TokenHash: tokenHash, IpAddress: ip, Now: now,
	}))
}

// Devices lists a user's trusted devices, the last used first.
func (s *Store) Devices(ctx context.Context, userID uuid.UUID, now time.Time) ([]domain.TrustedDevice, error) {
	return all(toDevice)(s.queries.ListDevices(ctx, sqlcgen.ListDevicesParams{UserID: userID, Now: now}))
}

// DeleteDevice stops trusting one of a user's devices.
func (s *Store) DeleteDevice(ctx context.Context, userID, id uuid.UUID) error {
	return changed(s.queries.DeleteDevice(ctx, sqlcgen.DeleteDeviceParams{ID: id, UserID: userID}))
}

// ReplaceRecoveryCodes stores new recovery codes in place of the old ones.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID uuid.UUID, hashes [][]byte) error {
	if err := s.queries.DeleteRecoveryCodes(ctx, userID); err != nil {
		return err
	}

	for _, hash := range hashes {
		err := s.queries.AddRecoveryCode(ctx, sqlcgen.AddRecoveryCodeParams{ID: uuid.New(), UserID: userID, CodeHash: hash})
		if err != nil {
			return err
		}
	}

	return nil
}

// UseRecoveryCode spends a recovery code, once.
func (s *Store) UseRecoveryCode(ctx context.Context, userID uuid.UUID, hash []byte, now time.Time) error {
	return changed(s.queries.UseRecoveryCode(ctx, sqlcgen.UseRecoveryCodeParams{UserID: userID, CodeHash: hash, Now: now}))
}

// CountRecoveryCodes counts the codes that have not been used.
func (s *Store) CountRecoveryCodes(ctx context.Context, userID uuid.UUID) (int, error) {
	count, err := s.queries.CountRecoveryCodes(ctx, userID)

	return int(count), err
}

// AddAudit writes an entry of the audit log.
func (s *Store) AddAudit(ctx context.Context, entry domain.AuditEntry) error {
	metadata := []byte("{}")

	if len(entry.Metadata) > 0 {
		var err error
		if metadata, err = json.Marshal(entry.Metadata); err != nil {
			return fmt.Errorf("encode audit metadata: %w", err)
		}
	}

	return s.queries.AddAuditEntry(ctx, sqlcgen.AddAuditEntryParams{
		ActorUserID:   entry.ActorID,
		Action:        entry.Action,
		TargetType:    entry.TargetType,
		TargetID:      entry.TargetID,
		IpAddress:     entry.IP,
		ViaCloudflare: entry.ViaCloudflare,
		ViaTailnet:    entry.ViaTailnet,
		Metadata:      metadata,
	})
}

// AuditPage lists entries of the audit log, newest first.
func (s *Store) AuditPage(ctx context.Context, before int64, limit int) ([]domain.AuditEntry, error) {
	rows, err := s.queries.ListAuditEntries(ctx, sqlcgen.ListAuditEntriesParams{
		Before: before, MaxEntries: int32(limit), //nolint:gosec // G115: a page is at most 200.
	})
	if err != nil {
		return nil, err
	}

	entries := make([]domain.AuditEntry, len(rows))

	for i, row := range rows {
		entry := row.AuditLog
		entries[i] = domain.AuditEntry{
			ID:            entry.ID,
			ActorID:       entry.ActorUserID,
			ActorEmail:    row.ActorEmail,
			ActorName:     row.ActorName,
			Action:        entry.Action,
			TargetType:    entry.TargetType,
			TargetID:      entry.TargetID,
			IP:            entry.IpAddress,
			ViaCloudflare: entry.ViaCloudflare,
			ViaTailnet:    entry.ViaTailnet,
			CreatedAt:     entry.CreatedAt,
		}

		if err := json.Unmarshal(entry.Metadata, &entries[i].Metadata); err != nil {
			return nil, fmt.Errorf("decode audit metadata: %w", err)
		}
	}

	return entries, nil
}

// Setting reads a setting.
func (s *Store) Setting(ctx context.Context, key string) (json.RawMessage, error) {
	return found(settingValue)(s.queries.GetSetting(ctx, key))
}

// LockSetting reads a setting and keeps it from changing until the transaction ends.
func (s *Store) LockSetting(ctx context.Context, key string) (json.RawMessage, error) {
	return found(settingValue)(s.queries.LockSetting(ctx, key))
}

// PutSetting stores a setting.
func (s *Store) PutSetting(ctx context.Context, key string, value json.RawMessage) error {
	_, err := s.queries.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{Key: key, Value: value})

	return err
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}

	return err
}

// changed turns a statement that found nothing to change into domain.ErrNotFound.
func changed(rows int64, err error) error {
	if err == nil && rows == 0 {
		return domain.ErrNotFound
	}

	return err
}

func found[Row, T any](convert func(Row) T) func(Row, error) (T, error) {
	return func(row Row, err error) (T, error) {
		if err != nil {
			var none T

			return none, notFound(err)
		}

		return convert(row), nil
	}
}

func all[Row, T any](convert func(Row) T) func([]Row, error) ([]T, error) {
	return func(rows []Row, err error) ([]T, error) {
		if err != nil {
			return nil, err
		}

		out := make([]T, len(rows))
		for i, row := range rows {
			out[i] = convert(row)
		}

		return out, nil
	}
}

func settingValue(row sqlcgen.SystemSetting) json.RawMessage { return row.Value }

func toUser(row sqlcgen.User) domain.User {
	return domain.User{
		ID:           row.ID,
		Email:        row.Email,
		DisplayName:  row.DisplayName,
		PasswordHash: row.PasswordHash,
		Role:         row.Role,
		Security: domain.SecuritySettings{
			Email2FAEnabled:        row.Email2faEnabled,
			TailnetFastPathEnabled: row.TailnetFastPathEnabled,
			TrustedDeviceDays:      int(row.TrustedDeviceDays),
		},
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
}

func toSession(row sqlcgen.Session) domain.Session {
	return domain.Session{
		ID:         row.ID,
		UserID:     row.UserID,
		TokenHash:  row.TokenHash,
		UserAgent:  row.UserAgent,
		IP:         row.IpAddress,
		ViaTailnet: row.ViaTailnet,
		ExpiresAt:  row.ExpiresAt,
		LastSeenAt: row.LastSeenAt,
		CreatedAt:  row.CreatedAt,
	}
}

func toChallenge(row sqlcgen.AuthChallenge) domain.Challenge {
	return domain.Challenge{
		ID:          row.ID,
		UserID:      row.UserID,
		TokenHash:   row.TokenHash,
		CodeHash:    row.OtpHash,
		Attempts:    int(row.Attempts),
		MaxAttempts: int(row.MaxAttempts),
		ExpiresAt:   row.ExpiresAt,
		CreatedAt:   row.CreatedAt,
	}
}

func toDevice(row sqlcgen.TrustedDevice) domain.TrustedDevice {
	return domain.TrustedDevice{
		ID:         row.ID,
		UserID:     row.UserID,
		TokenHash:  row.TokenHash,
		Label:      row.Label,
		IP:         row.IpAddress,
		ExpiresAt:  row.ExpiresAt,
		LastUsedAt: row.LastUsedAt,
		CreatedAt:  row.CreatedAt,
	}
}
