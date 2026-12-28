package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// connectorTimeout is under the server's own limit on a response.
	connectorTimeout = 20 * time.Second
	// storeTimeout is for what is stored after the system has answered.
	storeTimeout = 5 * time.Second

	maxPayloadSize = 1024 * 1024

	secretUnreadable = "the saved credentials cannot be read, enter them again"
	secretMissing    = "the credentials are missing, enter them"
)

// Options is what the connectors need.
type Options struct {
	Store    ports.Store
	Vault    ports.Vault
	Registry *ports.PluginRegistry
	Events   ports.EventPublisher
	// Watcher sees every snapshot, and Ark hears of the actions. There may be none.
	Watcher ports.SnapshotWatcher
	Ark     ports.ArkEventSink
	Log     logging.Logger
	// Now is time.Now unless set.
	Now func() time.Time
}

// Connectors looks after the systems The Ark reads from, and reads from them.
type Connectors struct {
	store    ports.Store
	vault    ports.Vault
	registry *ports.PluginRegistry
	events   ports.EventPublisher
	watcher  ports.SnapshotWatcher
	ark      ports.ArkEventSink
	log      logging.Logger
	now      func() time.Time
	// background has the actions, and the polls that follow them.
	background background
}

// NewConnectors returns the Connectors in a store.
func NewConnectors(opts Options) *Connectors {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	return &Connectors{
		store:    opts.Store,
		vault:    opts.Vault,
		registry: opts.Registry,
		events:   opts.Events,
		watcher:  opts.Watcher,
		ark:      opts.Ark,
		log:      opts.Log.With("component", "connectors"),
		now:      opts.Now,

		background: background{closed: make(chan struct{})},
	}
}

// ConnectorInput is a connector as an admin enters it.
type ConnectorInput struct {
	Name            string
	Enabled         bool
	Config          json.RawMessage
	PollIntervalSec int
	// Secret is the credentials. With every field empty, the saved ones stay.
	Secret json.RawMessage
}

func (in ConnectorInput) over(c domain.Connector) domain.Connector {
	c.Name, c.Enabled, c.Config, c.PollIntervalSec = in.Name, in.Enabled, in.Config, in.PollIntervalSec

	return c
}

// Kinds lists the kinds that can be connected.
func (s *Connectors) Kinds() []domain.ConnectorKind { return s.registry.ConnectorKinds() }

// List returns the connectors, the oldest first.
func (s *Connectors) List(ctx context.Context) ([]domain.Connector, error) {
	connectors, err := s.store.Connectors(ctx)
	if err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}

	return connectors, nil
}

// Get returns a connector and its latest snapshot, which is nil before the first poll.
func (s *Connectors) Get(ctx context.Context, id uuid.UUID) (domain.Connector, *domain.Snapshot, error) {
	connector, err := s.store.Connector(ctx, id)
	if err != nil {
		return domain.Connector{}, nil, fmt.Errorf("read connector: %w", err)
	}

	latest, err := s.store.LatestSnapshots(ctx, domain.SourceConnector, []uuid.UUID{id})
	if err != nil {
		return domain.Connector{}, nil, fmt.Errorf("read latest snapshot: %w", err)
	}

	if len(latest) == 0 {
		return connector, nil, nil
	}

	return connector, &latest[0], nil
}

// History returns a connector's metrics over time.
func (s *Connectors) History(
	ctx context.Context, id uuid.UUID, period domain.HistoryRange,
) (domain.History, error) {
	if _, err := s.store.Connector(ctx, id); err != nil {
		return domain.History{}, fmt.Errorf("read connector: %w", err)
	}

	return ReadHistory(ctx, s.store, domain.SourceConnector, id, period, s.now())
}

