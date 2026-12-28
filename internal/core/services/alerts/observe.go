package alerts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

// goneAfter is how long something that fires may be missing from what its source says, while that does
// answer, before it counts as gone.
const goneAfter = 15 * time.Minute

// pass is one look at things, within one transaction that holds the lock.
type pass struct {
	tx       ports.Store
	at       time.Time
	window   time.Duration
	channels []domain.AlertChannel
	mutes    []domain.AlertMute

	// What comes of it.
	put        []domain.AlertState
	drop       []domain.AlertState
	deliveries []domain.AlertDelivery
	changed    bool
	// suspects says that something is bad for the first time.
	suspects bool
}

func (s *Service) newPass(ctx context.Context, tx ports.Store, at time.Time) (*pass, error) {
	channels, err := tx.AlertChannels(ctx)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}

	mutes, err := tx.AlertMutes(ctx, at)
	if err != nil {
		return nil, fmt.Errorf("list mutes: %w", err)
	}

	return &pass{tx: tx, at: at, window: s.groupWindow, channels: channels, mutes: mutes}, nil
}

// store writes what came of the pass.
func (p *pass) store(ctx context.Context) error {
	if err := p.tx.DeleteAlertStates(ctx, p.drop); err != nil {
		return fmt.Errorf("delete alert states: %w", err)
	}

	if err := p.tx.PutAlertStates(ctx, p.put); err != nil {
		return fmt.Errorf("store alert states: %w", err)
	}

	if err := p.tx.AddAlertDeliveries(ctx, p.deliveries); err != nil {
		return fmt.Errorf("store alert deliveries: %w", err)
	}

	return nil
}

// after says what to do once the pass is committed.
func (s *Service) after(ctx context.Context, p *pass, about source) func() {
	return func() {
		if len(p.deliveries) > 0 {
			poke(s.wake)
		}

		if p.changed {
			s.changed()
		}

		if p.suspects {
			s.probeAgain(ctx, about.kind, about.id, s.reprobeDelay)
		}
	}
}

func sourceOf(registry *ports.PluginRegistry, seen domain.Observation) source {
	switch {
	case seen.Connector != nil:
		return connectorSource(registry, *seen.Connector)
	case seen.Bookmark != nil:
		return bookmarkSource(*seen.Bookmark)
	default:
		return source{kind: seen.Snapshot.SourceKind, id: seen.Snapshot.SourceID}
	}
}

func connectorSource(registry *ports.PluginRegistry, connector domain.Connector) source {
	place := string(connector.Kind)
	if manifest, ok := registry.Manifest(place); ok {
		place = manifest.Name
	}

	from := source{
		kind: domain.SourceConnector, id: connector.ID, name: connector.Name, connector: connector.Kind, place: place,
		interval: time.Duration(connector.PollIntervalSec) * time.Second, watched: connector.Enabled,
		down: connector.LastStatus == domain.StatusError, changedAt: connector.UpdatedAt,
	}

	if _, ok := registry.Connector(connector.Kind); !ok {
		from.watched = false
	}

	if connector.LastPolledAt != nil {
		from.heardAt = *connector.LastPolledAt
	}

	return from
}

func bookmarkSource(bookmark domain.Bookmark) source {
	return source{
		kind: domain.SourceBookmark, id: bookmark.ID, name: bookmark.Title, place: bookmark.Group,
		interval: time.Duration(bookmark.Probe.IntervalSec) * time.Second, watched: bookmark.Probe.Type != domain.ProbeNone,
		changedAt: bookmark.UpdatedAt,
	}
}

func rulesAbout(ctx context.Context, tx ports.Store, from source) ([]domain.AlertRule, error) {
	rules, err := tx.AlertRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list rules: %w", err)
	}

	return slices.DeleteFunc(rules, func(rule domain.AlertRule) bool { return !rule.Enabled || !from.about(rule) }), nil
}

