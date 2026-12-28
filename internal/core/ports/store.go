package ports

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Store keeps everything that outlives the process. Methods that look for one thing return
// domain.ErrNotFound when there is none.
type Store interface {
	UserStore
	SessionStore
	ChallengeStore
	DeviceStore
	RecoveryCodeStore
	AuditStore
	SettingStore
	BookmarkStore
	ConnectorStore
	WidgetStore
	EmbedStore
	TelemetryStore
	AlertStore
	InstalledPluginStore

	// InTx runs fn in one transaction: all of what it stores is kept, or none of it if fn
	// returns an error.
	InTx(ctx context.Context, fn func(tx Store) error) error

	// PurgeExpired removes the sessions, challenges and devices that have expired.
	PurgeExpired(ctx context.Context, now time.Time) error
}

// UserStore keeps the accounts.
type UserStore interface {
	// LockSetup makes everyone else who calls it wait until this transaction ends.
	LockSetup(ctx context.Context) error
	HasUsers(ctx context.Context) (bool, error)
	CreateUser(ctx context.Context, user domain.User) (domain.User, error)
	User(ctx context.Context, id uuid.UUID) (domain.User, error)
	// LockUser is User, and keeps others from changing the account until the transaction ends.
	LockUser(ctx context.Context, id uuid.UUID) (domain.User, error)
	UserByEmail(ctx context.Context, email string) (domain.User, error)
	// Admins lists the accounts that may do everything, the oldest first.
	Admins(ctx context.Context) ([]domain.User, error)
	UpdatePassword(ctx context.Context, id uuid.UUID, hash string) error
	UpdateSecurity(ctx context.Context, id uuid.UUID, settings domain.SecuritySettings) error
}

// SessionStore keeps who is signed in.
type SessionStore interface {
	CreateSession(ctx context.Context, session domain.Session) error
	SessionByToken(ctx context.Context, tokenHash []byte, now time.Time) (domain.Session, domain.User, error)
	TouchSession(ctx context.Context, id uuid.UUID, now time.Time, ip string, viaTailnet bool) error
	Sessions(ctx context.Context, userID uuid.UUID, now time.Time) ([]domain.Session, error)
	DeleteSession(ctx context.Context, userID, id uuid.UUID) error
	// DeleteOtherSessions keeps one session; with uuid.Nil it keeps none.
	DeleteOtherSessions(ctx context.Context, userID, keep uuid.UUID) (int64, error)
}

// ChallengeStore keeps the sign-ins that wait for a code. One that expired, was used or has
// no attempts left counts as not found.
type ChallengeStore interface {
	CreateChallenge(ctx context.Context, challenge domain.Challenge) error
	Challenge(ctx context.Context, tokenHash []byte, now time.Time) (domain.Challenge, error)
	// CountAttempt takes one attempt and returns the challenge as it is after that.
	CountAttempt(ctx context.Context, tokenHash []byte, now time.Time) (domain.Challenge, error)
	// UseChallenge ends a challenge, once, if codeHash is still its code's.
	UseChallenge(ctx context.Context, id uuid.UUID, codeHash []byte, now time.Time) error
	ReplaceCode(ctx context.Context, id uuid.UUID, codeHash []byte, expiresAt, now time.Time) error
	DeleteChallenges(ctx context.Context, userID uuid.UUID) error
}

// DeviceStore keeps the browsers that sign in without a code.
type DeviceStore interface {
	CreateDevice(ctx context.Context, device domain.TrustedDevice) error
	// UseDevice finds an unexpired device of this user and notes that it was used.
	UseDevice(ctx context.Context, userID uuid.UUID, tokenHash []byte, ip string, now time.Time) (domain.TrustedDevice, error)
	Devices(ctx context.Context, userID uuid.UUID, now time.Time) ([]domain.TrustedDevice, error)
	DeleteDevice(ctx context.Context, userID, id uuid.UUID) error
}

