package alerts_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const (
	secretKey = "0123456789abcdef0123456789abcdef"
	botToken  = "bot-token-hunter2"
	window    = 20 * time.Second
	publicURL = "https://ark.example.com"
)

var start = time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)

// lab is a connector plugin whose payload is a list of signals.
type lab struct{ *memstore.Driver }

func (l lab) Manifest() domain.PluginManifest {
	manifest := memstore.BasicManifest("proxmox")
	manifest.Name = "Proxmox VE"
	manifest.Capabilities = append(manifest.Capabilities, domain.CapabilitySignals)

	return manifest
}

func (l lab) ExtractSignals(snapshot json.RawMessage, _ domain.Connector) []domain.Signal {
	var payload struct {
		Signals []domain.Signal
		Panic   bool
	}

	_ = json.Unmarshal(snapshot, &payload)

	if payload.Panic {
		panic("no such payload")
	}

	return payload.Signals
}

// pager is a channel plugin that keeps what it is told. It links chats, and listens.
type pager struct {
	id string

	mu       sync.Mutex
	messages []domain.AlertMessage
	secrets  []string
	fail     error
	heard    [][]domain.AlertChannelRuntime
	closed   bool
	number   int
	codes    []string
	// config is the one that was last sent with, and held keeps a message from being taken.
	config string
	held   chan struct{}
}

type pagerConfig struct {
	Note   string `json:"note,omitempty"`
	ChatID string `json:"chat_id,omitempty"`
	Chat   string `json:"chat,omitempty"`
}

func (p *pager) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: p.id, Name: p.id, Category: domain.PluginAlertChannel, Source: domain.PluginBuiltin,
		Capabilities: []domain.PluginCapability{domain.CapabilityAlertSend},
		ConfigSchema: []domain.PluginField{{Key: "note", Label: "Note", Type: domain.FieldString}},
		SecretSchema: []domain.PluginField{{Key: "bot_token", Label: "Token", Type: domain.FieldSecret, Required: true}},
	}
}

func (p *pager) ValidateConfig(raw json.RawMessage) error {
	return json.Unmarshal(raw, &pagerConfig{})
}

func (p *pager) ValidateSecret(raw json.RawMessage) error {
	var secret map[string]string
	if err := json.Unmarshal(raw, &secret); err != nil {
		return err
	}

	if secret["bot_token"] == "" {
		return domain.Invalid("a token is needed")
	}

	return nil
}

func (p *pager) Test(_ context.Context, _, secret json.RawMessage) (ports.TestResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return ports.TestResult{Message: "taken with " + string(secret)}, p.fail
}

func (p *pager) Send(_ context.Context, cfg, secret json.RawMessage, message domain.AlertMessage) (domain.AlertRefs, error) {
	p.mu.Lock()
	held := p.held
	p.mu.Unlock()

	if held != nil {
		<-held
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.config = string(cfg)

	if p.fail != nil {
		return nil, p.fail
	}

	p.number++
	p.messages = append(p.messages, message)
	p.secrets = append(p.secrets, string(secret))

	return domain.AlertRefs{"message_id": strconv.Itoa(p.number), "config": string(cfg)}, nil
}

func (p *pager) LinkFields() []string { return []string{"chat_id", "chat"} }

func (p *pager) Invite(_ context.Context, cfg, _ json.RawMessage, code string) (string, json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.codes = append(p.codes, code)

	return "https://chat.example.com/?start=" + code, cfg, nil
}

func (p *pager) with(cfg json.RawMessage, chat domain.AlertChat) (json.RawMessage, error) {
	var config pagerConfig
	if err := json.Unmarshal(cfg, &config); err != nil {
		return nil, err
	}

	config.ChatID, config.Chat = chat.ID, chat.Name

	return json.Marshal(config)
}

func (p *pager) Linked(cfg json.RawMessage, chat domain.AlertChat) (json.RawMessage, error) {
	return p.with(cfg, chat)
}

func (p *pager) Unlinked(cfg json.RawMessage) (json.RawMessage, error) {
	return p.with(cfg, domain.AlertChat{})
}

func (p *pager) LinkedTo(cfg json.RawMessage) (domain.AlertChat, bool) {
	var config pagerConfig

	_ = json.Unmarshal(cfg, &config)

	return domain.AlertChat{ID: config.ChatID, Name: config.Chat}, config.ChatID != ""
}

func (p *pager) Listen(_ context.Context, channels []domain.AlertChannelRuntime, _ ports.AlertDesk) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.heard = append(p.heard, channels)
}