// Create stores a new connector.
func (s *Connectors) Create(
	ctx context.Context, client domain.Client, actor uuid.UUID, kind domain.ConnectorKind, in ConnectorInput,
) (domain.Connector, error) {
	connector, plugin, err := s.check(in.over(domain.Connector{ID: uuid.New(), Kind: kind}))
	if err != nil {
		return domain.Connector{}, err
	}

	secret, err := parseSecret(in.Secret)
	if err != nil {
		return domain.Connector{}, err
	}

	if secret == nil {
		// Asked all the same, as some systems need none.
		if err := invalid(plugin.ValidateSecret(noSecret)); err != nil {
			return domain.Connector{}, err
		}
	} else if err := s.seal(&connector, plugin, secret); err != nil {
		return domain.Connector{}, err
	}

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if connector, err = add(ctx, tx, connector); err != nil {
			return err
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditConnectorCreated), connector, secret != nil)
	})
	if err != nil {
		return domain.Connector{}, err
	}

	s.changed(domain.ActionCreated, connector.ID)

	return connector, nil
}

func add(ctx context.Context, tx ports.Store, connector domain.Connector) (domain.Connector, error) {
	if err := tx.LockConnectors(ctx); err != nil {
		return domain.Connector{}, fmt.Errorf("lock connectors: %w", err)
	}

	all, err := tx.Connectors(ctx)
	if err != nil {
		return domain.Connector{}, fmt.Errorf("list connectors: %w", err)
	}

	if len(all) >= domain.MaxConnectors {
		return domain.Connector{}, domain.Invalid("there can be at most %d connectors", domain.MaxConnectors)
	}

	saved, err := tx.CreateConnector(ctx, connector)
	if err != nil {
		return domain.Connector{}, fmt.Errorf("store connector: %w", err)
	}

	return saved, nil
}

// lock finds a connector for a change to it, and lets no other change to any of them happen
// until the transaction ends.
func lock(ctx context.Context, tx ports.Store, id uuid.UUID) (domain.Connector, error) {
	if err := tx.LockConnectors(ctx); err != nil {
		return domain.Connector{}, fmt.Errorf("lock connectors: %w", err)
	}

	connector, err := tx.LockConnector(ctx, id)
	if err != nil {
		return domain.Connector{}, fmt.Errorf("read connector: %w", err)
	}

	return connector, nil
}

// Update replaces a connector's settings. Saved credentials stay if none are sent, unless the
// connector now leads somewhere else: they are only for the system they were entered for.
func (s *Connectors) Update(
	ctx context.Context, client domain.Client, actor, id uuid.UUID, in ConnectorInput,
) (domain.Connector, error) {
	secret, err := parseSecret(in.Secret)
	if err != nil {
		return domain.Connector{}, err
	}

	var saved domain.Connector

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		before, err := lock(ctx, tx, id)
		if err != nil {
			return err
		}

		next, plugin, err := s.check(in.over(before))
		if err != nil {
			return err
		}

		switch {
		case secret != nil:
			if err := s.seal(&next, plugin, secret); err != nil {
				return err
			}
		case before.HasSecret() && moved(plugin, before.Config, next.Config):
			next.SealedSecret = ""

			if plugin.ValidateSecret(noSecret) != nil {
				return domain.Invalid("the connector now leads somewhere else, so enter its credentials again")
			}
		}

		if saved, err = tx.UpdateConnector(ctx, next); err != nil {
			return fmt.Errorf("store connector: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditConnectorUpdated), saved, secret != nil)
	})
	if err != nil {
		return domain.Connector{}, err
	}

	s.changed(domain.ActionUpdated, id)

	return saved, nil
}

// Delete removes a connector and everything that was read from it.
func (s *Connectors) Delete(ctx context.Context, client domain.Client, actor, id uuid.UUID) error {
	var forgotten func()

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		connector, err := lock(ctx, tx, id)
		if err != nil {
			return err
		}

		if s.watcher != nil {
			if forgotten, err = s.watcher.Forget(ctx, tx, domain.SourceConnector, id); err != nil {
				return fmt.Errorf("delete alerts: %w", err)
			}
		}

		if err := tx.DeleteConnector(ctx, id); err != nil {
			return fmt.Errorf("delete connector: %w", err)
		}

		if err := tx.DeleteTelemetry(ctx, domain.SourceConnector, id); err != nil {
			return fmt.Errorf("delete measurements: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditConnectorDeleted), connector, false)
	})
	if err != nil {
		return err
	}

	if forgotten != nil {
		forgotten()
	}

	s.changed(domain.ActionDeleted, id)

	return nil
}

