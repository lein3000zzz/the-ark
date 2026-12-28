package telemetry_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const (
	secretKey = "0123456789abcdef0123456789abcdef"
	token     = "pve-token-hunter2"
)

type fixture struct {
	*telemetry.Connectors

	store  *memstore.Store
	hub    *events.Hub
	driver *memstore.Driver
	// registry has the plugin around the driver.
	registry *ports.PluginRegistry
}

func newFixture(t *testing.T, wrap func(ports.ConnectorPlugin) ports.ConnectorPlugin) *fixture {
	t.Helper()

	secrets, err := vault.New(secretKey)
	require.NoError(t, err)

	f := &fixture{store: memstore.New(), hub: events.New(), driver: memstore.NewDriver("proxmox")}

	var driver ports.ConnectorPlugin = f.driver
	if wrap != nil {
		driver = wrap(driver)
	}

	registry, err := ports.NewPluginRegistry(driver)
	require.NoError(t, err)

	f.registry = registry
	f.Connectors = telemetry.NewConnectors(telemetry.Options{
		Store: f.store, Vault: secrets, Registry: registry, Events: f.hub, Log: logging.Noop(),
	})

	return f
}

func input(url, token string) telemetry.ConnectorInput {
	return telemetry.ConnectorInput{
		Name: "Home", Enabled: true, PollIntervalSec: 30,
		Config: json.RawMessage(fmt.Sprintf(`{"url":%q}`, url)),
		Secret: json.RawMessage(fmt.Sprintf(`{"token":%q}`, token)),
	}
}

const home = "https://pve.example.com:8006"

func (f *fixture) create(t *testing.T) domain.Connector {
	t.Helper()

	connector, err := f.Create(t.Context(), domain.Client{}, uuid.New(), "proxmox", input(home, token))
	require.NoError(t, err)

	return connector
}

func (f *fixture) update(t *testing.T, id uuid.UUID, in telemetry.ConnectorInput) (domain.Connector, error) {
	t.Helper()

	return f.Update(t.Context(), domain.Client{}, uuid.New(), id, in)
}

// received is the secret that the driver got last.
func (f *fixture) received(t *testing.T, id uuid.UUID) string {
	t.Helper()

	_, err := f.Test(t.Context(), id)
	require.NoError(t, err)

	_, secrets := f.driver.Received()

	return secrets[len(secrets)-1]
}

