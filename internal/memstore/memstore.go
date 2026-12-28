// Package memstore is storage in memory, for tests that are not about the database. The
// tests in storetest hold it to the same behaviour as the real one.
package memstore

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

var _ ports.Store = (*Store)(nil)

var errDuplicate = errors.New("duplicate key")

type recoveryCode struct {
	user uuid.UUID
	hash []byte
	used bool
}

type challenge struct {
	domain.Challenge

	used bool
}

type state struct {
	users      map[uuid.UUID]domain.User
	sessions   map[uuid.UUID]domain.Session
	challenges map[uuid.UUID]challenge
	devices    map[uuid.UUID]domain.TrustedDevice
	codes      []recoveryCode
	audit      []domain.AuditEntry
	settings   map[string]json.RawMessage
	bookmarks  map[uuid.UUID]domain.Bookmark
	connectors map[uuid.UUID]domain.Connector
	widgets    map[uuid.UUID]domain.Widget
	embeds     map[uuid.UUID]domain.Embed
	snapshots  []domain.Snapshot
	rollups    map[rollupKey]domain.Rollup
	uptime     map[uptimeKey]domain.UptimeDay

	alertChannels   map[uuid.UUID]domain.AlertChannel
	alertRules      map[uuid.UUID]domain.AlertRule
	alertStates     map[stateKey]domain.AlertState
	alertIncidents  map[uuid.UUID]domain.AlertIncident
	alertDeliveries map[uuid.UUID]domain.AlertDelivery
	alertMutes      map[uuid.UUID]domain.AlertMute
	// linkTokens go by their hashes.
	linkTokens map[string]linkToken

	// plugins are the external ones.
	plugins map[string]domain.InstalledPlugin

	// lastSnapshot is the ID of the last one stored. It goes on when snapshots are removed.
	lastSnapshot int64
}

func (s *state) clone() *state {
	return &state{
		users:      maps.Clone(s.users),
		sessions:   maps.Clone(s.sessions),
		challenges: maps.Clone(s.challenges),
		devices:    maps.Clone(s.devices),
		codes:      slices.Clone(s.codes),
		audit:      slices.Clone(s.audit),
		settings:   maps.Clone(s.settings),
		bookmarks:  maps.Clone(s.bookmarks),
		connectors: maps.Clone(s.connectors),
		widgets:    maps.Clone(s.widgets),
		embeds:     maps.Clone(s.embeds),
		snapshots:  slices.Clone(s.snapshots),
		rollups:    maps.Clone(s.rollups),
		uptime:     maps.Clone(s.uptime),

		alertChannels:   maps.Clone(s.alertChannels),
		alertRules:      maps.Clone(s.alertRules),
		alertStates:     maps.Clone(s.alertStates),
		alertIncidents:  maps.Clone(s.alertIncidents),
		alertDeliveries: maps.Clone(s.alertDeliveries),
		alertMutes:      maps.Clone(s.alertMutes),
		linkTokens:      maps.Clone(s.linkTokens),

		plugins: maps.Clone(s.plugins),

		lastSnapshot: s.lastSnapshot,
	}
}

// Store serves ports.Store. Transactions run one after another.
type Store struct {
	mu *sync.Mutex // nil inside a transaction, which holds it already
	s  *state
}

// New returns an empty Store.
func New() *Store {
	return &Store{mu: &sync.Mutex{}, s: &state{
		users:      map[uuid.UUID]domain.User{},
		sessions:   map[uuid.UUID]domain.Session{},
		challenges: map[uuid.UUID]challenge{},
		devices:    map[uuid.UUID]domain.TrustedDevice{},
		settings:   map[string]json.RawMessage{},
		bookmarks:  map[uuid.UUID]domain.Bookmark{},
		connectors: map[uuid.UUID]domain.Connector{},
		widgets:    map[uuid.UUID]domain.Widget{},
		embeds:     map[uuid.UUID]domain.Embed{},
		rollups:    map[rollupKey]domain.Rollup{},
		uptime:     map[uptimeKey]domain.UptimeDay{},

		alertChannels:   map[uuid.UUID]domain.AlertChannel{},
		alertRules:      map[uuid.UUID]domain.AlertRule{},
		alertStates:     map[stateKey]domain.AlertState{},
		alertIncidents:  map[uuid.UUID]domain.AlertIncident{},
		alertDeliveries: map[uuid.UUID]domain.AlertDelivery{},
		alertMutes:      map[uuid.UUID]domain.AlertMute{},
		linkTokens:      map[string]linkToken{},

		plugins: map[string]domain.InstalledPlugin{},
	}}
}

func (m *Store) lock() func() {
	if m.mu == nil {
		return func() {}
	}

	m.mu.Lock()

	return m.mu.Unlock
}

