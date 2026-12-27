package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// Where the settings keep what is known. An update replaces this very process, so nothing that
// matters is only in memory.
const (
	checkKey     = "updates.check"
	jobKey       = "updates.job"
	noticesKey   = "updates.notices"
	announcedKey = "updates.announced"
)

// maxAnnounced is how many releases are remembered. Older ones are never the latest again.
const maxAnnounced = 50

// checkRecord is how the last look for a release went.
type checkRecord struct {
	CheckedAt time.Time      `json:"checked_at,omitzero"`
	Error     string         `json:"error,omitempty"`
	Latest    *releaseRecord `json:"latest,omitempty"`
}

type releaseRecord struct {
	Version     string    `json:"version"`
	Tag         string    `json:"tag"`
	Title       string    `json:"title"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
}

// jobRecord is the latest update.
type jobRecord struct {
	State           domain.UpdateState `json:"state"`
	TargetVersion   string             `json:"target_version"`
	PreviousVersion string             `json:"previous_version"`
	StartedAt       time.Time          `json:"started_at"`
	FinishedAt      time.Time          `json:"finished_at,omitzero"`
	Message         string             `json:"message"`
	LogTail         string             `json:"log_tail"`
	// Settled means that nobody has to be told how it ended any more.
	Settled bool `json:"settled"`
	// Assumed means that the updater did not say so itself. What it says later counts.
	Assumed bool `json:"assumed,omitempty"`
}

func (r jobRecord) job() domain.UpdateJob {
	job := domain.UpdateJob{
		State: r.State, TargetVersion: r.TargetVersion, PreviousVersion: r.PreviousVersion,
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Message: r.Message, LogTail: r.LogTail,
	}
	if job.State == "" {
		job.State = domain.UpdateIdle
	}

	return job
}

func recordOf(job domain.UpdateJob) jobRecord {
	return jobRecord{
		State: job.State, TargetVersion: job.TargetVersion, PreviousVersion: job.PreviousVersion,
		StartedAt: job.StartedAt, FinishedAt: job.FinishedAt, Message: job.Message, LogTail: job.LogTail,
	}
}

type noticesRecord struct {
	Available bool `json:"email_notify_available"`
	Result    bool `json:"email_notify_result"`
}

// announcedRecord has the tags of the releases that there was mail about.
type announcedRecord struct {
	Tags []string `json:"tags"`
}

// read returns a setting, or fallback if it was never stored.
func read[T any](ctx context.Context, get func(context.Context, string) (json.RawMessage, error), key string, fallback T) (T, error) {
	raw, err := get(ctx, key)
	if errors.Is(err, domain.ErrNotFound) {
		return fallback, nil
	}

	var value T

	if err == nil {
		err = json.Unmarshal(raw, &value)
	}

	if err != nil {
		return value, fmt.Errorf("read %s: %w", key, err)
	}

	return value, nil
}

func write(ctx context.Context, store ports.SettingStore, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode %s: %w", key, err)
	}

	if err := store.PutSetting(ctx, key, raw); err != nil {
		return fmt.Errorf("store %s: %w", key, err)
	}

	return nil
}