func (p *pager) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.closed = true
}

func (p *pager) hold(until chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.held = until
}

func (p *pager) failWith(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.fail = err
}

// take returns the messages since the last time.
func (p *pager) take() []domain.AlertMessage {
	p.mu.Lock()
	defer p.mu.Unlock()

	messages := p.messages
	p.messages = nil

	return messages
}

type fakePinger struct {
	mu  sync.Mutex
	err error
}

func (p *fakePinger) Ping(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.err
}

type prober struct {
	mu    sync.Mutex
	asked []uuid.UUID
	// now is how many are asked at the same time, and most how many that ever were.
	now, most atomic.Int32
}

func (p *prober) Poll(_ context.Context, id uuid.UUID) (domain.Status, error) {
	now := p.now.Add(1)
	defer p.now.Add(-1)

	for most := p.most.Load(); now > most && !p.most.CompareAndSwap(most, now); most = p.most.Load() {
		continue
	}

	time.Sleep(time.Millisecond)

	p.mu.Lock()
	defer p.mu.Unlock()

	p.asked = append(p.asked, id)

	return domain.StatusOK, nil
}

func (p *prober) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.asked)
}

type fixture struct {
	*alerts.Service

	t      *testing.T
	store  ports.Store
	hub    *events.Hub
	pager  *pager
	other  *pager
	db     *fakePinger
	prober *prober
	// registry has the plugins, which can come and go.
	registry *ports.PluginRegistry
	vault    *vault.Vault

	mu  sync.Mutex
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	return newFixtureOn(t, memstore.New(), &pager{id: "pager"}, start)
}

// restart is what comes after the server was stopped.
func (f *fixture) restart() *fixture {
	f.t.Helper()
	f.Close()

	return newFixtureOn(f.t, f.store, f.pager, f.clock())
}

func newFixtureOn(t *testing.T, store ports.Store, mine *pager, now time.Time) *fixture {
	t.Helper()

	secrets, err := vault.New(secretKey)
	require.NoError(t, err)

	f := &fixture{
		t: t, store: store, hub: events.New(), pager: mine, other: &pager{id: "horn"},
		db: &fakePinger{}, prober: &prober{}, now: now, vault: secrets,
	}

	registry, err := ports.NewPluginRegistry(lab{memstore.NewDriver("proxmox")}, f.pager, f.other)
	require.NoError(t, err)

	f.registry = registry
	f.Service = alerts.New(alerts.Options{
		Store: f.store, Vault: secrets, Registry: registry, Events: f.hub, DB: f.db, Log: logging.Noop(), PublicURL: publicURL,
		Now: f.clock, ReprobeDelay: time.Millisecond, TickInterval: 5 * time.Millisecond,
	})
	f.Attach(map[domain.SourceKind]alerts.Prober{
		domain.SourceBookmark: f.prober, domain.SourceConnector: f.prober,
	}, func() bool { return true })
	t.Cleanup(f.Close)

	return f
}

func (f *fixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.now
}

func (f *fixture) wait(length time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.now = f.now.Add(length)
}

func (f *fixture) bookmark(title string) domain.Bookmark {
	f.t.Helper()

	bookmark, err := f.store.CreateBookmark(f.t.Context(), domain.Bookmark{
		ID: uuid.New(), Group: "Media", Title: title, URL: "https://" + title + ".example.com",
		Probe: domain.Probe{Type: domain.ProbeHTTP, IntervalSec: 60},
	})
	require.NoError(f.t, err)

	return bookmark
}