// InTx runs fn on a copy, which takes the original's place if fn succeeds.
func (m *Store) InTx(_ context.Context, fn func(tx ports.Store) error) error {
	defer m.lock()()

	tx := &Store{s: m.s.clone()}
	if err := fn(tx); err != nil {
		return err
	}

	*m.s = *tx.s

	return nil
}

// PurgeExpired removes the sessions, challenges and devices that have expired.
func (m *Store) PurgeExpired(_ context.Context, now time.Time) error {
	defer m.lock()()

	maps.DeleteFunc(m.s.sessions, func(_ uuid.UUID, v domain.Session) bool { return !v.ExpiresAt.After(now) })
	maps.DeleteFunc(m.s.challenges, func(_ uuid.UUID, v challenge) bool { return !v.ExpiresAt.After(now) })
	maps.DeleteFunc(m.s.devices, func(_ uuid.UUID, v domain.TrustedDevice) bool { return !v.ExpiresAt.After(now) })

	return nil
}

// LockSetup has nothing to wait for, as transactions run one after another.
func (m *Store) LockSetup(context.Context) error { return nil }

// HasUsers says whether there is any account.
func (m *Store) HasUsers(context.Context) (bool, error) {
	defer m.lock()()

	return len(m.s.users) > 0, nil
}

// CreateUser stores a new account.
func (m *Store) CreateUser(_ context.Context, user domain.User) (domain.User, error) {
	defer m.lock()()

	for _, other := range m.s.users {
		if other.ID == user.ID || other.Email == user.Email {
			return domain.User{}, errDuplicate
		}
	}

	user.CreatedAt = time.Now()
	user.UpdatedAt = user.CreatedAt
	m.s.users[user.ID] = user

	return user, nil
}

// User finds an account by its ID.
func (m *Store) User(_ context.Context, id uuid.UUID) (domain.User, error) {
	defer m.lock()()

	user, ok := m.s.users[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}

	return user, nil
}

// LockUser is User, as transactions run one after another.
func (m *Store) LockUser(ctx context.Context, id uuid.UUID) (domain.User, error) {
	return m.User(ctx, id)
}

// UserByEmail finds an account by its normalized address.
func (m *Store) UserByEmail(_ context.Context, email string) (domain.User, error) {
	defer m.lock()()

	for _, user := range m.s.users {
		if user.Email == email {
			return user, nil
		}
	}

	return domain.User{}, domain.ErrNotFound
}

// Admins lists the accounts that may do everything, the oldest first.
func (m *Store) Admins(context.Context) ([]domain.User, error) {
	defer m.lock()()

	admins := []domain.User{}

	for _, user := range m.s.users {
		if user.Role == domain.RoleAdmin {
			admins = append(admins, user)
		}
	}

	slices.SortFunc(admins, func(a, b domain.User) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), bytes.Compare(a.ID[:], b.ID[:]))
	})

	return admins, nil
}

func (m *Store) updateUser(id uuid.UUID, change func(*domain.User)) error {
	defer m.lock()()

	user, ok := m.s.users[id]
	if !ok {
		return domain.ErrNotFound
	}

	change(&user)
	user.UpdatedAt = time.Now()
	m.s.users[id] = user

	return nil
}

// UpdatePassword replaces the password's hash.
func (m *Store) UpdatePassword(_ context.Context, id uuid.UUID, hash string) error {
	return m.updateUser(id, func(user *domain.User) { user.PasswordHash = hash })
}

// UpdateSecurity replaces how the account signs in.
func (m *Store) UpdateSecurity(_ context.Context, id uuid.UUID, settings domain.SecuritySettings) error {
	return m.updateUser(id, func(user *domain.User) { user.Security = settings })
}

// CreateSession stores a session.
func (m *Store) CreateSession(_ context.Context, session domain.Session) error {
	defer m.lock()()

	session.CreatedAt = session.LastSeenAt
	m.s.sessions[session.ID] = session

	return nil
}

// SessionByToken finds a session that has not expired, and whose it is.
func (m *Store) SessionByToken(
	_ context.Context, tokenHash []byte, now time.Time,
) (domain.Session, domain.User, error) {
	defer m.lock()()

	for _, session := range m.s.sessions {
		if bytes.Equal(session.TokenHash, tokenHash) && session.ExpiresAt.After(now) {
			return session, m.s.users[session.UserID], nil
		}
	}

	return domain.Session{}, domain.User{}, domain.ErrNotFound
}

// TouchSession notes that a session was used, and from where.
func (m *Store) TouchSession(_ context.Context, id uuid.UUID, now time.Time, ip string, viaTailnet bool) error {
	defer m.lock()()

	if session, ok := m.s.sessions[id]; ok {
		session.LastSeenAt, session.IP, session.ViaTailnet = now, ip, viaTailnet
		m.s.sessions[id] = session
	}

	return nil
}

