package telemetry_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/metrics/prommetrics"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

// source counts its polls, each of which takes a while.
type source struct {
	mu      sync.Mutex
	targets []telemetry.Target
	broken  error
	takes   time.Duration
	status  domain.Status
	polls   map[uuid.UUID][]time.Time
	running int
	most    int
}

func (s *source) set(targets ...telemetry.Target) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.targets = targets
}

func (s *source) Targets(context.Context) ([]telemetry.Target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.targets, s.broken
}

func (s *source) Poll(ctx context.Context, id uuid.UUID) (domain.Status, error) {
	s.mu.Lock()
	s.polls[id] = append(s.polls[id], time.Now())
	s.running++
	s.most = max(s.most, s.running)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.running--
	}()

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(s.takes):
		return s.status, nil
	}
}

func (s *source) count(id uuid.UUID) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.polls[id])
}

func target(interval time.Duration) telemetry.Target {
	return telemetry.Target{ID: uuid.New(), Source: "bookmark", Interval: interval, Version: "1"}
}

type running struct {
	*source

	hub     *events.Hub
	store   *memstore.Store
	metrics http.Handler
	stop    func()
}

func start(t *testing.T, source *source) *running {
	t.Helper()

	registry := prometheus.NewRegistry()
	manager := prommetrics.NewManager(registry, registry)
	source.polls = map[uuid.UUID][]time.Time{}
	r := &running{source: source, hub: events.New(), store: memstore.New(), metrics: manager.Handler()}

	scheduler, err := telemetry.NewScheduler(telemetry.SchedulerOptions{
		Sources: []telemetry.Source{source}, Store: r.store, Events: r.hub,
		Metrics: manager, Namespace: "ark", Log: logging.Noop(),
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		scheduler.Run(ctx)
	}()

	synctest.Wait()

	r.stop = func() {
		cancel()
		<-done
	}

	return r
}

func (r *running) changed() {
	r.hub.Publish(domain.Event{Kind: domain.EventBookmarkChanged, Change: &domain.Change{Action: domain.ActionUpdated}})
	synctest.Wait()
}

func TestPollsAtTheirIntervals(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		often, seldom := target(time.Minute), target(time.Hour)
		r := start(t, &source{targets: []telemetry.Target{often, seldom}, takes: time.Second, status: domain.StatusDegraded})

		time.Sleep(time.Hour)
		r.stop()

		assert.InDelta(t, 60, r.count(often.ID), 6)
		assert.InDelta(t, 1, r.count(seldom.ID), 1)

		for i, at := range r.polls[often.ID][1:] {
			assert.InDelta(t, time.Minute, at.Sub(r.polls[often.ID][i]), float64(7*time.Second))
		}

		response := httptest.NewRecorder()
		r.metrics.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody))
		assert.Contains(t, response.Body.String(), `ark_poll_total{source="bookmark",status="degraded"} `)
		assert.Contains(t, response.Body.String(), `ark_poll_duration_seconds_count{source="bookmark"} `)
	})
}

func TestChangesAreNoticedAtOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		first := target(time.Hour)
		r := start(t, &source{targets: []telemetry.Target{first}, status: domain.StatusOK})

		time.Sleep(time.Minute)
		require.Equal(t, 1, r.count(first.ID))

		added := target(time.Hour)
		r.set(first, added)
		r.changed()
		assert.Equal(t, 1, r.count(added.ID), "a new one is polled without a wait")
		assert.Equal(t, 1, r.count(first.ID), "the others are not")

		first.Version = "2"
		r.set(first, added)
		r.changed()
		assert.Equal(t, 2, r.count(first.ID), "so is one with other settings")

		r.set(added)
		r.changed()
		time.Sleep(3 * time.Hour)
		assert.Equal(t, 2, r.count(first.ID), "one that is gone is left alone")

		r.stop()
	})
}

func TestAChangeDuringAPollPollsAgain(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		only := target(time.Hour)
		r := start(t, &source{takes: 10 * time.Second, status: domain.StatusOK})

		r.set(only)
		r.changed()
		require.Equal(t, 1, r.count(only.ID))

		only.Version = "2"
		r.set(only)
		r.changed()
		require.Equal(t, 1, r.count(only.ID), "not twice at the same time")

		time.Sleep(11 * time.Second)
		assert.Equal(t, 2, r.count(only.ID))

		r.stop()
	})
}

func TestOnlySoManyAtATime(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		targets := make([]telemetry.Target, 50)
		for i := range targets {
			targets[i] = target(time.Minute)
		}

		r := start(t, &source{targets: targets, takes: 5 * time.Second, status: domain.StatusOK})
		time.Sleep(3 * time.Minute)
		r.stop()

		assert.Equal(t, 8, r.most)

		for _, target := range targets {
			assert.GreaterOrEqual(t, r.count(target.ID), 2, "none is forgotten")
		}
	})
}

func TestStopWaitsForPolls(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		r := start(t, &source{targets: []telemetry.Target{target(10 * time.Second)}, takes: time.Hour})
		time.Sleep(time.Minute)

		began := time.Now()

		r.stop()
		assert.Zero(t, r.running())
		assert.Zero(t, time.Since(began), "a poll in progress is told to stop")
		assert.Eventually(t, func() bool { return r.hub.Subscribers() == 0 }, time.Second, time.Millisecond)
	})
}

func (r *running) running() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.source.running
}

func TestADatabaseThatIsDownForgetsNothing(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		only := target(time.Minute)
		r := start(t, &source{targets: []telemetry.Target{only}, status: domain.StatusOK})
		time.Sleep(30 * time.Second)

		r.mu.Lock()
		r.targets, r.broken = nil, errors.New("connection refused")
		r.mu.Unlock()

		time.Sleep(10 * time.Minute)
		assert.InDelta(t, 10, r.count(only.ID), 2)
		r.stop()
	})
}

func TestOldMeasurementsAreRemovedEveryHour(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		r := start(t, &source{})
		id := uuid.New()

		record(t, r.store, id, 10, time.Now().Add(-domain.RollupRetention-2*time.Hour))
		record(t, r.store, id, 20, time.Now().Add(-domain.SnapshotRetention-time.Minute))
		record(t, r.store, id, 30, time.Now().Add(-domain.SnapshotRetention+3*time.Hour))
		record(t, r.store, id, 40, time.Now())

		time.Sleep(61 * time.Minute)

		snapshots, err := r.store.SnapshotsSince(t.Context(), domain.SourceBookmark, id, time.Time{})
		require.NoError(t, err)
		require.Len(t, snapshots, 2)
		assert.Equal(t, 30, *snapshots[0].LatencyMS)

		rollups, err := r.store.RollupsSince(t.Context(), domain.SourceBookmark, id, time.Time{})
		require.NoError(t, err)
		assert.Len(t, rollups, 6, "two metrics in each of three hours")

		r.stop()
	})
}