// Merged is what Merge did.
type Merged struct {
	// Incomplete are the names of the connectors that need credentials.
	Incomplete []string
	// IDs has the ID that each connector has here by the one it has in the file.
	IDs map[uuid.UUID]uuid.UUID
}

// Merge stores connectors that come from a file, within a transaction. One that is here
// already, by its ID or else by its kind and name, is updated. The others here stay: deleting
// them would delete their credentials.
func (s *Connectors) Merge(ctx context.Context, tx ports.Store, connectors []domain.Connector) (Merged, error) {
	if err := tx.LockConnectors(ctx); err != nil {
		return Merged{}, fmt.Errorf("lock connectors: %w", err)
	}

	here, err := tx.Connectors(ctx)
	if err != nil {
		return Merged{}, fmt.Errorf("list connectors: %w", err)
	}

	var (
		merged = Merged{IDs: map[uuid.UUID]uuid.UUID{}}
		// claimed are the IDs in the file. What has one of them is not looked for by name.
		claimed = map[uuid.UUID]bool{}
		done    = map[uuid.UUID]bool{}
	)

	for _, connector := range connectors {
		claimed[connector.ID] = true
	}

	for _, connector := range connectors {
		next, plugin, err := s.check(connector)
		if err != nil {
			return Merged{}, domain.InvalidIn(fmt.Sprintf("connector %q", connector.Name), err)
		}

		known := match(here, next, claimed)
		if known != uuid.Nil {
			next.ID = known
		} else if next.ID == uuid.Nil {
			next.ID = uuid.New()
		}

		if done[next.ID] {
			return Merged{}, domain.Invalid("the file names the connector %q twice", next.Name)
		}

		done[next.ID], merged.IDs[connector.ID] = true, next.ID

		if known != uuid.Nil {
			next, err = s.mergeInto(ctx, tx, next, plugin)
		} else {
			next.SealedSecret = ""
			next, err = add(ctx, tx, next)
			here = append(here, next)
		}

		if err != nil {
			return Merged{}, err
		}

		if !next.HasSecret() && plugin.ValidateSecret(noSecret) != nil {
			merged.Incomplete = append(merged.Incomplete, next.Name)
		}
	}

	return merged, nil
}

// match finds the connector that one from a file stands for, or uuid.Nil.
func match(here []domain.Connector, wanted domain.Connector, claimed map[uuid.UUID]bool) uuid.UUID {
	for _, connector := range here {
		if connector.ID == wanted.ID {
			return connector.ID
		}
	}

	for _, connector := range here {
		if connector.Kind == wanted.Kind && connector.Name == wanted.Name && !claimed[connector.ID] {
			return connector.ID
		}
	}

	return uuid.Nil
}

func (s *Connectors) mergeInto(
	ctx context.Context, tx ports.Store, next domain.Connector, plugin ports.ConnectorPlugin,
) (domain.Connector, error) {
	before, err := lock(ctx, tx, next.ID)
	if err != nil {
		return domain.Connector{}, err
	}

	if before.Kind != next.Kind {
		return domain.Connector{}, domain.Invalid("the connector %q is of another kind here", next.Name)
	}

	next.SealedSecret = before.SealedSecret
	if moved(plugin, before.Config, next.Config) {
		next.SealedSecret = ""
	}

	saved, err := tx.UpdateConnector(ctx, next)
	if err != nil {
		return domain.Connector{}, fmt.Errorf("store connector: %w", err)
	}

	return saved, nil
}

// Imported says that Merge was committed.
func (s *Connectors) Imported() { s.changed(domain.ActionImported, uuid.Nil) }

