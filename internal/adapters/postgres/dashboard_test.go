package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/alerts/webhook"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
	"github.com/lein3000zzz/the-ark/internal/core/services/backup"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/core/services/widgets"
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

type dashboard struct {
	hub        *events.Hub
	driver     *memstore.Driver
	bookmarks  *bookmarks.Service
	widgets    *widgets.Service
	connectors *telemetry.Connectors
	alerts     *alerts.Service
}

func newDashboard(t *testing.T, store ports.Store, secrets ports.Vault) dashboard {
	t.Helper()

	d := dashboard{hub: events.New(), driver: memstore.NewDriver("proxmox")}

	registry, err := ports.NewPluginRegistry(d.driver, webhook.New(nil))
	require.NoError(t, err)

	d.alerts = alerts.New(alerts.Options{
		Store: store, Vault: secrets, Registry: registry, Events: d.hub, Log: logging.Noop(),
		GroupWindow: time.Millisecond, ReprobeDelay: time.Millisecond,
	})
	t.Cleanup(d.alerts.Close)

	d.bookmarks = bookmarks.New(bookmarks.Options{Store: store, Events: d.hub, Watcher: d.alerts})
	d.widgets = widgets.New(store, registry, d.hub)
	d.connectors = telemetry.NewConnectors(telemetry.Options{
		Store: store, Vault: secrets, Registry: registry, Events: d.hub, Watcher: d.alerts, Ark: d.alerts, Log: logging.Noop(),
	})
	d.alerts.Attach(map[domain.SourceKind]alerts.Prober{
		domain.SourceBookmark: d.bookmarks, domain.SourceConnector: d.connectors,
	}, func() bool { return true })

	return d
}

func newVault(t *testing.T) *vault.Vault {
	t.Helper()

	secrets, err := vault.New("0123456789abcdef0123456789abcdef")
	require.NoError(t, err)

	return secrets
}

func newAdmin(t *testing.T, store ports.Store) domain.User {
	t.Helper()

	user, err := store.CreateUser(t.Context(), domain.User{
		ID: uuid.New(), Email: email, DisplayName: "Ada", Role: domain.RoleAdmin, Security: domain.DefaultSecurity(),
	})
	require.NoError(t, err)

	return user
}

func connectorInput() telemetry.ConnectorInput {
	return telemetry.ConnectorInput{
		Name: "Home", Enabled: true, PollIntervalSec: 10,
		Config: json.RawMessage(`{"url":"https://pve.example.com:8006"}`), Secret: json.RawMessage(`{"token":"pve-hunter2"}`),
	}
}

// The scheduler on the real database: it polls, stores what it measures, and removes what is
// too old.
func TestSchedulerOnTheDatabase(t *testing.T) {
	t.Parallel()

	store := openEmpty(t).Store()
	d, user := newDashboard(t, store, newVault(t)), newAdmin(t, store)

	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)

	scheduler, err := telemetry.NewScheduler(telemetry.SchedulerOptions{
		Sources: []telemetry.Source{d.bookmarks, d.connectors}, Store: store, Events: d.hub,
		Metrics: observability.NoopUtility().MetricsManager, Log: logging.Noop(),
	})
	require.NoError(t, err)

	old := domain.Snapshot{SourceKind: domain.SourceBookmark, SourceID: uuid.New(), Status: domain.StatusOK}
	for _, age := range []time.Duration{time.Hour, 8 * 24 * time.Hour, 31 * 24 * time.Hour} {
		old.RecordedAt = time.Now().Add(-age)
		_, err := telemetry.Record(t.Context(), store, old, nil)
		require.NoError(t, err)
	}

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		scheduler.Run(ctx)
	}()

	require.Eventually(t, func() bool { return d.hub.Subscribers() == 1 }, 5*time.Second, time.Millisecond)

	bookmark, err := d.bookmarks.Create(t.Context(), domain.Client{}, user.ID, domain.Bookmark{
		Title: "Service", URL: server.URL, Probe: domain.Probe{Type: domain.ProbeHTTP},
	})
	require.NoError(t, err)

	latency := 7

	d.driver.Answer(func(context.Context) (ports.PollResult, error) {
		return ports.PollResult{
			LatencyMS: &latency, Payload: json.RawMessage(`{"machines":["web\u0000\ud800"]}`),
			Samples: []domain.MetricSample{{Key: "cpu", Value: 0.25}},
		}, nil
	})

	connector, err := d.connectors.Create(t.Context(), domain.Client{}, user.ID, "proxmox", connectorInput())
	require.NoError(t, err)

	assert.Eventually(t, func() bool {
		entries, err := d.bookmarks.List(t.Context())
		assert.NoError(t, err)

		saved, snapshot, err := d.connectors.Get(t.Context(), connector.ID)
		assert.NoError(t, err)

		return entries[0].Last != nil && snapshot != nil && saved.LastStatus == domain.StatusOK
	}, 10*time.Second, 10*time.Millisecond)

	stop()
	<-done

	for _, period := range []domain.HistoryRange{domain.RangeHour, domain.RangeDay, domain.RangeWeek, domain.RangeMonth} {
		history, err := d.connectors.History(t.Context(), connector.ID, period)
		require.NoError(t, err)
		require.Len(t, history.Series, 3, period)
		assert.Equal(t, "cpu", history.Series[0].Key)
		assert.InDelta(t, 0.25, *history.Series[0].Avg[0], 0)

		history, err = d.bookmarks.History(t.Context(), bookmark.ID, period)
		require.NoError(t, err)
		assert.Len(t, history.Series, 2, period)
	}

	snapshots, err := store.SnapshotsSince(t.Context(), domain.SourceBookmark, old.SourceID, time.Time{})
	require.NoError(t, err)
	assert.Len(t, snapshots, 1, "older than a week is gone")

	rollups, err := store.RollupsSince(t.Context(), domain.SourceBookmark, old.SourceID, time.Time{})
	require.NoError(t, err)
	assert.Len(t, rollups, 2, "older than a month is gone")
}

