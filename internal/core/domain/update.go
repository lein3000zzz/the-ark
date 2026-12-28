package domain

import (
	"errors"
	"time"
)

// Release is a published version of The Ark.
type Release struct {
	// Version is the tag without the v, such as 1.2.3.
	Version string
	Tag     string
	Title   string
	// Notes say what changed, in Markdown.
	Notes       string
	URL         string
	PublishedAt time.Time
}

// What can go wrong with updates.
var (
	// ErrNoRelease means that there is nothing to update to yet.
	ErrNoRelease = errors.New("there is no release yet")
	// ErrNoUpdater means that updates are applied by hand here.
	ErrNoUpdater = errors.New("no updater is set up: set ARK_UPDATER_TOKEN and start the updater profile")
	// ErrUpdating means that an update has to end before another can start.
	ErrUpdating = errors.New("an update is running already")
	// ErrUpdaterFailed is wrapped with why the updater did not do what it was asked to.
	ErrUpdaterFailed = errors.New("the updater cannot be used")
)

// UpdateState is how far an update got.
type UpdateState string

// The states of an update. All but the first two are how it ended.
const (
	UpdateIdle       UpdateState = "idle"
	UpdateRunning    UpdateState = "running"
	UpdateSucceeded  UpdateState = "succeeded"
	UpdateRolledBack UpdateState = "rolled_back"
	UpdateFailed     UpdateState = "failed"
)

// Ended says whether there is an outcome.
func (s UpdateState) Ended() bool {
	return s == UpdateSucceeded || s == UpdateRolledBack || s == UpdateFailed
}

// UpdateJob is the latest update.
type UpdateJob struct {
	State UpdateState
	// TargetVersion is what it updates to, and PreviousVersion what ran when it was started.
	TargetVersion   string
	PreviousVersion string
	StartedAt       time.Time
	FinishedAt      time.Time
	// Message says how it is going or how it went.
	Message string
	// LogTail is the end of what was done.
	LogTail string
}

// UpdateNotices says what the admin gets mail about.
type UpdateNotices struct {
	Available bool
	Result    bool
}

// DefaultUpdateNotices is what applies until someone chooses.
func DefaultUpdateNotices() UpdateNotices { return UpdateNotices{Available: true, Result: true} }
