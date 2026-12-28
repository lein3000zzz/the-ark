package webhook

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// payloadVersion goes up when something that is there changes its meaning.
const payloadVersion = 1

// payload is the body of a request. What it says of one incident at the top is about the first item.
type payload struct {
	Version    int                  `json:"version"`
	Event      domain.AlertEvent    `json:"event"`
	Severity   domain.AlertSeverity `json:"severity"`
	Summary    string               `json:"summary"`
	Detail     string               `json:"detail"`
	IncidentID *uuid.UUID           `json:"incident_id"`
	Items      []payloadItem        `json:"items"`
	period

	SentAt time.Time `json:"sent_at"`
	URL    string    `json:"url"`
}

type payloadItem struct {
	IncidentID *uuid.UUID           `json:"incident_id"`
	Event      domain.AlertEvent    `json:"event"`
	Severity   domain.AlertSeverity `json:"severity"`
	Summary    string               `json:"summary"`
	Place      string               `json:"place"`
	Detail     string               `json:"detail"`
	period
}

type period struct {
	StartedAt   *time.Time `json:"started_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	DurationSec int64      `json:"duration_sec"`
}

// encode writes a message as the body of a request.
func encode(message domain.AlertMessage, now time.Time) ([]byte, error) {
	body := payload{
		Version: payloadVersion, Event: message.Event, Severity: message.Severity, Summary: message.Title, Detail: message.Text,
		Items: make([]payloadItem, 0, len(message.Items)), SentAt: seconds(now), URL: message.URL,
	}

	for _, item := range message.Items {
		body.Items = append(body.Items, payloadItem{
			IncidentID: known(item.IncidentID), Event: item.Event, Severity: item.Severity, Summary: item.Title,
			Place: item.Place, Detail: item.Detail, period: periodOf(item, message.At),
		})
	}

	if len(body.Items) > 0 {
		body.IncidentID, body.period = body.Items[0].IncidentID, body.Items[0].period
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode alert: %w", err)
	}

	return raw, nil
}

func periodOf(item domain.AlertItem, at time.Time) period {
	if item.StartedAt.IsZero() {
		return period{}
	}

	started, end := seconds(item.StartedAt), seconds(at)
	during := period{StartedAt: &started}

	switch {
	case item.ResolvedAt != nil:
		end = seconds(*item.ResolvedAt)
		during.ResolvedAt = &end
	case item.Instant:
		// It took no time, however late the message is.
		end = started
	}

	during.DurationSec = max(0, int64(end.Sub(started)/time.Second))

	return during
}

// seconds leaves out the fractions: the database keeps fewer of them, and the same time has to look the
// same in every message.
func seconds(at time.Time) time.Time { return at.UTC().Truncate(time.Second) }

// known returns nil for the ID of an incident that is gone.
func known(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}

	return &id
}