// check returns the connector ready to be stored, and its plugin.
func (s *Connectors) check(connector domain.Connector) (domain.Connector, ports.ConnectorPlugin, error) {
	connector, err := connector.Normalize()
	if err != nil {
		return domain.Connector{}, nil, err
	}

	plugin, ok := s.registry.Connector(connector.Kind)
	if !ok {
		return domain.Connector{}, nil, domain.Invalid("this version cannot connect to %s yet", connector.Kind)
	}

	var config map[string]any
	if err := json.Unmarshal(connector.Config, &config); err != nil {
		return domain.Connector{}, nil, domain.Invalid("the connector's config must be an object")
	}

	if err := RefuseCredentials(config); err != nil {
		return domain.Connector{}, nil, err
	}

	if err := invalid(plugin.ValidateConfig(connector.Config)); err != nil {
		return domain.Connector{}, nil, err
	}

	return connector, plugin, nil
}

func (s *Connectors) seal(connector *domain.Connector, plugin ports.ConnectorPlugin, secret json.RawMessage) error {
	if err := invalid(plugin.ValidateSecret(secret)); err != nil {
		return err
	}

	sealed, err := s.vault.Seal(string(secret), secretContext(connector.ID))
	if err != nil {
		return fmt.Errorf("encrypt credentials: %w", err)
	}

	connector.SealedSecret = sealed

	return nil
}

func (s *Connectors) open(connector domain.Connector) (json.RawMessage, error) {
	if !connector.HasSecret() {
		return noSecret, nil
	}

	secret, err := s.vault.Open(connector.SealedSecret, secretContext(connector.ID))
	if err != nil {
		return nil, fmt.Errorf("%w: %s", domain.ErrConnectorFailed, secretUnreadable)
	}

	return json.RawMessage(secret), nil
}

// moved says whether a config leads somewhere else than another one.
func moved(plugin ports.ConnectorPlugin, before, after json.RawMessage) bool {
	if endpoint, ok := plugin.(ports.ConnectorEndpoint); ok {
		return endpoint.Endpoint(before) != endpoint.Endpoint(after)
	}

	// The database writes JSON in its own way.
	was, wasErr := domain.CleanObject(before)
	is, isErr := domain.CleanObject(after)

	return wasErr != nil || isErr != nil || string(was) != string(is)
}

// invalid makes what a plugin says about its input an error for the person who sent it.
func invalid(err error) error {
	var known *domain.InvalidError
	if err == nil || errors.As(err, &known) {
		return err
	}

	return domain.Invalid("%s", domain.CleanReason(err.Error()))
}

func (s *Connectors) changed(action domain.ChangeAction, id uuid.UUID) {
	s.events.Publish(domain.Event{Kind: domain.EventConnectorChanged, Change: &domain.Change{Action: action, ID: id}})
}

func audit(
	ctx context.Context, tx ports.AuditStore, entry domain.AuditEntry, connector domain.Connector, newSecret bool,
) error {
	err := tx.AddAudit(ctx, entry.On(domain.TargetConnector, connector.ID.String()).With(map[string]any{
		"kind":           string(connector.Kind),
		"name":           connector.Name,
		"enabled":        connector.Enabled,
		"has_secret":     connector.HasSecret(),
		"secret_changed": newSecret,
	}))
	if err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}

	return nil
}

// Test tries a connector's saved settings. An error that wraps domain.ErrConnectorFailed says
// what the system answered.
func (s *Connectors) Test(ctx context.Context, id uuid.UUID) (ports.TestResult, error) {
	connector, err := s.store.Connector(ctx, id)
	if err != nil {
		return ports.TestResult{}, fmt.Errorf("read connector: %w", err)
	}

	return call(ctx, s, connector, func(
		ctx context.Context, plugin ports.ConnectorPlugin, cfg, secret json.RawMessage,
	) (ports.TestResult, error) {
		result, err := plugin.Test(ctx, cfg, secret)
		result.Message = domain.CleanReason(HideSecret(result.Message, secret))

		return result, err
	})
}

