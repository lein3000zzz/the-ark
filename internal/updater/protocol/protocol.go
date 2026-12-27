// Package protocol is what the API and the updater say to each other.
package protocol

import "time"

// The updater's paths. All but PathHealth need the token, as a bearer token.
const (
	PathHealth = "/healthz"
	PathStatus = "/status"
	PathApply  = "/apply"
)

// The states of an update.
const (
	StateIdle       = "idle"
	StateRunning    = "running"
	StateSucceeded  = "succeeded"
	StateRolledBack = "rolled_back"
	StateFailed     = "failed"
)

// ApplyRequest asks for an update to a version, such as 1.2.3.
type ApplyRequest struct {
	Version string `json:"version"`
}

// Status is the latest update.
type Status struct {
	State           string    `json:"state"`
	TargetVersion   string    `json:"target_version,omitempty"`
	PreviousVersion string    `json:"previous_version,omitempty"`
	StartedAt       time.Time `json:"started_at,omitzero"`
	FinishedAt      time.Time `json:"finished_at,omitzero"`
	Message         string    `json:"message,omitempty"`
	LogTail         string    `json:"log_tail,omitempty"`
}

// Failure is the body of every answer that is not what was asked for.
type Failure struct {
	Error string `json:"error"`
}