// RecoveryCodeStore keeps the hashes of the one-time codes.
type RecoveryCodeStore interface {
	// ReplaceRecoveryCodes removes the codes there are, used or not, and stores new ones. It
	// belongs in a transaction.
	ReplaceRecoveryCodes(ctx context.Context, userID uuid.UUID, hashes [][]byte) error
	// UseRecoveryCode spends a code. Of two at the same time, one gets domain.ErrNotFound.
	UseRecoveryCode(ctx context.Context, userID uuid.UUID, hash []byte, now time.Time) error
	CountRecoveryCodes(ctx context.Context, userID uuid.UUID) (int, error)
}

// AuditStore keeps the audit log.
type AuditStore interface {
	AddAudit(ctx context.Context, entry domain.AuditEntry) error
	// AuditPage returns entries older than before, newest first. A before of 0 starts at the
	// newest.
	AuditPage(ctx context.Context, before int64, limit int) ([]domain.AuditEntry, error)
}

// SettingStore keeps the installation's settings, each as JSON under a key.
type SettingStore interface {
	Setting(ctx context.Context, key string) (json.RawMessage, error)
	// LockSetting is Setting, and keeps others from changing it until the transaction ends.
	LockSetting(ctx context.Context, key string) (json.RawMessage, error)
	PutSetting(ctx context.Context, key string, value json.RawMessage) error
}

// BookmarkStore keeps the links to services.
type BookmarkStore interface {
	// LockBookmarks makes everyone else who calls it wait until this transaction ends. It is
	// for changes that depend on all of the bookmarks, such as their order.
	LockBookmarks(ctx context.Context) error
	// Bookmarks lists them in their order.
	Bookmarks(ctx context.Context) ([]domain.Bookmark, error)
	Bookmark(ctx context.Context, id uuid.UUID) (domain.Bookmark, error)
	// LockBookmark is Bookmark, and keeps it from being changed or deleted until the
	// transaction ends.
	LockBookmark(ctx context.Context, id uuid.UUID) (domain.Bookmark, error)
	CreateBookmark(ctx context.Context, bookmark domain.Bookmark) (domain.Bookmark, error)
	// UpdateBookmark replaces everything but the position.
	UpdateBookmark(ctx context.Context, bookmark domain.Bookmark) (domain.Bookmark, error)
	PlaceBookmark(ctx context.Context, id uuid.UUID, group string, position int) error
	DeleteBookmark(ctx context.Context, id uuid.UUID) error
}

// ConnectorStore keeps the systems The Ark reads from.
type ConnectorStore interface {
	// LockConnectors makes everyone else who calls it wait until this transaction ends.
	LockConnectors(ctx context.Context) error
	// Connectors lists them, the oldest first.
	Connectors(ctx context.Context) ([]domain.Connector, error)
	Connector(ctx context.Context, id uuid.UUID) (domain.Connector, error)
	// LockConnector is Connector, and keeps it from being changed or deleted until the
	// transaction ends.
	LockConnector(ctx context.Context, id uuid.UUID) (domain.Connector, error)
	CreateConnector(ctx context.Context, connector domain.Connector) (domain.Connector, error)
	// UpdateConnector replaces everything but the kind and how the last poll went.
	UpdateConnector(ctx context.Context, connector domain.Connector) (domain.Connector, error)
	// SetConnectorStatus notes how a poll went. That does not count as an update.
	SetConnectorStatus(ctx context.Context, id uuid.UUID, status domain.Status, reason string, at time.Time) error
	DeleteConnector(ctx context.Context, id uuid.UUID) error
}

