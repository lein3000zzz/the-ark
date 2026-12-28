// Package alerts tells people when something is not as it should be, and when it is again. What is
// measured is looked at in the transaction that stores it, and what is to be sent is stored in the same
// one, so that neither a restart nor a busy moment loses anything.
package alerts

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// GroupWindow is how long an alert waits for others that belong into the same message.
	GroupWindow = 20 * time.Second
	// ReprobeDelay is how soon something is looked at again after it was bad for the first time.
	ReprobeDelay = 10 * time.Second
	// TickInterval is how often to look for what no snapshot tells of, such as that there is none.
	TickInterval = 30 * time.Second

	// maxProbes is how many sources are looked at again at the same time, apart from the usual polls.
	maxProbes = 4

	storeTimeout = 10 * time.Second
	alertsPath   = "/alerts"
)

var (
	_ ports.SnapshotWatcher = (*Service)(nil)
	_ ports.ArkEventSink    = (*Service)(nil)
	_ ports.AlertDesk       = (*Service)(nil)
)

// Prober looks at one source and stores the result, which brings it back here.
type Prober interface {
	Poll(ctx context.Context, id uuid.UUID) (domain.Status, error)
}

// Options is what the service needs.
type Options struct {
	Store    ports.Store
	Vault    ports.Vault
	Registry *ports.PluginRegistry
	Events   ports.EventPublisher
	DB       ports.DBPinger
	Log      logging.Logger
	// PublicURL is the origin that people open.
	PublicURL string

	// What follows has a default.
	Now          func() time.Time
	GroupWindow  time.Duration
	ReprobeDelay time.Duration
	TickInterval time.Duration
}

// Service looks after the rules, the channels, and what goes out.
type Service struct {
	store     ports.Store
	vault     ports.Vault
	registry  *ports.PluginRegistry
	events    ports.EventPublisher
	db        ports.DBPinger
	log       logging.Logger
	publicURL string
	client    *http.Client

	now          func() time.Time
	groupWindow  time.Duration
	reprobeDelay time.Duration
	tickInterval time.Duration
	started      time.Time

	// probers and beating are set by Attach, before anything runs.
	probers map[domain.SourceKind]Prober
	beating func() bool

	life life
	// wake has the outbox looked at, and pulse the settings of the heartbeat.
	wake  chan struct{}
	pulse chan struct{}

	// sending is held while it is decided what goes out, and busy has the channels that something is on
	// its way to.
	sending sync.Mutex
	busy    map[uuid.UUID]bool

	// listening is held while the channels are told what to listen to.
	listening sync.Mutex
	running   bool

	probing sync.Mutex
	// probes are the sources that are about to be looked at again.
	probes map[uuid.UUID]struct{}
	// turns keeps an outage of everything from being looked at all at once.
	turns chan struct{}

	noting sync.Mutex
	// troubles are why channels cannot listen. Whoever listens says so again after a restart.
	troubles map[uuid.UUID]string
}

// New returns a Service. Snapshots are looked at from then on, and the rest happens while Run runs.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	pick := func(length, usual time.Duration) time.Duration {
		if length == 0 {
			return usual
		}

		return length
	}

	return &Service{
		store:     opts.Store,
		vault:     opts.Vault,
		registry:  opts.Registry,
		events:    opts.Events,
		db:        opts.DB,
		log:       opts.Log.With("component", "alerts"),
		publicURL: opts.PublicURL,
		client:    newPingClient(),

		now:          opts.Now,
		groupWindow:  pick(opts.GroupWindow, GroupWindow),
		reprobeDelay: pick(opts.ReprobeDelay, ReprobeDelay),
		tickInterval: pick(opts.TickInterval, TickInterval),
		started:      opts.Now(),

		probers: map[domain.SourceKind]Prober{},
		beating: func() bool { return true },
		life:    life{closed: make(chan struct{})},
		wake:    make(chan struct{}, 1),
		pulse:   make(chan struct{}, 1),
		probes:  map[uuid.UUID]struct{}{},
		turns:   make(chan struct{}, maxProbes),
		busy:    map[uuid.UUID]bool{},

		troubles: map[uuid.UUID]string{},
	}
}

// Attach says who looks at the sources, and how to tell whether anyone does. It has to be called before
// anything is measured.
func (s *Service) Attach(probers map[domain.SourceKind]Prober, beating func() bool) {
	s.probers, s.beating = maps.Clone(probers), beating
}

// Run listens to the channels, looks at the time, sends what there is to send, and says that The Ark is
// alive, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.listening.Lock()
	s.running = true
	s.listening.Unlock()

	s.listen(ctx)

	var group sync.WaitGroup

	group.Go(func() { s.tickRegularly(ctx) })
	group.Go(func() { s.sendRegularly(ctx) })
	group.Go(func() { s.pingRegularly(ctx) })
	group.Wait()

	s.stopListening()
}

// Close cuts off what goes on in the background, and waits for it. It needs the database.
func (s *Service) Close() { s.life.stop() }

// life is work that nobody waits for, until the server ends.
type life struct {
	mu     sync.Mutex
	group  sync.WaitGroup
	closed chan struct{}
	done   bool
}

// begin runs something with a context that ends with the server. After that, it does nothing.
func (l *life) begin(ctx context.Context, work func(ctx context.Context)) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.done {
		return
	}

	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))

	l.group.Go(func() {
		defer cancel()

		work(ctx)
	})

	go func() {
		select {
		case <-l.closed:
			cancel()
		case <-ctx.Done():
		}
	}()
}

func (l *life) stop() {
	l.mu.Lock()

	if !l.done {
		l.done = true
		close(l.closed)
	}

	l.mu.Unlock()
	l.group.Wait()
}

func poke(channel chan struct{}) {
	select {
	case channel <- struct{}{}:
	default:
	}
}

// changed tells the open pages to load the alerts again.
func (s *Service) changed() { s.events.Publish(domain.Event{Kind: domain.EventAlertChanged}) }

// locked runs fn in a transaction in which nobody else changes anything about alerts.
func (s *Service) locked(ctx context.Context, fn func(tx ports.Store) error) error {
	return s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockAlerts(ctx); err != nil {
			return fmt.Errorf("lock alerts: %w", err)
		}

		return fn(tx)
	})
}

func addAudit(ctx context.Context, tx ports.AuditStore, entry domain.AuditEntry) error {
	if err := tx.AddAudit(ctx, entry); err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}

	return nil
}

// pageURL leads to the alerts.
func (s *Service) pageURL() string {
	if s.publicURL == "" {
		return ""
	}

	return s.publicURL + alertsPath
}
