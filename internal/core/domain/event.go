package domain

import (
	"time"

	"github.com/google/uuid"
)

// EventKind names what happened, for the pages that are open.
type EventKind string

// What can happen.
const (
	EventBookmarkProbe     EventKind = "bookmark.probe"
	EventBookmarkChanged   EventKind = "bookmark.changed"
	EventConnectorSnapshot EventKind = "connector.snapshot"
	EventConnectorChanged  EventKind = "connector.changed"
	EventWidgetChanged     EventKind = "widget.changed"
	EventEmbedChanged      EventKind = "embed.changed"
	// EventUpdateChanged means that there is another release, or that an update moved on.
	EventUpdateChanged EventKind = "update.changed"
	// EventAlertChanged means that something fired, is over or was muted, or that a rule or a channel
	// changed.
	EventAlertChanged EventKind = "alert.changed"
	// EventPluginsChanged means that an external plugin was installed or removed, or that it started,
	// stopped or was changed: there may be others now.
	EventPluginsChanged EventKind = "plugins.changed"
	// EventResync means that events were left out, so whoever listens has to load again what
	// they show.
	EventResync EventKind = "resync"
)

// Event is one thing that happened. Later events have higher IDs.
type Event struct {
	ID   uint64
	Kind EventKind
	// At is when it was made known, by which time what it is about was stored.
	At time.Time
	// Snapshot is the measurement, for the kinds that are about one.
	Snapshot *Snapshot
	// Reason says why the measurement is not ok.
	Reason string
	// UptimePct is how much of the last day a bookmark's service was up, after this measurement,
	// or nil when that is not known.
	UptimePct *float64
	// Change is what was changed, for the kinds that end in changed.
	Change *Change
}

// ChangeAction is what was done to something.
type ChangeAction string

// What can be done.
const (
	ActionCreated   ChangeAction = "created"
	ActionUpdated   ChangeAction = "updated"
	ActionDeleted   ChangeAction = "deleted"
	ActionReordered ChangeAction = "reordered"
	ActionImported  ChangeAction = "imported"
)

// Change is what was done, and to which thing. When it is about all of them, ID is uuid.Nil.
type Change struct {
	Action ChangeAction
	ID     uuid.UUID
}