func TestSecretIsKeptEncrypted(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	connector := f.create(t)
	other := f.create(t)

	saved, err := f.store.Connector(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Contains(t, saved.SealedSecret, "v1:")
	assert.NotContains(t, fmt.Sprintf("%+v", saved), token)
	assert.JSONEq(t, `{"token":"`+token+`"}`, f.received(t, connector.ID))

	// Put into another connector, it does not open.
	other.SealedSecret = saved.SealedSecret
	_, err = f.store.UpdateConnector(t.Context(), other)
	require.NoError(t, err)

	_, err = f.Test(t.Context(), other.ID)
	require.ErrorIs(t, err, domain.ErrConnectorFailed)
	assert.Contains(t, err.Error(), "enter them again")

	entries, err := f.store.AuditPage(t.Context(), 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, domain.AuditConnectorCreated, entries[0].Action)
	assert.NotContains(t, fmt.Sprintf("%+v", entries), token)
	assert.NotContains(t, fmt.Sprintf("%+v", entries), "v1:")
}

func TestBlankSecretKeepsTheSavedOne(t *testing.T) {
	t.Parallel()

	for name, blank := range map[string]string{
		"nothing": "", "null": "null", "no fields": "{}", "empty fields": `{"token":""}`, "null field": `{"token":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			connector := f.create(t)

			in := input(home, "")
			in.Name, in.Secret = "Renamed", json.RawMessage(blank)
			in.Config = json.RawMessage(`{"url":"` + home + `","note":"a note leads nowhere else"}`)

			updated, err := f.update(t, connector.ID, in)
			require.NoError(t, err)
			assert.Equal(t, "Renamed", updated.Name)
			assert.JSONEq(t, `{"token":"`+token+`"}`, f.received(t, connector.ID))
		})
	}
}

func TestSecretDoesNotFollowToAnotherHost(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	connector := f.create(t)

	var invalid *domain.InvalidError

	_, err := f.update(t, connector.ID, input("https://evil.example", ""))
	require.ErrorAs(t, err, &invalid)
	assert.Contains(t, invalid.Reason, "credentials")

	saved, err := f.store.Connector(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Contains(t, string(saved.Config), home, "nothing was changed")

	// With new credentials it may.
	_, err = f.update(t, connector.ID, input("https://pve2.example.com", "another-token"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"token":"another-token"}`, f.received(t, connector.ID))
}

// lax is a driver that takes everything and does not say where a config leads.
type lax struct{ ports.ConnectorPlugin }

func (lax) Manifest() domain.PluginManifest { return memstore.BasicManifest("proxmox") }

func (lax) ValidateConfig(json.RawMessage) error { return nil }
func (lax) ValidateSecret(json.RawMessage) error { return nil }

func TestWithoutAnEndpointAnyChangeDropsTheSecret(t *testing.T) {
	t.Parallel()

	f := newFixture(t, func(driver ports.ConnectorPlugin) ports.ConnectorPlugin { return lax{driver} })
	connector := f.create(t)

	in := input(home, "")
	in.Config = json.RawMessage(`{ "url" : "` + home + `" }`)

	updated, err := f.update(t, connector.ID, in)
	require.NoError(t, err)
	assert.True(t, updated.HasSecret(), "the same, written differently")

	updated, err = f.update(t, connector.ID, input("https://evil.example", ""))
	require.NoError(t, err)
	assert.False(t, updated.HasSecret())
	assert.Equal(t, "{}", f.received(t, connector.ID))
}

func TestCredentialsAreRefusedInTheConfig(t *testing.T) {
	t.Parallel()

	f := newFixture(t, func(driver ports.ConnectorPlugin) ports.ConnectorPlugin { return lax{driver} })

	for config, allowed := range map[string]bool{
		`{"url":"x","password":"hunter2"}`:          false,
		`{"url":"x","API-Key":"hunter2"}`:           false,
		`{"nodes":[{"auth":{"token":"hunter2"}}]}`:  false,
		`{"url":"x","token_id":"ark@pve!dash"}`:     true,
		`{"url":"x","verify_tls":true,"port":8006}`: true,
	} {
		in := input(home, token)
		in.Config = json.RawMessage(config)

		_, err := f.Create(t.Context(), domain.Client{}, uuid.New(), "proxmox", in)
		if allowed {
			require.NoError(t, err, config)

			continue
		}

		var invalid *domain.InvalidError

		require.ErrorAs(t, err, &invalid, config)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}
}

func TestInvalidConnectors(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		kind   domain.ConnectorKind
		change func(*telemetry.ConnectorInput)
	}{
		"unknown kind":     {"vmware", func(*telemetry.ConnectorInput) {}},
		"no driver":        {"grafana", func(*telemetry.ConnectorInput) {}},
		"no name":          {"proxmox", func(in *telemetry.ConnectorInput) { in.Name = " " }},
		"too often":        {"proxmox", func(in *telemetry.ConnectorInput) { in.PollIntervalSec = 1 }},
		"config, no JSON":  {"proxmox", func(in *telemetry.ConnectorInput) { in.Config = []byte("{") }},
		"config, an array": {"proxmox", func(in *telemetry.ConnectorInput) { in.Config = []byte("[]") }},
		"unknown field":    {"proxmox", func(in *telemetry.ConnectorInput) { in.Config = []byte(`{"x":1}`) }},
		"bad address": {"proxmox", func(in *telemetry.ConnectorInput) {
			in.Config = []byte(`{"url":"javascript:alert(1)"}`)
		}},
		"no secret":        {"proxmox", func(in *telemetry.ConnectorInput) { in.Secret = nil }},
		"secret, a string": {"proxmox", func(in *telemetry.ConnectorInput) { in.Secret = []byte(`"x"`) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			in := input(home, token)
			test.change(&in)

			var invalid *domain.InvalidError

			_, err := f.Create(t.Context(), domain.Client{}, uuid.New(), test.kind, in)
			require.ErrorAs(t, err, &invalid)

			all, err := f.List(t.Context())
			require.NoError(t, err)
			assert.Empty(t, all)
		})
	}
}

