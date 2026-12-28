package telemetry

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/metrics"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// maxPolls is how many polls run at the same time.
	maxPolls = 8
	// reloadInterval is for changes that no event tells of, such as one made in the database.
	reloadInterval = time.Minute
	pruneInterval  = time.Hour
	// startSpread keeps everything from being polled in the same moment after a start.
	startSpread = 10 * time.Second
	// jitterPart is the part of an interval by which each wait differs, for the same reason.
	jitterPart = 0.1

	labelSource = "source"
	labelStatus = "status"
)

// Target is one thing to poll.
type Target struct {
	ID uuid.UUID
	// Source is what kind of thing it is, for the metrics.
	Source   string
	Interval time.Duration
	// Version changes with the settings, which makes the next poll due at once.
	Version string
}

// Source has things to poll.
type Source interface {
	Targets(ctx context.Context) ([]Target, error)
	// Poll polls one target and stores the result.
	Poll(ctx context.Context, id uuid.UUID) (domain.Status, error)
}

// Subscriber gives the events, for the Scheduler to hear of changes.
type Subscriber interface {
	Subscribe(ctx context.Context) <-chan domain.Event
}

// SchedulerOptions is what a Scheduler needs.
type SchedulerOptions struct {
	Sources []Source
	Store   ports.TelemetryStore
	Events  Subscriber
	Metrics metrics.Manager
	// Namespace starts the names of the metrics.
	Namespace string
	Log       logging.Logger
}

// Scheduler polls everything there is to poll, again and again, and removes measurements that
// are too old.
type Scheduler struct {
	sources  []Source
	store    ports.TelemetryStore
	events   Subscriber
	log      logging.Logger
	total    metrics.Counter
	duration metrics.Histogram
	spread   time.Duration
	// beat is when the loop of Run last came around, in Unix nanoseconds.
	beat atomic.Int64
}

// Beating says whether Run does what it should: its loop comes around at least once per reload.
func (s *Scheduler) Beating() bool {
	return time.Since(time.Unix(0, s.beat.Load())) < 3*reloadInterval
}

// NewScheduler returns a Scheduler, which does nothing before Run.
func NewScheduler(opts SchedulerOptions) (*Scheduler, error) {
	total, err := opts.Metrics.RegisterCounter(metrics.CounterDefinition{Definition: metrics.Definition{
		Namespace:      opts.Namespace,
		Name:           "poll_total",
		Help:           "Polls by source and by how the source was doing.",
		VariableLabels: []string{labelSource, labelStatus},
	}})
	if err != nil {
		return nil, fmt.Errorf("register poll counter: %w", err)
	}

	duration, err := opts.Metrics.RegisterHistogram(metrics.HistogramDefinition{
		Definition: metrics.Definition{
			Namespace:      opts.Namespace,
			Name:           "poll_duration_seconds",
			Help:           "How long polls took, by source.",
			VariableLabels: []string{labelSource},
		},
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20},
	})
	if err != nil {
		return nil, fmt.Errorf("register poll histogram: %w", err)
	}

	return &Scheduler{
		sources:  opts.Sources,
		store:    opts.Store,
		events:   opts.Events,
		log:      opts.Log.With("component", "scheduler"),
		total:    total,
		duration: duration,
		spread:   startSpread,
	}, nil
}

type job struct {
	target  Target
	source  Source
	due     time.Time
	running bool
	// gone means the target went away while it was being polled.
	gone bool
}

// plan is what Run works on. Only its loop touches it.
type plan struct {
	jobs    map[uuid.UUID]*job
	running int
	loaded  bool
}

// Run polls until ctx ends, and returns when the last poll has.
func (s *Scheduler) Run(ctx context.Context) {
	var group sync.WaitGroup

	group.Go(func() { s.pruneRegularly(ctx) })
	defer group.Wait()

	changes := s.events.Subscribe(ctx)
	finished := make(chan *job)
	current := &plan{jobs: map[uuid.UUID]*job{}}

	reload := time.NewTicker(reloadInterval)
	defer reload.Stop()

	wake := time.NewTimer(0)
	defer wake.Stop()

	s.load(ctx, current)

	for {
		s.beat.Store(time.Now().UnixNano())
		s.start(ctx, current, finished)
		wake.Reset(current.wait())

		select {
		case <-ctx.Done():
			for ; current.running > 0; current.running-- {
				<-finished
			}

			return
		case event := <-changes:
			switch event.Kind {
			case domain.EventBookmarkChanged, domain.EventConnectorChanged, domain.EventPluginsChanged, domain.EventResync:
				s.load(ctx, current)
			case domain.EventBookmarkProbe, domain.EventConnectorSnapshot, domain.EventWidgetChanged,
				domain.EventEmbedChanged, domain.EventUpdateChanged, domain.EventAlertChanged:
			}
		case <-reload.C:
			s.load(ctx, current)
		case done := <-finished:
			current.finish(done)
		case <-wake.C:
		}
	}
}