func (f *fixture) connector(name string) domain.Connector {
	f.t.Helper()

	connector, err := f.store.CreateConnector(f.t.Context(), domain.Connector{
		ID: uuid.New(), Kind: "proxmox", Name: name, Enabled: true, Config: json.RawMessage(`{}`), PollIntervalSec: 30,
	})
	require.NoError(f.t, err)

	return connector
}

// probe stores a snapshot of a bookmark, as the service for them does.
func (f *fixture) probe(bookmark domain.Bookmark, status domain.Status, payload string) {
	f.t.Helper()

	snapshot := domain.Snapshot{
		SourceKind: domain.SourceBookmark, SourceID: bookmark.ID, Status: status, Payload: json.RawMessage(payload), RecordedAt: f.clock(),
	}

	var done func()

	require.NoError(f.t, f.store.InTx(f.t.Context(), func(tx ports.Store) error {
		if _, err := tx.LockBookmark(f.t.Context(), bookmark.ID); err != nil {
			return err
		}

		_, err := telemetry.Record(f.t.Context(), tx, snapshot, nil, telemetry.Watch(f.Service, tx, domain.Observation{
			Reason: bookmarks.ResultOf(snapshot).Reason, Bookmark: &bookmark,
		}, &done))

		return err
	}))

	if done != nil {
		done()
	}
}

func (f *fixture) down(bookmark domain.Bookmark) {
	f.t.Helper()
	f.probe(bookmark, domain.StatusError, `{"reason":"connection refused"}`)
}

func (f *fixture) up(bookmark domain.Bookmark) {
	f.t.Helper()
	f.probe(bookmark, domain.StatusOK, `{}`)
}

// poll stores a snapshot of a connector, as the service for them does.
func (f *fixture) poll(connector domain.Connector, status domain.Status, signals ...domain.Signal) {
	f.t.Helper()

	payload, err := json.Marshal(map[string]any{"Signals": signals})
	require.NoError(f.t, err)
	f.pollRaw(connector, status, payload)
}

func (f *fixture) pollRaw(connector domain.Connector, status domain.Status, payload json.RawMessage) {
	f.t.Helper()

	reason := ""
	if status != domain.StatusOK {
		reason = "no answer in time"
	}

	var done func()

	ctx, at := f.t.Context(), f.clock()

	require.NoError(f.t, f.store.InTx(ctx, func(tx ports.Store) error {
		connector, err := tx.LockConnector(ctx, connector.ID)
		if err != nil {
			return err
		}

		if _, err := telemetry.Record(ctx, tx, domain.Snapshot{
			SourceKind: domain.SourceConnector, SourceID: connector.ID, Status: status, Payload: payload, RecordedAt: at,
		}, nil, telemetry.Watch(f.Service, tx, domain.Observation{Reason: reason, Connector: &connector}, &done)); err != nil {
			return err
		}

		return tx.SetConnectorStatus(ctx, connector.ID, status, reason, at)
	}))

	if done != nil {
		done()
	}
}

func state(key, entity string, is bool) domain.Signal {
	return domain.Signal{Key: key, Entity: entity, EntityLabel: entity, Label: key, Kind: domain.SignalState, Value: domain.SignalOf(is)}
}

func memory(entity string, value float64) domain.Signal {
	return domain.Signal{Key: "node.mem_pct", Entity: entity, EntityLabel: entity, Label: "Memory", Unit: "%", Kind: domain.SignalNumeric, Value: value}
}

func ending(at time.Time) domain.Signal {
	return domain.Signal{Key: "key_expiry", Entity: "laptop", EntityLabel: "laptop", Label: "Key expires", Kind: domain.SignalExpiry, Timestamp: &at}
}