func TestPollStoresAndTells(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	connector := f.create(t)
	queue := f.hub.Subscribe(t.Context())

	_, snapshot, err := f.Get(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Nil(t, snapshot, "before the first poll")

	latency := 12

	f.driver.Answer(func(context.Context) (ports.PollResult, error) {
		return ports.PollResult{
			Status: domain.StatusDegraded, Reason: "a node is down", LatencyMS: &latency,
			Payload: json.RawMessage(`{"machines":["web\u0000"], "big": 12345678901234567890}`),
			Samples: []domain.MetricSample{
				{Key: "cpu", Value: 0.5},
				{Key: "clock", Value: 1, RecordedAt: time.Now().Add(48 * time.Hour)},
				{Key: "broken", Value: math.NaN()},
				{Key: "endless", Value: math.Inf(1)},
				{Key: "", Value: 1},
				{Key: "cpu.web\x00", Value: 1},
				{Key: "cpu.\xff", Value: 1},
			},
		}, nil
	})

	polled, _, err := f.PollNow(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusDegraded, polled.LastStatus)
	assert.Equal(t, "a node is down", polled.LastError)
	assert.NotNil(t, polled.LastPolledAt)

	saved, snapshot, err := f.Get(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Equal(t, "a node is down", saved.LastError)
	assert.JSONEq(t, `{"machines":["web"], "big": 12345678901234567890}`, string(snapshot.Payload))
	assert.Equal(t, map[string]float64{"up": 1, "latency_ms": 12, "cpu": 0.5, "clock": 1}, snapshot.Metrics)

	event := <-queue
	assert.Equal(t, domain.EventConnectorSnapshot, event.Kind)
	assert.Equal(t, connector.ID, event.Snapshot.SourceID)
	assert.Equal(t, "a node is down", event.Reason)

	rollups, err := f.store.RollupsSince(t.Context(), domain.SourceConnector, connector.ID, time.Now().Add(-2*time.Hour))
	require.NoError(t, err)
	assert.Len(t, rollups, 4)

	for _, rollup := range rollups {
		assert.False(t, rollup.Bucket.After(time.Now()), "another machine's clock does not decide")
	}
}

func TestFailuresAreResultsWithoutTheSecret(t *testing.T) {
	t.Parallel()

	answer := func(err error) func(context.Context) (ports.PollResult, error) {
		return func(context.Context) (ports.PollResult, error) { return ports.PollResult{}, err }
	}

	for name, test := range map[string]struct {
		poll   func(context.Context) (ports.PollResult, error)
		reason string
	}{
		"an error that quotes the token": {
			answer(errors.New("GET https://pve/?token=" + token + ": 401\nUnauthorized")), "?token=[hidden]: 401 Unauthorized",
		},
		"a reason that quotes the token": {func(context.Context) (ports.PollResult, error) {
			return ports.PollResult{Status: domain.StatusError, Reason: "refused " + token}, nil
		}, "refused [hidden]"},
		"a timeout": {answer(fmt.Errorf("dial: %w", context.DeadlineExceeded)), "no answer in time"},
		"a panic": {func(context.Context) (ports.PollResult, error) {
			panic("index out of range")
		}, "something unexpected"},
		"not an object": {func(context.Context) (ports.PollResult, error) {
			return ports.PollResult{Payload: json.RawMessage(`<html>`)}, nil
		}, "something unexpected"},
		"too much": {func(context.Context) (ports.PollResult, error) {
			return ports.PollResult{Payload: make(json.RawMessage, 2*1024*1024)}, nil
		}, "too much"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			connector := f.create(t)
			f.driver.Answer(test.poll)

			polled, snapshot, err := f.PollNow(t.Context(), connector.ID)
			require.NoError(t, err)
			assert.Equal(t, domain.StatusError, polled.LastStatus)
			assert.Contains(t, polled.LastError, test.reason)
			assert.NotContains(t, polled.LastError, token)
			assert.InDelta(t, 0, snapshot.Metrics[domain.MetricUp], 0)
		})
	}
}

// Someone who leaves the page does not make a system one that is down, and neither does the
// server's own shutdown.
func TestStoppingIsNotAFailure(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	connector := f.create(t)

	gone, cancel := context.WithCancel(t.Context())

	f.driver.Answer(func(ctx context.Context) (ports.PollResult, error) {
		cancel()

		return ports.PollResult{Status: domain.StatusOK}, ctx.Err()
	})

	polled, _, err := f.PollNow(gone, connector.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusOK, polled.LastStatus)

	stopped, stop := context.WithCancel(t.Context())

	f.driver.Answer(func(ctx context.Context) (ports.PollResult, error) {
		stop()

		return ports.PollResult{}, ctx.Err()
	})

	_, err = f.Poll(stopped, connector.ID)
	require.ErrorIs(t, err, context.Canceled)

	saved, err := f.store.Connector(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusOK, saved.LastStatus)
}

func TestDeleteDuringAPollLeavesNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	connector := f.create(t)

	f.driver.Answer(func(ctx context.Context) (ports.PollResult, error) {
		return ports.PollResult{Status: domain.StatusOK}, f.Delete(ctx, domain.Client{}, uuid.New(), connector.ID)
	})

	_, _, err := f.PollNow(t.Context(), connector.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)

	left, err := f.store.SnapshotsSince(t.Context(), domain.SourceConnector, connector.ID, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, left)
}