// WidgetStore keeps what the overview shows.
type WidgetStore interface {
	// LockWidgets makes everyone else who calls it wait until this transaction ends.
	LockWidgets(ctx context.Context) error
	// Widgets lists them in their order.
	Widgets(ctx context.Context) ([]domain.Widget, error)
	CreateWidget(ctx context.Context, widget domain.Widget) (domain.Widget, error)
	// UpdateWidget replaces the title and the config.
	UpdateWidget(ctx context.Context, widget domain.Widget) (domain.Widget, error)
	// PlaceWidget stores where the widget is: its cells, its columns and its position.
	PlaceWidget(ctx context.Context, widget domain.Widget) error
	DeleteWidget(ctx context.Context, id uuid.UUID) error
}

// EmbedStore keeps the widgets for other pages.
type EmbedStore interface {
	// LockEmbeds makes everyone else who calls it wait until this transaction ends.
	LockEmbeds(ctx context.Context) error
	// Embeds lists them, the oldest first.
	Embeds(ctx context.Context) ([]domain.Embed, error)
	Embed(ctx context.Context, id uuid.UUID) (domain.Embed, error)
	// EmbedByToken finds one whether or not it is enabled.
	EmbedByToken(ctx context.Context, token string) (domain.Embed, error)
	CreateEmbed(ctx context.Context, embed domain.Embed) (domain.Embed, error)
	// UpdateEmbed replaces everything but the kind and the token.
	UpdateEmbed(ctx context.Context, embed domain.Embed) (domain.Embed, error)
	// SetEmbedToken replaces the token, with which the old one is of no use any more.
	SetEmbedToken(ctx context.Context, id uuid.UUID, token string) (domain.Embed, error)
	DeleteEmbed(ctx context.Context, id uuid.UUID) error
}

// TelemetryStore keeps the measurements.
type TelemetryStore interface {
	AddSnapshot(ctx context.Context, snapshot domain.Snapshot) (domain.Snapshot, error)
	// LatestSnapshots returns the newest snapshot of each source that has one.
	LatestSnapshots(ctx context.Context, kind domain.SourceKind, ids []uuid.UUID) ([]domain.Snapshot, error)
	// RecentSnapshots returns up to limit of the newest snapshots of each source, the oldest
	// first, without their payloads.
	RecentSnapshots(ctx context.Context, kind domain.SourceKind, ids []uuid.UUID, limit int) ([]domain.Snapshot, error)
	// SnapshotsSince returns a source's snapshots, the oldest first, without their payloads.
	SnapshotsSince(ctx context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time) ([]domain.Snapshot, error)

	// AddToRollups adds each value to the hour it belongs to.
	AddToRollups(ctx context.Context, kind domain.SourceKind, id uuid.UUID, samples []domain.MetricSample) error
	// RollupsSince returns a source's hours, the oldest first.
	RollupsSince(ctx context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time) ([]domain.Rollup, error)
	// RollupMeans returns the mean of one metric for each source that has any, over the hours that
	// began since a time.
	RollupMeans(
		ctx context.Context, kind domain.SourceKind, ids []uuid.UUID, key string, since time.Time,
	) (map[uuid.UUID]float64, error)

	// SnapshotPage returns up to limit of a source's snapshots with their payloads, the oldest first: those
	// that were recorded after a time, or at that time with a higher ID than afterID.
	SnapshotPage(
		ctx context.Context, kind domain.SourceKind, id uuid.UUID, after time.Time, afterID int64, limit int,
	) ([]domain.Snapshot, error)

	// AddToUptime counts one measurement on its day, in UTC.
	AddToUptime(ctx context.Context, snapshot domain.Snapshot) error
	// UptimeDays returns a source's days since the one that a time is on, the oldest first.
	UptimeDays(ctx context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time) ([]domain.UptimeDay, error)

	// DeleteTelemetry removes everything measured of a source.
	DeleteTelemetry(ctx context.Context, kind domain.SourceKind, id uuid.UUID) error
	// PruneTelemetry removes what is older than the two times, and says how much that was.
	PruneTelemetry(ctx context.Context, snapshotsBefore, rollupsBefore time.Time) (snapshots, rollups int64, err error)
}