// PollNow reads from a connector, whether or not it is enabled, and stores what it says. A
// system that does not answer is a result too.
func (s *Connectors) PollNow(ctx context.Context, id uuid.UUID) (domain.Connector, domain.Snapshot, error) {
	// Someone who leaves the page does not make the system one that did not answer.
	return s.poll(context.WithoutCancel(ctx), id)
}

// pollable says why connectors of a kind cannot be read from, if they cannot.
func (s *Connectors) pollable(kind domain.ConnectorKind) error {
	if _, ok := s.registry.Connector(kind); !ok {
		return fmt.Errorf("find the plugin %s: %w", kind, domain.ErrNotFound)
	}

	if _, ok := ports.Capable[ports.ConnectorPlugin](s.registry, string(kind), domain.CapabilityPoll); !ok {
		return domain.Invalid("connectors of the kind %s are not read from", kind)
	}

	return nil
}

func (s *Connectors) poll(ctx context.Context, id uuid.UUID) (domain.Connector, domain.Snapshot, error) {
	connector, err := s.store.Connector(ctx, id)
	if err != nil {
		return domain.Connector{}, domain.Snapshot{}, fmt.Errorf("read connector: %w", err)
	}

	if err := s.pollable(connector.Kind); err != nil {
		return domain.Connector{}, domain.Snapshot{}, err
	}

	result, err := call(ctx, s, connector, func(
		ctx context.Context, plugin ports.ConnectorPlugin, cfg, secret json.RawMessage,
	) (ports.PollResult, error) {
		result, err := plugin.Poll(ctx, cfg, secret)
		result.Reason = domain.CleanReason(HideSecret(result.Reason, secret))

		return result, err
	})

	// That its plugin is gone says nothing about the system either, and what is known of it stays.
	if err := s.pollable(connector.Kind); err != nil {
		return domain.Connector{}, domain.Snapshot{}, err
	}

	// The server is stopping, which says nothing about the system.
	if ctx.Err() != nil {
		return domain.Connector{}, domain.Snapshot{}, fmt.Errorf("poll connector: %w", ctx.Err())
	}

	if err == nil {
		result, err = checkResult(result)
	}

	if err != nil {
		result = ports.PollResult{Status: domain.StatusError, Reason: reasonOf(err)}
	}

	return s.record(ctx, connector, result)
}

// record stores a result, unless the connector now leads somewhere else than what was polled,
// or with other credentials.
func (s *Connectors) record(
	ctx context.Context, polled domain.Connector, result ports.PollResult,
) (connector domain.Connector, snapshot domain.Snapshot, err error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()

	at := s.now().UTC()

	var watched func()

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if connector, err = tx.LockConnector(ctx, polled.ID); err != nil {
			return fmt.Errorf("read connector: %w", err)
		}

		if connector.SealedSecret != polled.SealedSecret || !bytes.Equal(connector.Config, polled.Config) {
			return fmt.Errorf("store poll: %w", domain.ErrChanged)
		}

		snapshot, err = Record(ctx, tx, domain.Snapshot{
			SourceKind: domain.SourceConnector,
			SourceID:   polled.ID,
			Status:     result.Status,
			LatencyMS:  result.LatencyMS,
			Payload:    result.Payload,
			RecordedAt: at,
		}, result.Samples, Watch(s.watcher, tx, domain.Observation{Reason: result.Reason, Connector: &connector}, &watched))
		if err != nil {
			return err
		}

		if err := tx.SetConnectorStatus(ctx, polled.ID, result.Status, result.Reason, at); err != nil {
			return fmt.Errorf("store status: %w", err)
		}

		return nil
	})
	if err != nil {
		return domain.Connector{}, domain.Snapshot{}, err
	}

	if watched != nil {
		watched()
	}

	connector.LastStatus, connector.LastError, connector.LastPolledAt = result.Status, result.Reason, &at
	s.events.Publish(domain.Event{Kind: domain.EventConnectorSnapshot, Snapshot: &snapshot, Reason: result.Reason})

	return connector, snapshot, nil
}