// load reads what there is to poll. What is new, or was changed, is due at once, except at the
// start.
func (s *Scheduler) load(ctx context.Context, current *plan) {
	now := time.Now()
	found := map[uuid.UUID]struct{}{}

	for _, source := range s.sources {
		targets, err := source.Targets(ctx)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn(ctx, "cannot read what to poll", logging.Err(err))
			}

			// Rather go on with the old plan than take everything for deleted.
			return
		}

		for _, target := range targets {
			found[target.ID] = struct{}{}

			known, ok := current.jobs[target.ID]

			switch {
			case !ok:
				known = &job{source: source, due: now}
				if !current.loaded {
					known.due = now.Add(randomPart(min(s.spread, target.Interval)))
				}

				current.jobs[target.ID] = known
			case known.target.Version != target.Version:
				known.due = now
			}

			known.target, known.gone = target, false
		}
	}

	for id, known := range current.jobs {
		if _, ok := found[id]; ok {
			continue
		}

		if known.gone = true; !known.running {
			delete(current.jobs, id)
		}
	}

	current.loaded = true
}

// start starts what is due, the longest overdue first, as far as there is room.
func (s *Scheduler) start(ctx context.Context, current *plan, finished chan<- *job) {
	now := time.Now()

	for current.running < maxPolls && ctx.Err() == nil {
		next := current.next()
		if next == nil || next.due.After(now) {
			return
		}

		target := next.target
		next.running = true
		// Set before the poll, so that a change during it can make the next one due at once.
		next.due = now.Add(jittered(target.Interval))
		current.running++

		go func() {
			defer func() { finished <- next }()

			s.poll(ctx, next.source, target)
		}()
	}
}

// next is the job that is due first, of those that are not running.
func (p *plan) next() *job {
	var first *job

	for _, candidate := range p.jobs {
		if !candidate.running && (first == nil || candidate.due.Before(first.due)) {
			first = candidate
		}
	}

	return first
}

// wait is how long nothing has to be started.
func (p *plan) wait() time.Duration {
	next := p.next()
	if next == nil || p.running >= maxPolls {
		// Something else ends the wait: a change or a poll that is done.
		return reloadInterval
	}

	return max(time.Until(next.due), 0)
}

func (p *plan) finish(done *job) {
	p.running--
	done.running = false

	if done.gone {
		delete(p.jobs, done.target.ID)
	}
}

func (s *Scheduler) poll(ctx context.Context, source Source, target Target) {
	start := time.Now()

	status, err := source.Poll(ctx, target.ID)
	if err != nil {
		// Stopped, or deleted or changed in the meantime.
		if ctx.Err() != nil || errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrChanged) {
			return
		}

		status = domain.StatusError

		s.log.Error(ctx, "poll failed", "source", target.Source, "source_id", target.ID.String(), logging.Err(err))
	}

	err = errors.Join(
		s.total.Inc(metrics.Labels{labelSource: target.Source, labelStatus: string(status)}),
		s.duration.Observe(time.Since(start).Seconds(), metrics.Labels{labelSource: target.Source}),
	)
	if err != nil {
		s.log.Warn(ctx, "cannot count a poll", logging.Err(err))
	}
}

func (s *Scheduler) pruneRegularly(ctx context.Context) {
	ticker := time.NewTicker(pruneInterval)
	defer ticker.Stop()

	for {
		if err := s.Prune(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.log.Error(ctx, "cannot remove old measurements", logging.Err(err))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Prune removes the measurements that are too old at a time.
func (s *Scheduler) Prune(ctx context.Context, now time.Time) error {
	snapshots, rollups, err := s.store.PruneTelemetry(
		ctx, now.Add(-domain.SnapshotRetention), now.Add(-domain.RollupRetention))
	if err != nil {
		return fmt.Errorf("remove old measurements: %w", err)
	}

	if snapshots > 0 || rollups > 0 {
		s.log.Info(ctx, "removed old measurements", "snapshots", snapshots, "rollups", rollups)
	}

	return nil
}

// jittered is an interval, give or take a little.
func jittered(interval time.Duration) time.Duration {
	part := time.Duration(float64(interval) * jitterPart)

	return interval - part + randomPart(2*part)
}

func randomPart(limit time.Duration) time.Duration {
	if limit <= 0 {
		return 0
	}

	return rand.N(limit) //nolint:gosec // G404: when to poll is no secret.
}