func (f *fixture) channel(kind, name string) alerts.ChannelView {
	f.t.Helper()

	channel, err := f.CreateChannel(f.t.Context(), domain.Client{}, f.actor(), kind, alerts.ChannelInput{
		Name: name, Enabled: true, Secret: json.RawMessage(`{"bot_token":"` + botToken + `"}`),
	})
	require.NoError(f.t, err)
	require.NoError(f.t, f.link(channel.ID, "4711", "ada"))

	return channel
}

func (f *fixture) link(channel uuid.UUID, id, name string) error {
	f.t.Helper()

	if _, err := f.LinkChannel(f.t.Context(), channel); err != nil {
		return err
	}

	view, err := f.store.AlertChannel(f.t.Context(), channel)
	require.NoError(f.t, err)

	from := f.pager
	if view.Kind == f.other.id {
		from = f.other
	}

	return f.LinkChat(f.t.Context(), channel, from.codes[len(from.codes)-1], domain.AlertChat{ID: id, Name: name})
}

// actor is the only account.
func (f *fixture) actor() uuid.UUID {
	f.t.Helper()

	if user, err := f.store.UserByEmail(f.t.Context(), "ada@example.com"); err == nil {
		return user.ID
	}

	user, err := f.store.CreateUser(f.t.Context(), domain.User{
		ID: uuid.New(), Email: "ada@example.com", Role: domain.RoleAdmin, Security: domain.DefaultSecurity(),
	})
	require.NoError(f.t, err)

	return user.ID
}

func (f *fixture) rule(rule domain.AlertRule) alerts.RuleView {
	f.t.Helper()

	if rule.Name == "" {
		rule.Name = "A rule"
	}

	if rule.Scope == "" {
		rule.Scope = domain.ScopeAllKind
	}

	rule.Enabled = true

	saved, err := f.CreateRule(f.t.Context(), domain.Client{}, f.actor(), rule)
	require.NoError(f.t, err)

	return saved
}

func (f *fixture) downRule(severity domain.AlertSeverity) alerts.RuleView {
	f.t.Helper()

	return f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Severity: severity})
}

// sent sends what is due and returns it.
func (f *fixture) sent() []domain.AlertMessage {
	f.t.Helper()

	// What waits for something else to be sent takes another look.
	for range 4 {
		_, err := f.Dispatch(f.t.Context())
		require.NoError(f.t, err)
	}

	return f.pager.take()
}

// settle waits for the others that belong into the same message, and sends.
func (f *fixture) settle() []domain.AlertMessage {
	f.t.Helper()
	f.wait(window)

	return f.sent()
}

func (f *fixture) tick() {
	f.t.Helper()
	require.NoError(f.t, f.Tick(f.t.Context()))
}

func (f *fixture) firing() []domain.AlertIncident {
	f.t.Helper()

	incidents, err := f.Firing(f.t.Context())
	require.NoError(f.t, err)

	return incidents
}

func (f *fixture) phase(rule uuid.UUID, entity string) domain.AlertPhase {
	f.t.Helper()

	states, err := f.store.AlertStates(f.t.Context())
	require.NoError(f.t, err)

	at := slices.IndexFunc(states, func(state domain.AlertState) bool { return state.RuleID == rule && state.Entity == entity })
	if at < 0 {
		return ""
	}

	return states[at].Phase
}

// breakDown takes a bookmark down for long enough.
func (f *fixture) breakDown(marks ...domain.Bookmark) {
	f.t.Helper()

	for range 3 {
		for _, bookmark := range marks {
			f.down(bookmark)
		}

		f.wait(time.Minute)
	}
}

func titles(message domain.AlertMessage) []string {
	names := make([]string, len(message.Items))
	for i, item := range message.Items {
		names[i] = item.Title
	}

	slices.Sort(names)

	return names
}

func one(t *testing.T, messages []domain.AlertMessage) domain.AlertMessage {
	t.Helper()
	require.Len(t, messages, 1)

	return messages[0]
}

func pointer[T any](value T) *T { return &value }

var errRefused = errors.New("connection refused")

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	assert.Eventually(t, is, 5*time.Second, time.Millisecond, what)
}
