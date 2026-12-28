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
)

const (
	// silentAfter is how many times as long as usual nothing has to be heard for it to count as silence.
	silentAfter = 3
	// shortestSilence is for what is polled so often that one slow answer would look like silence.
	shortestSilence = time.Minute
	// forgottenAfter is when something that went silent is taken for gone for good.
	forgottenAfter = 7 * 24 * time.Hour

	pruneInterval = time.Hour
	// retention is how long incidents that are over, and what was sent about them, are kept.
	retention = 90 * 24 * time.Hour
)

func (s *Service) tickRegularly(ctx context.Context) {
	ticker := time.NewTicker(s.tickInterval)
	defer ticker.Stop()

	var pruned time.Time

	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.log.Error(ctx, "cannot look for alerts", logging.Err(err))
		}

		if now := s.now(); now.Sub(pruned) >= pruneInterval {
			pruned = now

			if err := s.store.PruneAlerts(ctx, now.Add(-retention)); err != nil && ctx.Err() == nil {
				s.log.Error(ctx, "cannot remove old alerts", logging.Err(err))
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick looks for what no snapshot tells of: silence, an end that has come closer, an alert that goes on
// and is to be sent again, and what nobody watches any more.
func (s *Service) Tick(ctx context.Context) error {
	var (
		done    func()
		suspect []source
	)

	err := s.locked(ctx, func(tx ports.Store) error {
		rules, err := tx.AlertRules(ctx)
		if err != nil {
			return fmt.Errorf("list rules: %w", err)
		}

		states, err := tx.AlertStates(ctx)
		if err != nil {
			return fmt.Errorf("list alert states: %w", err)
		}

		if len(rules) == 0 && len(states) == 0 {
			return nil
		}

		sources, err := s.sources(ctx, tx)
		if err != nil {
			return err
		}

		p, err := s.newPass(ctx, tx, s.now().UTC())
		if err != nil {
			return err
		}

		look := tick{pass: p, service: s, rules: byID(rules), sources: sources}

		if states, err = look.clean(ctx, states); err != nil {
			return err
		}

		if err := look.silence(ctx, rules, states); err != nil {
			return err
		}

		if err := look.time(ctx, states); err != nil {
			return err
		}

		suspect = look.suspect

		if err := p.store(ctx); err != nil {
			return err
		}

		if err := endMutes(ctx, p, rules); err != nil {
			return err
		}

		done = s.after(ctx, p, source{})

		return nil
	})
	if err != nil || done == nil {
		return err
	}

	done()

	// What was bad for long enough is looked at now, rather than when it is polled next: that may be in
	// an hour, and by then it may be well again.
	for _, from := range suspect {
		s.probeAgain(ctx, from.kind, from.id, 0)
	}

	return nil
}

// endMutes ends the mutes that were until something is over, for the rules of which nothing is bad any
// more: it may be gone, rather than well again. The pass has to be stored.
func endMutes(ctx context.Context, p *pass, rules []domain.AlertRule) error {
	if !slices.ContainsFunc(rules, func(rule domain.AlertRule) bool { return rule.MuteUntilRecovered }) {
		return nil
	}

	states, err := p.tx.AlertStates(ctx)
	if err != nil {
		return fmt.Errorf("list alert states: %w", err)
	}

	for _, rule := range rules {
		bad := slices.ContainsFunc(states, func(state domain.AlertState) bool {
			return state.RuleID == rule.ID && state.Phase != domain.PhaseOK
		})

		if !rule.MuteUntilRecovered || bad {
			continue
		}

		rule.MuteUntilRecovered = false

		if err := p.tx.UpdateAlertRule(ctx, rule); err != nil {
			return fmt.Errorf("store rule: %w", err)
		}

		p.changed = true
	}

	return nil
}

func byID(rules []domain.AlertRule) map[uuid.UUID]domain.AlertRule {
	known := make(map[uuid.UUID]domain.AlertRule, len(rules))
	for _, rule := range rules {
		known[rule.ID] = rule
	}

	return known
}

// sources lists everything there is, by its ID.
func (s *Service) sources(ctx context.Context, store ports.Store) (map[uuid.UUID]source, error) {
	connectors, err := store.Connectors(ctx)
	if err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}

	marks, err := store.Bookmarks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}

	found := make(map[uuid.UUID]source, len(connectors)+len(marks))

	for _, connector := range connectors {
		from := connectorSource(s.registry, connector)

		if from.absent, err = s.awaited(ctx, store, connector); err != nil {
			return nil, err
		}

		found[connector.ID] = from
	}

	for _, bookmark := range marks {
		found[bookmark.ID] = bookmarkSource(bookmark)
	}

	return found, nil
}