// Two pages that are opened at the same time on a new installation.
func TestFirstWidgetsRace(t *testing.T) {
	t.Parallel()

	store := openEmpty(t).Store()

	var group sync.WaitGroup

	for range 8 {
		group.Go(func() {
			list, err := widgets.New(store, nil, events.New()).List(t.Context())
			if assert.NoError(t, err) {
				assert.Len(t, list, 2)
			}
		})
	}

	group.Wait()
}

// Polls, changes, imports and deletions all lock what they touch. If they did so in different
// orders, some would fail with a deadlock.
func TestNoDeadlocksOnTheDashboard(t *testing.T) {
	t.Parallel()

	ctx, store, secrets := t.Context(), openEmpty(t).Store(), newVault(t)
	d, user := newDashboard(t, store, secrets), newAdmin(t, store)

	// It is there and back again, so that alerts begin and end all the time.
	var asked atomic.Int64

	listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if asked.Add(1)%3 == 0 {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(listener.Close)

	files := backup.New(backup.Options{
		Store: store, Mail: mail.NewSettings(store, secrets), Bookmarks: d.bookmarks, Widgets: d.widgets,
		Connectors: d.connectors, Alerts: d.alerts,
	})

	watchEverything(t, d, user, listener.URL)

	places := make([]domain.BookmarkPlace, 5)

	for i := range places {
		entry, err := d.bookmarks.Create(ctx, domain.Client{}, user.ID, domain.Bookmark{
			Title: "x", URL: listener.URL, Probe: domain.Probe{Type: domain.ProbeHTTP},
		})
		require.NoError(t, err)

		places[len(places)-1-i] = domain.BookmarkPlace{ID: entry.ID}
	}

	connector, err := d.connectors.Create(ctx, domain.Client{}, user.ID, "proxmox", connectorInput())
	require.NoError(t, err)

	_, err = d.widgets.List(ctx)
	require.NoError(t, err)

	file, err := files.Export(ctx, user)
	require.NoError(t, err)

	for range 20 {
		var group sync.WaitGroup

		try := func(name string, fn func() error) {
			group.Go(func() { assert.NoError(t, fn(), name) })
		}

		for _, place := range places {
			try("probe", func() error {
				_, err := d.bookmarks.ProbeNow(ctx, place.ID)

				return err
			})
		}

		tryAlerts(ctx, try, d, user)
		try("reorder", func() error { return d.bookmarks.Reorder(ctx, places) })
		try("import", func() error {
			_, err := files.Import(ctx, domain.Client{}, user, file)

			return err
		})
		try("import again", func() error {
			_, err := files.Import(ctx, domain.Client{}, user, file)

			return err
		})
		try("poll", func() error {
			_, _, err := d.connectors.PollNow(ctx, connector.ID)
			// The update next to it seals the credentials anew.
			if errors.Is(err, domain.ErrChanged) {
				return nil
			}

			return err
		})
		try("update", func() error {
			_, err := d.connectors.Update(ctx, domain.Client{}, user.ID, connector.ID, connectorInput())

			return err
		})
		try("add and delete", func() error {
			entry, err := d.bookmarks.Create(ctx, domain.Client{}, user.ID, domain.Bookmark{Title: "y", URL: listener.URL})
			if err != nil {
				return err
			}

			// An import in between has removed it already.
			if err := d.bookmarks.Delete(ctx, domain.Client{}, user.ID, entry.ID); err != nil &&
				!strings.Contains(err.Error(), domain.ErrNotFound.Error()) {
				return err
			}

			return nil
		})
		group.Wait()
	}
}

// watchEverything has an alert for everything that can happen, sent to an address.
func watchEverything(t *testing.T, d dashboard, user domain.User, address string) {
	t.Helper()

	_, err := d.alerts.CreateChannel(t.Context(), domain.Client{}, user.ID, "webhook", alerts.ChannelInput{
		Name: "Elsewhere", Enabled: true, Secret: json.RawMessage(`{"url":"` + address + `"}`),
	})
	require.NoError(t, err)

	atOnce := 0

	for _, rule := range []domain.AlertRule{
		{Name: "a", Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Config: domain.AlertRuleConfig{HoldSeconds: &atOnce}},
		{Name: "b", Type: domain.RuleStatus, SourceKind: domain.SourceConnector, Severity: domain.SeverityCritical},
		{Name: "c", Type: domain.RuleNoData, SourceKind: domain.SourceBookmark},
		{Name: "d", Type: domain.RuleArkEvent, SourceKind: domain.SourceArk, SignalKey: domain.ArkNewSignIn},
	} {
		rule.Enabled, rule.Scope = true, domain.ScopeAllKind

		_, err := d.alerts.CreateRule(t.Context(), domain.Client{}, user.ID, rule)
		require.NoError(t, err)
	}
}

// tryAlerts does what can be done about alerts, at the same time as everything else.
func tryAlerts(ctx context.Context, try func(name string, fn func() error), d dashboard, user domain.User) {
	try("look at the time", func() error { return d.alerts.Tick(ctx) })
	try("send", func() error {
		_, err := d.alerts.Dispatch(ctx)

		return err
	})
	try("mute", func() error {
		if _, err := d.alerts.MuteAll(ctx, time.Hour); err != nil {
			return err
		}

		return d.alerts.UnmuteAll(ctx)
	})
	try("add and delete a rule", func() error {
		rule, err := d.alerts.CreateRule(ctx, domain.Client{}, user.ID, domain.AlertRule{
			Name: "x", Enabled: true, Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Scope: domain.ScopeAllKind,
		})
		if err != nil {
			return err
		}

		rule.SignalKey = domain.SignalUp
		if _, err := d.alerts.UpdateRule(ctx, domain.Client{}, user.ID, rule.AlertRule); err != nil {
			return err
		}

		return d.alerts.DeleteRule(ctx, domain.Client{}, user.ID, rule.ID)
	})
	try("turn a starter on and off", func() error {
		return errors.Join(d.alerts.SetStarter(ctx, domain.Client{}, user.ID, "bookmark_down", true),
			d.alerts.SetStarter(ctx, domain.Client{}, user.ID, "bookmark_down", false))
	})
	try("set the quiet hours", func() error {
		_, err := d.alerts.SaveSettings(ctx, domain.Client{}, user.ID, alerts.SettingsInput{
			Settings: alerts.Settings{QuietHours: domain.DefaultQuietHours()},
		})

		return err
	})

	d.alerts.Raise(ctx, domain.ArkEvent{Kind: domain.ArkNewSignIn, Summary: "New sign-in"})
}

// Old measurements are removed while sources with old measurements are deleted.
func TestPruneAgainstDeletions(t *testing.T) {
	t.Parallel()

	const (
		sources = 60
		each    = 100
	)

	ctx, store := t.Context(), openEmpty(t).Store()
	before := time.Now().Add(-domain.SnapshotRetention)
	ids := make([]uuid.UUID, sources)

	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		for i := range ids {
			ids[i] = uuid.New()
		}

		for minute := range each {
			for _, id := range ids {
				if _, err := telemetry.Record(ctx, tx, domain.Snapshot{
					SourceKind: domain.SourceBookmark, SourceID: id, Status: domain.StatusOK,
					RecordedAt: before.Add(-time.Duration(minute+1) * time.Hour),
				}, nil); err != nil {
					return err
				}
			}
		}

		return nil
	}))

	var group sync.WaitGroup

	for part := range 4 {
		group.Go(func() {
			assert.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
				for i := part; i < sources/2; i += 4 {
					if err := tx.DeleteTelemetry(ctx, domain.SourceBookmark, ids[i]); err != nil {
						return err
					}
				}

				return nil
			}))
		})
	}

	for range 3 {
		group.Go(func() {
			_, _, err := store.PruneTelemetry(ctx, before, before)
			assert.NoError(t, err)
		})
	}

	group.Wait()

	_, _, err := store.PruneTelemetry(ctx, before, before)
	require.NoError(t, err)

	for _, id := range ids {
		left, err := store.SnapshotsSince(ctx, domain.SourceBookmark, id, time.Time{})
		require.NoError(t, err)
		require.Empty(t, left)

		rollups, err := store.RollupsSince(ctx, domain.SourceBookmark, id, time.Time{})
		require.NoError(t, err)
		require.Empty(t, rollups)
	}
}