// Observe looks at a snapshot with every rule that is about its source.
func (s *Service) Observe(ctx context.Context, tx ports.Store, seen domain.Observation) (func(), error) {
	from := sourceOf(s.registry, seen)

	// Most snapshots are of no interest, and need not wait for the others.
	rules, err := rulesAbout(ctx, tx, from)
	if err != nil || len(rules) == 0 {
		return nil, err
	}

	if err := tx.LockAlerts(ctx); err != nil {
		return nil, fmt.Errorf("lock alerts: %w", err)
	}

	if rules, err = rulesAbout(ctx, tx, from); err != nil || len(rules) == 0 {
		return nil, err
	}

	at := seen.Snapshot.RecordedAt

	p, err := s.newPass(ctx, tx, at)
	if err != nil {
		return nil, err
	}

	known, err := tx.AlertStatesOf(ctx, from.kind, from.id)
	if err != nil {
		return nil, fmt.Errorf("list alert states: %w", err)
	}

	signals, complete := s.signalsOf(ctx, seen)

	for _, rule := range rules {
		mine := map[string]domain.AlertState{}

		for _, state := range known {
			if state.RuleID == rule.ID {
				mine[state.Entity] = state
			}
		}

		if err := s.look(ctx, p, rule, from, seen, signals, complete, mine); err != nil {
			return nil, err
		}
	}

	if err := p.store(ctx); err != nil {
		return nil, err
	}

	return s.after(ctx, p, from), nil
}

// look looks at a snapshot with one rule. known has the states of the rule about this source. Unless the
// signals are complete, nothing follows from one that is not among them.
func (s *Service) look(
	ctx context.Context, p *pass, rule domain.AlertRule, from source, seen domain.Observation,
	signals []domain.Signal, complete bool, known map[string]domain.AlertState,
) error {
	recovered := false

	for _, one := range readings(rule, seen.Snapshot, seen.Reason, signals) {
		state, ok := known[one.entity]
		if !ok {
			state = newState(rule, from, one.entity)
		}

		delete(known, one.entity)

		over, err := s.apply(ctx, p, rule, from, state, one)
		if err != nil {
			return err
		}

		recovered = recovered || over
	}

	if rule.SignalKey != "" && complete {
		if err := s.missing(ctx, p, rule, from, seen.Snapshot.Status, known); err != nil {
			return err
		}
	}

	if recovered && rule.MuteUntilRecovered {
		return endRuleMute(ctx, p, rule)
	}

	return nil
}

func newState(rule domain.AlertRule, from source, entity string) domain.AlertState {
	return domain.AlertState{
		RuleID: rule.ID, SourceKind: from.kind, SourceID: from.id, Entity: entity, Phase: domain.PhaseOK,
	}
}

// apply takes one state on by a reading, and does what that leads to. It says whether something that was
// bad is over.
func (s *Service) apply(
	ctx context.Context, p *pass, rule domain.AlertRule, from source, state domain.AlertState, seen reading,
) (over bool, err error) {
	next, result := step(rule, state, seen, p.at)

	switch result {
	case nothing:
	case began:
		p.suspects = true
	case fired:
		if next, err = s.fire(ctx, p, rule, from, next, seen); err != nil {
			return false, err
		}
	case reminded:
		if next, err = s.remind(ctx, p, rule, from, next, describe(rule, from, seen, false)); err != nil {
			return false, err
		}
	case resolved:
		if next, err = s.resolve(ctx, p, rule, from, state, next, describe(rule, from, seen, true).title); err != nil {
			return false, err
		}
	}

	p.put = append(p.put, next)

	return state.Phase != domain.PhaseOK && next.Phase == domain.PhaseOK, nil
}

func (p *pass) muted(rule domain.AlertRule, state domain.AlertState) bool {
	return rule.Muted(p.at) || state.Muted(p.at) ||
		slices.ContainsFunc(p.mutes, func(mute domain.AlertMute) bool { return mute.Covers(state.SourceKind, state.SourceID, p.at) })
}