// What the old address said is no news of the new one.
func TestAnUpdateDuringAPollDropsTheResult(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	connector := f.create(t)

	f.driver.Answer(func(ctx context.Context) (ports.PollResult, error) {
		_, err := f.Update(ctx, domain.Client{}, uuid.New(), connector.ID, input("https://pve2.example.com", "another-token"))

		return ports.PollResult{}, errors.Join(errors.New("refused"), err)
	})

	_, _, err := f.PollNow(t.Context(), connector.ID)
	require.ErrorIs(t, err, domain.ErrChanged)

	saved, snapshot, err := f.Get(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusUnknown, saved.LastStatus)
	assert.Nil(t, snapshot)
}

func record(t *testing.T, store ports.Store, source uuid.UUID, latency int, at time.Time) {
	t.Helper()

	snapshot := domain.Snapshot{
		SourceKind: domain.SourceBookmark, SourceID: source, Status: domain.StatusOK, LatencyMS: &latency, RecordedAt: at,
	}
	if latency == 0 {
		snapshot.Status, snapshot.LatencyMS = domain.StatusError, nil
	}

	_, err := telemetry.Record(t.Context(), store, snapshot, nil)
	require.NoError(t, err)
}

func values(t *testing.T, history domain.History, key string) []any {
	t.Helper()

	for _, series := range history.Series {
		if series.Key != key {
			continue
		}

		all := make([]any, len(series.Avg))

		for i, value := range series.Avg {
			if value != nil {
				all[i] = *value
			}
		}

		return all
	}

	t.Fatalf("no series %q", key)

	return nil
}