func checkResult(result ports.PollResult) (ports.PollResult, error) {
	switch result.Status {
	case domain.StatusOK, domain.StatusDegraded, domain.StatusError:
	default:
		result.Status = domain.StatusOK
	}

	if result.Status == domain.StatusOK {
		result.Reason = ""
	}

	if len(result.Payload) == 0 {
		result.Payload = json.RawMessage("{}")
	}

	if len(result.Payload) > maxPayloadSize {
		return ports.PollResult{}, fmt.Errorf("%w: it answered with too much", domain.ErrConnectorFailed)
	}

	payload, err := domain.CleanObject(result.Payload)
	if err != nil {
		return ports.PollResult{}, fmt.Errorf("%w: it answered with something unexpected", domain.ErrConnectorFailed)
	}

	result.Payload = payload

	return result, nil
}

// reasonOf is the part of the error that is for the admin, who sees which connector it is.
func reasonOf(err error) string {
	return domain.CleanReason(strings.TrimPrefix(err.Error(), domain.ErrConnectorFailed.Error()+": "))
}

// call opens the credentials for one call to the plugin. Every error of it wraps
// domain.ErrConnectorFailed and has no credentials in it.
func call[T any](
	ctx context.Context, s *Connectors, connector domain.Connector,
	method func(ctx context.Context, plugin ports.ConnectorPlugin, cfg, secret json.RawMessage) (T, error),
) (result T, err error) {
	plugin, ok := s.registry.Connector(connector.Kind)
	if !ok {
		return result, fmt.Errorf("%w: this version cannot connect to %s", domain.ErrConnectorFailed, connector.Kind)
	}

	secret, err := s.open(connector)
	if err != nil {
		return result, err
	}

	// What another machine sends must not take the whole server down.
	defer func() {
		if cause := recover(); cause != nil {
			s.log.Error(ctx, "connector panicked", "kind", string(connector.Kind), "connector_id", connector.ID.String(),
				"panic", HideSecret(fmt.Sprint(cause), secret), "stack", string(debug.Stack()))

			err = fmt.Errorf("%w: it answered with something unexpected", domain.ErrConnectorFailed)
		}
	}()

	if !connector.HasSecret() {
		var needed *domain.InvalidError

		// Any other error says nothing about the credentials.
		if err := plugin.ValidateSecret(noSecret); errors.As(err, &needed) {
			return result, fmt.Errorf("%w: %s", domain.ErrConnectorFailed, secretMissing)
		} else if err != nil {
			return result, fmt.Errorf("%w: %s", domain.ErrConnectorFailed, domain.CleanReason(err.Error()))
		}
	}

	ctx, cancel := context.WithTimeout(ctx, connectorTimeout)
	defer cancel()

	result, err = method(ctx, plugin, connector.Config, secret)
	if err == nil {
		return result, nil
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return result, fmt.Errorf("%w: no answer in time", domain.ErrConnectorFailed)
	}

	return result, fmt.Errorf("%w: %s", domain.ErrConnectorFailed, domain.CleanReason(HideSecret(err.Error(), secret)))
}

// Targets lists the connectors to poll.
func (s *Connectors) Targets(ctx context.Context) ([]Target, error) {
	connectors, err := s.List(ctx)
	if err != nil {
		return nil, err
	}

	var targets []Target

	for _, connector := range connectors {
		if !connector.Enabled || s.pollable(connector.Kind) != nil {
			continue
		}

		targets = append(targets, Target{
			ID:       connector.ID,
			Source:   string(connector.Kind),
			Interval: time.Duration(connector.PollIntervalSec) * time.Second,
			Version:  connector.UpdatedAt.String(),
		})
	}

	return targets, nil
}

// Poll reads from one connector for the Scheduler.
func (s *Connectors) Poll(ctx context.Context, id uuid.UUID) (domain.Status, error) {
	_, snapshot, err := s.poll(ctx, id)

	return snapshot.Status, err
}