// Sessions lists a user's sessions, the last used first.
func (m *Store) Sessions(_ context.Context, userID uuid.UUID, now time.Time) ([]domain.Session, error) {
	defer m.lock()()

	sessions := []domain.Session{}

	for _, session := range m.s.sessions {
		if session.UserID == userID && session.ExpiresAt.After(now) {
			sessions = append(sessions, session)
		}
	}

	slices.SortFunc(sessions, func(a, b domain.Session) int {
		return cmp.Or(b.LastSeenAt.Compare(a.LastSeenAt), bytes.Compare(a.ID[:], b.ID[:]))
	})

	return sessions, nil
}

// DeleteSession ends one of a user's sessions.
func (m *Store) DeleteSession(_ context.Context, userID, id uuid.UUID) error {
	defer m.lock()()

	if session, ok := m.s.sessions[id]; !ok || session.UserID != userID {
		return domain.ErrNotFound
	}

	delete(m.s.sessions, id)

	return nil
}

// DeleteOtherSessions ends a user's sessions except for one.
func (m *Store) DeleteOtherSessions(_ context.Context, userID, keep uuid.UUID) (int64, error) {
	defer m.lock()()

	before := len(m.s.sessions)

	maps.DeleteFunc(m.s.sessions, func(id uuid.UUID, session domain.Session) bool {
		return session.UserID == userID && id != keep
	})

	return int64(before - len(m.s.sessions)), nil
}

// CreateChallenge stores a sign-in that waits for a code.
func (m *Store) CreateChallenge(_ context.Context, c domain.Challenge) error {
	defer m.lock()()

	m.s.challenges[c.ID] = challenge{Challenge: c}

	return nil
}

func (c challenge) open(now time.Time) bool {
	return !c.used && c.Attempts < c.MaxAttempts && c.ExpiresAt.After(now)
}

func (m *Store) openChallenge(tokenHash []byte, now time.Time) (challenge, error) {
	for _, c := range m.s.challenges {
		if bytes.Equal(c.TokenHash, tokenHash) && c.open(now) {
			return c, nil
		}
	}

	return challenge{}, domain.ErrNotFound
}

// Challenge finds a challenge that can still be answered.
func (m *Store) Challenge(_ context.Context, tokenHash []byte, now time.Time) (domain.Challenge, error) {
	defer m.lock()()

	c, err := m.openChallenge(tokenHash, now)

	return c.Challenge, err
}

// CountAttempt takes one of a challenge's attempts.
func (m *Store) CountAttempt(_ context.Context, tokenHash []byte, now time.Time) (domain.Challenge, error) {
	defer m.lock()()

	c, err := m.openChallenge(tokenHash, now)
	if err != nil {
		return domain.Challenge{}, err
	}

	c.Attempts++
	m.s.challenges[c.ID] = c

	return c.Challenge, nil
}

// UseChallenge ends a challenge, once.
func (m *Store) UseChallenge(_ context.Context, id uuid.UUID, codeHash []byte, _ time.Time) error {
	defer m.lock()()

	c, ok := m.s.challenges[id]
	if !ok || c.used || !bytes.Equal(c.CodeHash, codeHash) {
		return domain.ErrNotFound
	}

	c.used = true
	m.s.challenges[id] = c

	return nil
}

// ReplaceCode gives a challenge that can still be answered another code.
func (m *Store) ReplaceCode(_ context.Context, id uuid.UUID, codeHash []byte, expiresAt, now time.Time) error {
	defer m.lock()()

	c, ok := m.s.challenges[id]
	if !ok || !c.open(now) {
		return domain.ErrNotFound
	}

	c.CodeHash, c.ExpiresAt = codeHash, expiresAt
	m.s.challenges[id] = c

	return nil
}

// DeleteChallenges ends all of a user's challenges.
func (m *Store) DeleteChallenges(_ context.Context, userID uuid.UUID) error {
	defer m.lock()()

	maps.DeleteFunc(m.s.challenges, func(_ uuid.UUID, c challenge) bool { return c.UserID == userID })

	return nil
}

// CreateDevice stores a trusted device.
func (m *Store) CreateDevice(_ context.Context, device domain.TrustedDevice) error {
	defer m.lock()()

	device.CreatedAt = device.LastUsedAt
	m.s.devices[device.ID] = device

	return nil
}