// awaited says whether a connector would be watched if its plugin ran, which it is meant to. One that
// somebody has turned off is not waited for.
func (s *Service) awaited(ctx context.Context, store ports.Store, connector domain.Connector) (bool, error) {
	if _, ok := s.registry.Connector(connector.Kind); ok || !connector.Enabled {
		return false, nil
	}

	plugin, err := store.InstalledPlugin(ctx, string(connector.Kind))
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("read plugin: %w", err)
	}

	return plugin.Enabled, nil
}

// tick is a pass that begins with the time instead of a snapshot.
type tick struct {
	*pass

	service *Service
	rules   map[uuid.UUID]domain.AlertRule
	sources map[uuid.UUID]source
	suspect []source
}

// clean ends the states of what is not watched any more, and returns the others. That is also for what
// an older version did, which knows nothing of alerts.
func (t *tick) clean(ctx context.Context, states []domain.AlertState) ([]domain.AlertState, error) {
	var (
		kept    []domain.AlertState
		dropped []domain.AlertState
	)

	for _, state := range states {
		if state.SourceKind == domain.SourceArk {
			continue
		}

		from, ok := t.sources[state.SourceID]
		rule := t.rules[state.RuleID]

		if ok && from.absent && rule.Enabled && from.about(rule) {
			continue
		}

		if !ok || !from.watched || !rule.Enabled || !from.about(rule) {
			dropped = append(dropped, state)
		} else {
			kept = append(kept, state)
		}
	}

	if len(dropped) == 0 {
		return kept, nil
	}

	return kept, t.close(ctx, dropped)
}

// heard is when a source was last heard of, for the silence to begin at. A source cannot have been heard
// while this did not run, or before it was set up as it is.
func (t *tick) heard(from source, last time.Time) time.Time {
	for _, at := range []time.Time{t.service.started, from.changedAt} {
		if at.After(last) && !at.After(t.at) {
			last = at
		}
	}

	return last
}

func (t *tick) silent(from source, last time.Time) bool {
	return t.at.Sub(t.heard(from, last)) > max(silentAfter*from.interval, shortestSilence)
}

// silence looks for sources, and for parts of them, that were not heard of for too long.
func (t *tick) silence(ctx context.Context, rules []domain.AlertRule, states []domain.AlertState) error {
	for _, rule := range rules {
		if !rule.Enabled || rule.Type != domain.RuleNoData {
			continue
		}

		if rule.SignalKey == "" {
			if err := t.silentSources(ctx, rule, states); err != nil {
				return err
			}

			continue
		}

		for _, state := range states {
			from := t.sources[state.SourceID]

			// Without an answer from the whole, there is nothing to say about its parts.
			if state.RuleID != rule.ID || from.down || !t.silent(from, state.LastEvalAt) {
				continue
			}

			if state.Phase.Firing() && t.at.Sub(state.LastEvalAt) > forgottenAfter {
				if err := t.close(ctx, []domain.AlertState{state}); err != nil {
					return err
				}

				continue
			}

			if err := t.quiet(ctx, rule, from, state, state.LastEvalAt); err != nil {
				return err
			}
		}
	}

	return nil
}

func (t *tick) silentSources(ctx context.Context, rule domain.AlertRule, states []domain.AlertState) error {
	known := map[uuid.UUID]domain.AlertState{}

	for _, state := range states {
		if state.RuleID == rule.ID {
			known[state.SourceID] = state
		}
	}

	if err := t.hear(ctx); err != nil {
		return err
	}

	for _, from := range t.sources {
		last := from.heardAt

		if !from.watched || !from.about(rule) || !t.silent(from, last) {
			continue
		}

		state, ok := known[from.id]
		if !ok {
			state = newState(rule, from, "")
			state.LastEvalAt = t.heard(from, last)
		}

		if err := t.quiet(ctx, rule, from, state, t.heard(from, last)); err != nil {
			return err
		}
	}

	return nil
}