func (s *Service) fire(
	ctx context.Context, p *pass, rule domain.AlertRule, from source, state domain.AlertState, seen reading,
) (domain.AlertState, error) {
	said := describe(rule, from, seen, false)

	incident := domain.AlertIncident{
		ID: uuid.New(), RuleID: rule.ID, RuleName: rule.Name, Severity: rule.Severity,
		SourceKind: from.kind, SourceID: from.id, SourceName: from.name, Entity: seen.entity, EntityLabel: seen.label,
		Status: domain.IncidentFiring, Summary: said.title, Detail: said.detail, StartedAt: p.at,
	}

	switch {
	case !seen.since.IsZero():
		incident.StartedAt = seen.since
	case state.FirstBadAt != nil:
		incident.StartedAt = *state.FirstBadAt
	}

	if err := p.tx.CreateAlertIncident(ctx, incident); err != nil {
		return state, fmt.Errorf("store incident: %w", err)
	}

	p.changed = true
	state.IncidentID, state.LastNotifiedAt = incident.ID, nil

	if !p.muted(rule, state) && s.tell(p, rule, domain.AlertFire, itemOf(incident, from.where(seen.entity))) {
		state.LastNotifiedAt = &p.at
	}

	return state, nil
}

// remind says that an end has come closer. If nobody can be told now, as it is muted, that is owed: the
// first tick after the mute tells it.
func (s *Service) remind(
	ctx context.Context, p *pass, rule domain.AlertRule, from source, state domain.AlertState, said texts,
) (domain.AlertState, error) {
	state.LastNotifiedAt = nil

	incident, err := p.tx.AlertIncident(ctx, state.IncidentID)
	if errors.Is(err, domain.ErrNotFound) {
		return state, nil
	}

	if err != nil {
		return state, fmt.Errorf("read incident: %w", err)
	}

	incident.Summary, incident.Detail = said.title, said.detail

	if err := p.tx.UpdateAlertIncident(ctx, incident); err != nil {
		return state, fmt.Errorf("store incident: %w", err)
	}

	p.changed = true

	if !p.muted(rule, state) && s.tell(p, rule, domain.AlertRenotify, itemOf(incident, from.where(state.Entity))) {
		state.LastNotifiedAt = &p.at
	}

	return state, nil
}

// resolve ends the incident of a state. It is told to the channels that were told that it began,
// whichever the rule has by now, and to no others.
func (s *Service) resolve(
	ctx context.Context, p *pass, rule domain.AlertRule, from source, before, next domain.AlertState, title string,
) (domain.AlertState, error) {
	next.IncidentID, next.LastNotifiedAt = uuid.Nil, nil

	incident, err := p.end(ctx, before)
	if err != nil || incident.ID == uuid.Nil || p.muted(rule, before) {
		return next, err
	}

	deliveries, err := p.tx.AlertDeliveriesOf(ctx, incident.ID)
	if err != nil {
		return next, fmt.Errorf("list deliveries: %w", err)
	}

	item := itemOf(incident, from.where(before.Entity))
	item.Title, item.Detail = title, ""

	p.tell(domain.AlertResolve, item, func(channel domain.AlertChannel) bool {
		return channel.Enabled && slices.ContainsFunc(deliveries, func(delivery domain.AlertDelivery) bool {
			return delivery.ChannelID == channel.ID &&
				(delivery.Status == domain.DeliverySent || delivery.Status == domain.DeliveryPending)
		})
	})

	return next, nil
}

// end marks the incident of a state as over, and returns it. It is empty if there is none.
func (p *pass) end(ctx context.Context, state domain.AlertState) (domain.AlertIncident, error) {
	if state.IncidentID == uuid.Nil {
		return domain.AlertIncident{}, nil
	}

	incident, err := p.tx.AlertIncident(ctx, state.IncidentID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.AlertIncident{}, nil
	}

	if err != nil {
		return domain.AlertIncident{}, fmt.Errorf("read incident: %w", err)
	}

	incident.Status, incident.ResolvedAt = domain.IncidentResolved, &p.at

	if err := p.tx.UpdateAlertIncident(ctx, incident); err != nil {
		return domain.AlertIncident{}, fmt.Errorf("store incident: %w", err)
	}

	p.changed = true

	return incident, nil
}

func itemOf(incident domain.AlertIncident, place string) domain.AlertItem {
	return domain.AlertItem{
		IncidentID: incident.ID, Severity: incident.Severity, Title: incident.Summary, Place: place, Detail: incident.Detail,
		StartedAt: incident.StartedAt, ResolvedAt: incident.ResolvedAt,
	}
}

