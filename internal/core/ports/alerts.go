package ports

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// SnapshotWatcher hears of every snapshot in the transaction that stores it, so that nothing is ever
// stored without having been looked at.
type SnapshotWatcher interface {
	// Observe looks at a snapshot. Its source must be locked. What it returns is to be called once the
	// transaction is committed, and may be nil.
	Observe(ctx context.Context, tx Store, seen domain.Observation) (committed func(), err error)
	// Forget drops what is known of a source that is being deleted.
	Forget(ctx context.Context, tx Store, kind domain.SourceKind, id uuid.UUID) (committed func(), err error)
}

// ArkEventSink hears of what happens to The Ark. It never makes anyone wait, and must not be called
// from within a transaction.
type ArkEventSink interface {
	Raise(ctx context.Context, event domain.ArkEvent)
}

// AlertDesk is what people can do from the other side of a channel, such as by writing to a bot. All
// of it only looks or mutes. Whoever calls it has made sure that it is the linked chat that asks.
type AlertDesk interface {
	// LinkChat spends a code and links a chat to the channel. A code that is wrong, used or too old is
	// domain.ErrNotFound.
	LinkChat(ctx context.Context, channel uuid.UUID, code string, chat domain.AlertChat) error
	Overview(ctx context.Context) (domain.AlertOverview, error)
	// Firing lists the incidents that are going on, the newest first.
	Firing(ctx context.Context) ([]domain.AlertIncident, error)
	// MuteAll mutes everything for a while, and UnmuteAll ends that.
	MuteAll(ctx context.Context, length time.Duration) (until time.Time, err error)
	UnmuteAll(ctx context.Context) error
	// MuteIncident mutes what an incident is about, and whatever else was in a message of the channel, by
	// what Send returned for it: for a while or, with a length of 0, until it is over. It returns how many
	// those are. If all of that is over, it is domain.ErrNotFound.
	MuteIncident(
		ctx context.Context, channel, incident uuid.UUID, message domain.AlertRefs, length time.Duration,
	) (muted int, err error)
	// Trouble notes why a channel cannot listen, or with an empty reason that it can again.
	Trouble(ctx context.Context, channel uuid.UUID, reason string)
}