// hear finds out when the bookmarks were last heard of. The connectors say so themselves.
func (t *tick) hear(ctx context.Context) error {
	var ids []uuid.UUID

	for id, from := range t.sources {
		if from.kind == domain.SourceBookmark && from.watched && from.heardAt.IsZero() {
			ids = append(ids, id)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	latest, err := t.tx.RecentSnapshots(ctx, domain.SourceBookmark, ids, 1)
	if err != nil {
		return fmt.Errorf("read latest snapshots: %w", err)
	}

	for _, snapshot := range latest {
		from := t.sources[snapshot.SourceID]
		from.heardAt = snapshot.RecordedAt
		t.sources[snapshot.SourceID] = from
	}

	return nil
}

// quiet notes that something was not heard of since a time.
func (t *tick) quiet(ctx context.Context, rule domain.AlertRule, from source, state domain.AlertState, since time.Time) error {
	if state.Phase == domain.PhaseNoData {
		return nil
	}

	_, err := t.service.apply(ctx, t.pass, rule, from, state, reading{
		entity: state.Entity, label: state.LastLabel, verdict: bad, value: state.LastValue,
		since: since, reason: lastHeard(since),
	})

	return err
}

func lastHeard(at time.Time) string {
	return "last heard of on " + at.UTC().Format("2 Jan at 15:04 UTC")
}

// time looks at what changes by itself.
func (t *tick) time(ctx context.Context, states []domain.AlertState) error {
	asked := map[uuid.UUID]bool{}

	for _, state := range states {
		rule, from := t.rules[state.RuleID], t.sources[state.SourceID]

		if rule.Type == domain.RuleExpiry && state.LastValue != nil {
			moved, err := t.closer(ctx, rule, from, state)
			if err != nil {
				return err
			}

			if moved {
				continue
			}
		}

		switch {
		case state.Phase == domain.PhasePending:
			// Of the parts of what does not answer, there is nothing to find out.
			known := rule.SignalKey == "" || !from.down
			due := known && state.FirstBadAt != nil && t.at.Sub(*state.FirstBadAt) >= rule.Hold() && state.LastEvalAt.Before(t.at)
			if due && !asked[from.id] {
				asked[from.id] = true
				t.suspect = append(t.suspect, from)
			}
		case state.Phase.Firing():
			if err := t.again(ctx, rule, from, state); err != nil {
				return err
			}
		}
	}

	return nil
}

// closer looks at an end that comes closer without anyone having to measure it.
func (t *tick) closer(ctx context.Context, rule domain.AlertRule, from source, state domain.AlertState) (moved bool, err error) {
	days := *state.LastValue - t.at.Sub(state.LastEvalAt).Hours()/hoursOfDay
	seen := expiry(rule, reading{
		entity: state.Entity, label: state.LastLabel, reason: state.LastReason,
		signal: &domain.Signal{Key: rule.SignalKey, Entity: state.Entity, Label: state.LastReason, Unit: "days", Kind: domain.SignalExpiry},
	}, days)

	if _, result := step(rule, state, seen, t.at); result == nothing {
		return false, nil
	}

	_, err = t.service.apply(ctx, t.pass, rule, from, state, seen)

	return true, err
}

// again sends an alert that goes on: once more after a while if the rule says so, or for the first time
// if it was muted when it began.
func (t *tick) again(ctx context.Context, rule domain.AlertRule, from source, state domain.AlertState) error {
	every := rule.RenotifyEvery()

	event := domain.AlertRenotify
	if state.LastNotifiedAt == nil {
		event = domain.AlertFire
	} else if every == 0 || t.at.Sub(*state.LastNotifiedAt) < every {
		return nil
	}

	if t.muted(rule, state) || state.IncidentID == uuid.Nil {
		return nil
	}

	incident, err := t.tx.AlertIncident(ctx, state.IncidentID)
	if err != nil {
		return fmt.Errorf("read incident: %w", err)
	}

	if t.service.tell(t.pass, rule, event, itemOf(incident, from.where(state.Entity))) {
		state.LastNotifiedAt = &t.at
		t.put = append(t.put, state)
	}

	return nil
}