// tell puts an item into the outbox, once for each channel of the rule, and says whether there are any.
func (s *Service) tell(p *pass, rule domain.AlertRule, event domain.AlertEvent, item domain.AlertItem) bool {
	return p.tell(event, item, func(channel domain.AlertChannel) bool { return s.wants(rule, channel) })
}

func (p *pass) tell(event domain.AlertEvent, item domain.AlertItem, to func(domain.AlertChannel) bool) bool {
	item.Event = event
	told := false

	for _, channel := range p.channels {
		if !to(channel) {
			continue
		}

		told = true

		group := string(event)
		if item.Instant {
			// What happened is not mixed with what goes on.
			group = "event"
		}

		p.deliveries = append(p.deliveries, domain.AlertDelivery{
			ID: uuid.New(), IncidentID: item.IncidentID, ChannelID: channel.ID, Event: event, Severity: item.Severity,
			GroupKey: group, Item: item, Status: domain.DeliveryPending,
			NextAttemptAt: p.at.Add(p.window), CreatedAt: p.at,
		})
	}

	return told
}

// wants says whether what a rule has to say goes to a channel. A rule that names none goes to all that
// are ready.
func (s *Service) wants(rule domain.AlertRule, channel domain.AlertChannel) bool {
	if !channel.Enabled {
		return false
	}

	if len(rule.ChannelIDs) > 0 {
		return slices.Contains(rule.ChannelIDs, channel.ID)
	}

	linker, ok := s.linker(channel.Kind)
	if !ok {
		return true
	}

	_, linked := linker.LinkedTo(channel.Config)

	return linked
}

// missing looks after what a source that answers does not mention any more, such as a machine that was
// deleted. For a rule about silence, the time tells.
func (s *Service) missing(
	ctx context.Context, p *pass, rule domain.AlertRule, from source, status domain.Status, known map[string]domain.AlertState,
) error {
	for _, state := range known {
		switch {
		case status == domain.StatusError:
			// Nothing is known of anything. The silence is that of the source, and begins anew after it.
			if rule.Type == domain.RuleNoData && state.Phase == domain.PhaseOK {
				state.LastEvalAt = p.at
				p.put = append(p.put, state)
			}
		case rule.Type == domain.RuleNoData:
		case !state.Phase.Firing():
			p.drop = append(p.drop, state)
		case p.at.Sub(state.LastEvalAt) >= goneAfter:
			title := orElse(state.LastLabel, state.Entity, from.name) + " is not reported any more"

			if _, err := s.resolve(ctx, p, rule, from, state, state, title); err != nil {
				return err
			}

			p.drop = append(p.drop, state)
		}
	}

	return nil
}

func orElse(texts ...string) string {
	for _, text := range texts {
		if text != "" {
			return text
		}
	}

	return ""
}

// endRuleMute ends a mute that was for as long as a rule has something to say, once it has not.
func endRuleMute(ctx context.Context, p *pass, rule domain.AlertRule) error {
	states, err := p.tx.AlertStates(ctx)
	if err != nil {
		return fmt.Errorf("list alert states: %w", err)
	}

	for _, state := range states {
		// What this pass has found is not stored yet.
		at := slices.IndexFunc(p.put, func(other domain.AlertState) bool { return sameThing(state, other) })
		if at >= 0 {
			state = p.put[at]
		}

		if state.RuleID == rule.ID && state.Phase != domain.PhaseOK {
			return nil
		}
	}

	rule.MuteUntilRecovered = false

	if err := p.tx.UpdateAlertRule(ctx, rule); err != nil {
		return fmt.Errorf("store rule: %w", err)
	}

	p.changed = true

	return nil
}

func sameThing(a, b domain.AlertState) bool {
	return a.RuleID == b.RuleID && a.SourceKind == b.SourceKind && a.SourceID == b.SourceID && a.Entity == b.Entity
}