// UseDevice finds a user's device that has not expired and notes that it was used.
func (m *Store) UseDevice(
	_ context.Context, userID uuid.UUID, tokenHash []byte, ip string, now time.Time,
) (domain.TrustedDevice, error) {
	defer m.lock()()

	for id, device := range m.s.devices {
		if device.UserID == userID && bytes.Equal(device.TokenHash, tokenHash) && device.ExpiresAt.After(now) {
			device.LastUsedAt, device.IP = now, ip
			m.s.devices[id] = device

			return device, nil
		}
	}

	return domain.TrustedDevice{}, domain.ErrNotFound
}

// Devices lists a user's trusted devices, the last used first.
func (m *Store) Devices(_ context.Context, userID uuid.UUID, now time.Time) ([]domain.TrustedDevice, error) {
	defer m.lock()()

	devices := []domain.TrustedDevice{}

	for _, device := range m.s.devices {
		if device.UserID == userID && device.ExpiresAt.After(now) {
			devices = append(devices, device)
		}
	}

	slices.SortFunc(devices, func(a, b domain.TrustedDevice) int {
		return cmp.Or(b.LastUsedAt.Compare(a.LastUsedAt), bytes.Compare(a.ID[:], b.ID[:]))
	})

	return devices, nil
}

// DeleteDevice stops trusting one of a user's devices.
func (m *Store) DeleteDevice(_ context.Context, userID, id uuid.UUID) error {
	defer m.lock()()

	if device, ok := m.s.devices[id]; !ok || device.UserID != userID {
		return domain.ErrNotFound
	}

	delete(m.s.devices, id)

	return nil
}

// ReplaceRecoveryCodes stores new recovery codes in place of the old ones.
func (m *Store) ReplaceRecoveryCodes(_ context.Context, userID uuid.UUID, hashes [][]byte) error {
	defer m.lock()()

	m.s.codes = slices.DeleteFunc(m.s.codes, func(code recoveryCode) bool { return code.user == userID })
	for _, hash := range hashes {
		m.s.codes = append(m.s.codes, recoveryCode{user: userID, hash: hash})
	}

	return nil
}

// UseRecoveryCode spends a recovery code, once.
func (m *Store) UseRecoveryCode(_ context.Context, userID uuid.UUID, hash []byte, _ time.Time) error {
	defer m.lock()()

	for i, code := range m.s.codes {
		if code.user == userID && !code.used && bytes.Equal(code.hash, hash) {
			m.s.codes[i].used = true

			return nil
		}
	}

	return domain.ErrNotFound
}

// CountRecoveryCodes counts the codes that have not been used.
func (m *Store) CountRecoveryCodes(_ context.Context, userID uuid.UUID) (int, error) {
	defer m.lock()()

	count := 0

	for _, code := range m.s.codes {
		if code.user == userID && !code.used {
			count++
		}
	}

	return count, nil
}

// AddAudit writes an entry of the audit log.
func (m *Store) AddAudit(_ context.Context, entry domain.AuditEntry) error {
	// Numbers come back from JSON as they do from the database.
	raw, err := json.Marshal(entry.Metadata)
	if err != nil {
		return err
	}

	entry.Metadata = map[string]any{}
	if err := json.Unmarshal(raw, &entry.Metadata); err != nil {
		return err
	}

	if entry.Metadata == nil {
		entry.Metadata = map[string]any{}
	}

	defer m.lock()()

	entry.ID = int64(len(m.s.audit) + 1)
	entry.CreatedAt = time.Now()
	m.s.audit = append(m.s.audit, entry)

	return nil
}

// AuditPage lists entries of the audit log, newest first.
func (m *Store) AuditPage(_ context.Context, before int64, limit int) ([]domain.AuditEntry, error) {
	defer m.lock()()

	entries := []domain.AuditEntry{}

	for _, entry := range slices.Backward(m.s.audit) {
		if len(entries) == limit {
			break
		}

		if before != 0 && entry.ID >= before {
			continue
		}

		if entry.ActorID != nil {
			actor := m.s.users[*entry.ActorID]
			entry.ActorEmail, entry.ActorName = actor.Email, actor.DisplayName
		}

		entries = append(entries, entry)
	}

	return entries, nil
}

// Setting reads a setting.
func (m *Store) Setting(_ context.Context, key string) (json.RawMessage, error) {
	defer m.lock()()

	value, ok := m.s.settings[key]
	if !ok {
		return nil, domain.ErrNotFound
	}

	return value, nil
}

// LockSetting is Setting, as transactions run one after another.
func (m *Store) LockSetting(ctx context.Context, key string) (json.RawMessage, error) {
	return m.Setting(ctx, key)
}

// PutSetting stores a setting.
func (m *Store) PutSetting(_ context.Context, key string, value json.RawMessage) error {
	defer m.lock()()

	m.s.settings[key] = slices.Clone(value)

	return nil
}