func TestHistory(t *testing.T) {
	t.Parallel()

	store, source := memstore.New(), uuid.New()
	at := time.Date(2026, 1, 15, 12, 30, 0, 0, time.UTC)

	for _, probe := range []struct {
		before  time.Duration
		latency int
	}{
		{20 * 24 * time.Hour, 80},
		{3 * 24 * time.Hour, 40},
		{3*24*time.Hour - time.Minute, 60},
		{5 * time.Hour, 0}, // Down.
		{30 * time.Minute, 10},
		{29 * time.Minute, 20},
		{time.Minute, 0}, // Down.
	} {
		record(t, store, source, probe.latency, at.Add(-probe.before))
	}

	read := func(period domain.HistoryRange) domain.History {
		history, err := telemetry.ReadHistory(t.Context(), store, domain.SourceBookmark, source, period, at)
		require.NoError(t, err)
		assert.Equal(t, period, history.Range)

		for _, series := range history.Series {
			assert.Len(t, series.Avg, len(history.Times))
			assert.Len(t, series.Min, len(history.Times))
			assert.Len(t, series.Max, len(history.Times))
		}

		return history
	}

	hour := read(domain.RangeHour)
	assert.Zero(t, hour.Step)
	assert.Equal(t, []any{10.0, 20.0, nil}, values(t, hour, domain.MetricLatency), "every probe by itself")
	assert.Equal(t, []any{1.0, 1.0, 0.0}, values(t, hour, domain.MetricUp))

	day := read(domain.RangeDay)
	assert.Equal(t, 5*time.Minute, day.Step)
	assert.Equal(t, []any{nil, 15.0, nil}, values(t, day, domain.MetricLatency))

	week := read(domain.RangeWeek)
	assert.Equal(t, time.Hour, week.Step)
	assert.Equal(t, []any{50.0, nil, 15.0}, values(t, week, domain.MetricLatency))
	assert.InDelta(t, 2.0/3, values(t, week, domain.MetricUp)[2], 1e-9)

	month := read(domain.RangeMonth)
	assert.Equal(t, []any{80.0, 50.0, nil, 15.0}, values(t, month, domain.MetricLatency))

	_, err := telemetry.ReadHistory(t.Context(), store, domain.SourceBookmark, source, "1y", at)
	require.Error(t, err)

	empty, err := telemetry.ReadHistory(t.Context(), store, domain.SourceBookmark, uuid.New(), domain.RangeWeek, at)
	require.NoError(t, err)
	assert.Empty(t, empty.Times)
}

// actor is a plugin that does things and is not read from.
type actor struct{ ports.ConnectorPlugin }

func (actor) Manifest() domain.PluginManifest {
	manifest := memstore.BasicManifest("proxmox")
	manifest.Capabilities = []domain.PluginCapability{domain.CapabilityActions, domain.CapabilityQueries}
	manifest.ActionSpecs = []domain.ActionSpec{{Name: "restart", Label: "Restart"}}
	manifest.QuerySpecs = []domain.QuerySpec{{Name: "status", Label: "Status"}}

	return manifest
}

func (actor) ActionAllowed(string, json.RawMessage) bool { return true }

func (actor) ExecuteAction(_ context.Context, request domain.PluginActionRequest) (domain.PluginActionResult, error) {
	return domain.PluginActionResult{}, domain.Invalid("refused: %s", request.Secret)
}

func (actor) ExecuteQuery(_ context.Context, request domain.PluginQueryRequest) (domain.PluginQueryResult, error) {
	return domain.PluginQueryResult{}, domain.Invalid("refused: %s", request.Secret)
}

func TestPluginsAreAskedForWhatTheyClaim(t *testing.T) {
	t.Parallel()

	f := newFixture(t, func(plugin ports.ConnectorPlugin) ports.ConnectorPlugin { return actor{plugin} })
	connector := f.create(t)

	targets, err := f.Targets(t.Context())
	require.NoError(t, err)
	assert.Empty(t, targets, "it is not one to read from")

	var invalid *domain.InvalidError

	_, _, err = f.PollNow(t.Context(), connector.ID)
	require.ErrorAs(t, err, &invalid)

	// Also a refusal must not quote the credentials.
	_, err = f.Execute(t.Context(), domain.Client{}, uuid.New(), connector.ID, telemetry.Command{Name: "restart"})
	require.ErrorAs(t, err, &invalid)
	assert.NotContains(t, invalid.Reason, token)

	_, err = f.Query(t.Context(), connector.ID, telemetry.Command{Name: "status"})
	require.ErrorAs(t, err, &invalid)
	assert.NotContains(t, invalid.Reason, token)

	entries, err := f.store.AuditPage(t.Context(), 0, 1)
	require.NoError(t, err)
	assert.Equal(t, "refused", entries[0].Metadata["result"])
	assert.NotContains(t, entries[0].Metadata["reason"], token)
}

func TestAPollWithoutThePluginChangesNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	connector := f.create(t)

	_, _, err := f.PollNow(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.True(t, f.registry.Unregister("proxmox"))

	_, _, err = f.PollNow(t.Context(), connector.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)

	saved, snapshot, err := f.Get(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusOK, saved.LastStatus)
	assert.Equal(t, domain.StatusOK, snapshot.Status)
}