// AlertStore keeps what someone wants to be told of, and what they were told.
type AlertStore interface {
	// LockAlerts makes everyone else who calls it wait until this transaction ends. Whatever changes
	// anything below, other than a delivery, begins with it. It comes after the locks of sources, and
	// before that of an account.
	LockAlerts(ctx context.Context) error

	// AlertChannels lists the channels, the oldest first.
	AlertChannels(ctx context.Context) ([]domain.AlertChannel, error)
	AlertChannel(ctx context.Context, id uuid.UUID) (domain.AlertChannel, error)
	// CreateAlertChannel stores the channel with the times that are in it, as UpdateAlertChannel does.
	CreateAlertChannel(ctx context.Context, channel domain.AlertChannel) error
	// UpdateAlertChannel replaces everything but the kind, when it was created, and how sending went.
	UpdateAlertChannel(ctx context.Context, channel domain.AlertChannel) error
	// NoteAlertChannel notes how sending went: why it failed, or empty. The time stays if it is nil.
	NoteAlertChannel(ctx context.Context, id uuid.UUID, lastError string, sentAt *time.Time) error
	// DeleteAlertChannel removes its deliveries and link tokens too.
	DeleteAlertChannel(ctx context.Context, id uuid.UUID) error

	// AlertRules lists the rules, the oldest first.
	AlertRules(ctx context.Context) ([]domain.AlertRule, error)
	AlertRule(ctx context.Context, id uuid.UUID) (domain.AlertRule, error)
	// CreateAlertRule stores the rule with the times that are in it, as UpdateAlertRule does. There is at
	// most one for each starter key that is not empty.
	CreateAlertRule(ctx context.Context, rule domain.AlertRule) error
	// UpdateAlertRule replaces everything but when it was created.
	UpdateAlertRule(ctx context.Context, rule domain.AlertRule) error
	// DeleteAlertRule removes its states too. Its incidents stay, with uuid.Nil in place of its ID.
	DeleteAlertRule(ctx context.Context, id uuid.UUID) error

	// AlertStates lists all of them, by rule, source and entity.
	AlertStates(ctx context.Context) ([]domain.AlertState, error)
	// AlertStatesOf lists those about one source, in the same order.
	AlertStatesOf(ctx context.Context, kind domain.SourceKind, id uuid.UUID) ([]domain.AlertState, error)
	// PutAlertStates stores each state in place of the one that is about the same.
	PutAlertStates(ctx context.Context, states []domain.AlertState) error
	// DeleteAlertStates removes the states that are about the same as those given. What is not there is
	// left out.
	DeleteAlertStates(ctx context.Context, states []domain.AlertState) error

	AlertIncident(ctx context.Context, id uuid.UUID) (domain.AlertIncident, error)
	// AlertIncidents lists up to limit incidents that began before a time, unless it is zero, the newest
	// first. An empty status is any.
	AlertIncidents(ctx context.Context, status domain.IncidentStatus, before time.Time, limit int) ([]domain.AlertIncident, error)
	CountFiringIncidents(ctx context.Context) (int, error)
	CreateAlertIncident(ctx context.Context, incident domain.AlertIncident) error
	// UpdateAlertIncident replaces the status, the summary, the detail and when it was resolved.
	UpdateAlertIncident(ctx context.Context, incident domain.AlertIncident) error
	// SetAlertRefs stores what one channel said about its message on an incident, and leaves what the
	// others said.
	SetAlertRefs(ctx context.Context, incident, channel uuid.UUID, refs domain.AlertRefs) error

	AddAlertDeliveries(ctx context.Context, deliveries []domain.AlertDelivery) error
	// PendingAlertDeliveries lists what is still to be sent: first what was not tried yet, then what is
	// tried again, and last what is held back for a digest, so that a limit never hides news behind what
	// has to wait. Each of them has the oldest first.
	PendingAlertDeliveries(ctx context.Context, limit int) ([]domain.AlertDelivery, error)
	// AlertDeliveriesOf lists everything that was or is to be sent about an incident, the oldest first.
	AlertDeliveriesOf(ctx context.Context, incident uuid.UUID) ([]domain.AlertDelivery, error)
	// UpdateAlertDeliveries replaces the group key, the status, the attempts, when to try next, the last
	// error and when it was sent. One that is gone is left out.
	UpdateAlertDeliveries(ctx context.Context, deliveries []domain.AlertDelivery) error

	// AlertMutes lists those that have not ended at a time, the first to end first.
	AlertMutes(ctx context.Context, now time.Time) ([]domain.AlertMute, error)
	AddAlertMute(ctx context.Context, mute domain.AlertMute) error
	DeleteAlertMute(ctx context.Context, id uuid.UUID) error

	AddAlertLinkToken(ctx context.Context, token domain.AlertLinkToken) error
	// UseAlertLinkToken spends a token of a channel. One that was used or has expired is
	// domain.ErrNotFound, and of two at the same time, one gets that.
	UseAlertLinkToken(ctx context.Context, tokenHash string, channel uuid.UUID, now time.Time) error

	// PruneAlerts removes the incidents that were resolved, and the deliveries that were settled, before
	// a time, and the mutes and link tokens that ended before it.
	PruneAlerts(ctx context.Context, before time.Time) error
}

// What follows is optional for an AlertChannelPlugin.

// AlertChannelLinker is for a channel that learns from the other side where to send to, such as from a
// chat that someone opens.
type AlertChannelLinker interface {
	// LinkFields are the fields of the config that linking fills in. Nobody else can change them, and
	// they are not exported.
	LinkFields() []string
	// Invite returns the address to open with a code, and the config, in which more may be known now.
	Invite(ctx context.Context, cfg, secret json.RawMessage, code string) (link string, config json.RawMessage, err error)
	// Linked returns the config with a chat in it.
	Linked(cfg json.RawMessage, chat domain.AlertChat) (json.RawMessage, error)
	// LinkedTo returns the chat that is in the config, and whether there is one.
	LinkedTo(cfg json.RawMessage) (domain.AlertChat, bool)
	// Unlinked returns the config without the chat.
	Unlinked(cfg json.RawMessage) (json.RawMessage, error)
}

// AlertChannelListener is for a channel that people can answer on.
type AlertChannelListener interface {
	// Listen begins to listen on these channels, goes on with those it listens on already, and ends the
	// others. It returns without waiting for the other side. It is called at the start, and whenever a
	// channel was changed.
	Listen(ctx context.Context, channels []domain.AlertChannelRuntime, desk AlertDesk)
	// Close ends all of it, and waits until nothing is being answered any more.
	Close()
}

// AlertWebhookReceiver is for an AlertChannelListener that the other side can call.
type AlertWebhookReceiver interface {
	// ReceiveWebhook takes a call for a channel. It returns domain.ErrNotFound unless the channel takes
	// calls and the token is the right one.
	ReceiveWebhook(ctx context.Context, channel uuid.UUID, token string, body []byte) error
}
