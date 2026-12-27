package domain

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Status is how something The Ark watches was doing when it was last looked at.
type Status string

// How something can be doing.
const (
	StatusUnknown  Status = "unknown"
	StatusOK       Status = "ok"
	StatusDegraded Status = "degraded"
	StatusError    Status = "error"
)

// SourceKind is what a measurement is of.
type SourceKind string

// What is measured.
const (
	SourceBookmark  SourceKind = "bookmark"
	SourceConnector SourceKind = "connector"
)

// The metrics every source has.
const (
	// MetricLatency is how long it took to answer, in milliseconds.
	MetricLatency = "latency_ms"
	// MetricUp is 1 for a source that answered and 0 for one that did not. Over an hour it is
	// the part of the time that the source was up.
	MetricUp = "up"
)

// How long measurements are kept.
const (
	SnapshotRetention = 7 * 24 * time.Hour
	RollupRetention   = 30 * 24 * time.Hour
)

// How often something may be looked at.
const (
	MinIntervalSec              = 10
	MaxIntervalSec              = 24 * 60 * 60
	DefaultProbeIntervalSec     = 60
	DefaultConnectorIntervalSec = 30
)

const maxReasonLength = 500

// MetricSample is one number of one measurement.
type MetricSample struct {
	Key   string
	Value float64
	// RecordedAt is the time of the measurement unless set.
	RecordedAt time.Time
}

// Snapshot is one measurement of a source.
type Snapshot struct {
	ID         int64
	SourceKind SourceKind
	SourceID   uuid.UUID
	Status     Status
	// LatencyMS is nil when there was no answer.
	LatencyMS *int
	// Payload is what the source said, as JSON.
	Payload json.RawMessage
	// Metrics are the numbers to draw over time.
	Metrics    map[string]float64
	RecordedAt time.Time
}

// Rollup is one metric of one source over one hour.
type Rollup struct {
	SourceKind SourceKind
	SourceID   uuid.UUID
	Key        string
	Bucket     time.Time
	Avg        float64
	Min        float64
	Max        float64
	Count      int
}

// HistoryRange is how far back a chart goes.
type HistoryRange string

// How far back a chart can go.
const (
	RangeHour  HistoryRange = "1h"
	RangeDay   HistoryRange = "24h"
	RangeWeek  HistoryRange = "7d"
	RangeMonth HistoryRange = "30d"
)

// History is a source's metrics over time, in columns: every series has one value for each
// of the times.
type History struct {
	Range HistoryRange
	// Step is the time that each value stands for, or 0 when it is a single measurement.
	Step   time.Duration
	Times  []time.Time
	Series []Series
}

// Series is one metric over time. A nil is a time without a value.
type Series struct {
	Key string
	Avg []*float64
	Min []*float64
	Max []*float64
}

// CleanReason makes what a server answered, or why it did not, fit to be stored and shown on
// one line.
func CleanReason(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}

		return r
	}, strings.ToValidUTF8(text, ""))
	text = strings.Join(strings.Fields(text), " ")

	if utf8.RuneCountInString(text) > maxReasonLength {
		text = string([]rune(text)[:maxReasonLength]) + "…"
	}

	return text
}

func validInterval(seconds int) error {
	if seconds < MinIntervalSec || seconds > MaxIntervalSec {
		return Invalid("the interval must be from %d to %d seconds", MinIntervalSec, MaxIntervalSec)
	}

	return nil
}
