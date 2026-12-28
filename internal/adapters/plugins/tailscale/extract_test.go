package tailscale

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestExtractSignals(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	driver.now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }

	signals := driver.ExtractSignals(json.RawMessage(`{
		"summary":{"devices_total":4,"devices_online":2,"keys_expiring_soon":1},
		"devices":[
			{"id":"1","hostname":"laptop","online":true,"expires":"2026-01-11T12:00:00Z"},
			{"id":"2","name":"server.example.ts.net","online":true,"expires":"2026-01-02T00:00:00Z","key_expiry_disabled":true},
			{"id":"3","hostname":"phone","online":false,"expires":"2025-12-31T00:00:00Z","key_expired":true},
			{"id":"4","hostname":"tv","online":false}, {}]}`), domain.Connector{})

	expiry := func(year int, month time.Month, day, hour int) *time.Time {
		at := time.Date(year, month, day, hour, 0, 0, 0, time.UTC)

		return &at
	}
	numeric := func(key, label string, value float64) domain.Signal {
		return domain.Signal{Key: key, Label: label, Kind: domain.SignalNumeric, Value: value}
	}
	online := func(id, name string, value float64) domain.Signal {
		return domain.Signal{Key: "device.online", Entity: id, EntityLabel: name, Label: "Device is online", Kind: domain.SignalState, Value: value}
	}
	expires := func(id, name string, days float64, at *time.Time) domain.Signal {
		return domain.Signal{
			Key: "device.key_expiry", Entity: id, EntityLabel: name, Label: "Key of the device expires", Unit: "days",
			Kind: domain.SignalExpiry, Value: days, Timestamp: at,
		}
	}

	assert.Equal(t, []domain.Signal{
		numeric("devices.online", "Devices online", 2), numeric("devices.total", "Devices", 4), numeric("keys.expiring", "Keys that expire soon", 1),
		online("1", "laptop", 1), expires("1", "laptop", 10.5, expiry(2026, 1, 11, 12)),
		online("2", "server.example.ts.net", 1), // Its key does not expire.
		online("3", "phone", 0), expires("3", "phone", -1, expiry(2025, 12, 31, 0)),
		online("4", "tv", 0),
	}, signals)

	for _, signal := range signals {
		assert.True(t, signal.Valid(), signal.Key)
	}

	for _, odd := range []string{`{}`, `null`, `[]`, `{"devices":7}`, ``} {
		assert.Empty(t, driver.ExtractSignals(json.RawMessage(odd), domain.Connector{}), odd)
	}

	require.Len(t, driver.ExtractSignals(json.RawMessage(`{"devices":[]}`), domain.Connector{}), 3, "an empty tailnet is one too")
}