// signalsOf lists what there is to look at in a snapshot: what every source has, and what its plugin
// finds. The first of two with the same key and entity counts. They are not complete if the plugin could not
// say what it finds.
func (s *Service) signalsOf(ctx context.Context, seen domain.Observation) (signals []domain.Signal, complete bool) {
	if seen.Connector == nil {
		return bookmarks.SignalsOf(seen.Snapshot), true
	}

	signals = []domain.Signal{{
		Key: domain.SignalUp, Label: "Connector is up", Kind: domain.SignalState,
		Value: domain.SignalOf(seen.Snapshot.Status != domain.StatusError),
	}}

	if latency := seen.Snapshot.LatencyMS; latency != nil {
		signals = append(signals, domain.Signal{
			Key: domain.SignalLatency, Label: "Response time", Unit: "ms", Kind: domain.SignalNumeric, Value: float64(*latency),
		})
	}

	found, err := telemetry.ExtractSignals(s.registry, *seen.Connector, seen.Snapshot)
	if err != nil {
		// The measurement counts all the same.
		s.log.Error(ctx, "cannot read the signals of a connector", "connector_id", seen.Connector.ID.String(), logging.Err(err))
	}

	type name struct{ key, entity string }

	known := map[name]bool{{key: domain.SignalUp}: true, {key: domain.SignalLatency}: len(signals) > 1}

	for _, signal := range found {
		if at := (name{key: signal.Key, entity: signal.Entity}); !known[at] {
			known[at] = true
			// These end up in the database, which does not take every text.
			signal.Label, signal.EntityLabel = domain.CleanReason(signal.Label), domain.CleanReason(signal.EntityLabel)

			signals = append(signals, signal)
		}
	}

	return signals, err == nil
}

// Forget drops what is known of a source that is being deleted, and the rules that are about it alone.
func (s *Service) Forget(ctx context.Context, tx ports.Store, kind domain.SourceKind, id uuid.UUID) (func(), error) {
	if err := tx.LockAlerts(ctx); err != nil {
		return nil, fmt.Errorf("lock alerts: %w", err)
	}

	p := &pass{tx: tx, at: s.now().UTC()}

	states, err := tx.AlertStatesOf(ctx, kind, id)
	if err != nil {
		return nil, fmt.Errorf("list alert states: %w", err)
	}

	if err := p.close(ctx, states); err != nil {
		return nil, err
	}

	rules, err := tx.AlertRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list rules: %w", err)
	}

	for _, rule := range rules {
		if rule.Scope != domain.ScopeSingle || rule.SourceKind != kind || rule.SourceID != id {
			continue
		}

		if err := tx.DeleteAlertRule(ctx, rule.ID); err != nil {
			return nil, fmt.Errorf("delete rule: %w", err)
		}

		p.changed = true
	}

	return s.after(ctx, p, source{kind: kind, id: id}), nil
}

// close ends states and their incidents without a word: nobody watches these things any more.
func (p *pass) close(ctx context.Context, states []domain.AlertState) error {
	for _, state := range states {
		if _, err := p.end(ctx, state); err != nil {
			return err
		}
	}

	if err := p.tx.DeleteAlertStates(ctx, states); err != nil {
		return fmt.Errorf("delete alert states: %w", err)
	}

	return nil
}

// probeAgain looks at a source again after a while, unless that is about to happen already.
func (s *Service) probeAgain(ctx context.Context, kind domain.SourceKind, id uuid.UUID, delay time.Duration) {
	prober, ok := s.probers[kind]
	if !ok {
		return
	}

	s.probing.Lock()
	_, waiting := s.probes[id]
	s.probes[id] = struct{}{}
	s.probing.Unlock()

	if waiting {
		return
	}

	s.life.begin(ctx, func(ctx context.Context) {
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}

		s.probing.Lock()
		delete(s.probes, id)
		s.probing.Unlock()

		if ctx.Err() != nil {
			return
		}

		select {
		case <-ctx.Done():
			return
		case s.turns <- struct{}{}:
			defer func() { <-s.turns }()
		}

		_, err := prober.Poll(ctx, id)
		if err != nil && ctx.Err() == nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrChanged) {
			s.log.Warn(ctx, "cannot look at something again", "source_id", id.String(), logging.Err(err))
		}
	})
}
