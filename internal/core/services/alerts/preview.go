package alerts

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
)

const (
	// PreviewWindow is how far back a preview goes, which is as far as there are snapshots.
	PreviewWindow = domain.SnapshotRetention
	// previewTime is under the server's own limit on a response.
	previewTime = 20 * time.Second
	previewPage = 100
	// maxPreviewEvents is how many events a preview lists. It counts all of them.
	maxPreviewEvents = 50
)

// PreviewEvent is something that a rule would have said.
type PreviewEvent struct {
	At     time.Time
	Event  domain.AlertEvent
	Source string
	Title  string
}

// Preview is what a rule would have done lately.
type Preview struct {
	FireCount int
	// Events are the latest ones, the newest first.
	Events []PreviewEvent
	// Snapshots is how many were looked at, and Sources of how many sources they are.
	Snapshots int
	Sources   int
	Since     time.Time
	// Truncated says that there was no time for all of it.
	Truncated bool
}

// PreviewRule goes through the snapshots of the last days with a rule, stored or not, as if it had been
// there all along. Nothing is changed or sent. Of what happens to The Ark, there are no snapshots.
func (s *Service) PreviewRule(ctx context.Context, rule domain.AlertRule) (Preview, error) {
	rule.Enabled = true

	rule, err := s.checkRule(ctx, s.store, rule)
	if err != nil {
		return Preview{}, err
	}

	now := s.now().UTC()
	preview := Preview{Since: now.Add(-PreviewWindow), Events: []PreviewEvent{}}

	if rule.Type == domain.RuleArkEvent {
		return preview, nil
	}

	all, err := s.observed(ctx, func(from source) bool { return from.watched && from.about(rule) })
	if err != nil {
		return Preview{}, err
	}

	reading, cancel := context.WithTimeout(ctx, previewTime)
	defer cancel()

	for _, one := range all {
		replay := replay{service: s, rule: rule, about: one, states: map[string]domain.AlertState{}, preview: &preview}

		err := replay.run(reading, now)
		if err != nil && reading.Err() != nil && ctx.Err() == nil {
			preview.Truncated = true

			break
		}

		if err != nil {
			return Preview{}, err
		}

		preview.Sources++
	}

	slices.SortStableFunc(preview.Events, func(a, b PreviewEvent) int { return b.At.Compare(a.At) })
	preview.Events = preview.Events[:min(len(preview.Events), maxPreviewEvents)]

	return preview, nil
}

// observed is a source and its latest snapshot, which has no ID if there is none.
type observed struct {
	source

	seen domain.Observation
}

// observed lists the sources that are wanted by name, with their latest snapshots.
func (s *Service) observed(ctx context.Context, want func(source) bool) ([]observed, error) {
	var (
		found []observed
		ids   = map[domain.SourceKind][]uuid.UUID{}
	)

	connectors, err := s.store.Connectors(ctx)
	if err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}

	for _, connector := range connectors {
		if from := connectorSource(s.registry, connector); want(from) {
			found = append(found, observed{source: from, seen: domain.Observation{Connector: &connector, Reason: connector.LastError}})
			ids[from.kind] = append(ids[from.kind], from.id)
		}
	}

	marks, err := s.store.Bookmarks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}

	for _, bookmark := range marks {
		if from := bookmarkSource(bookmark); want(from) {
			found = append(found, observed{source: from, seen: domain.Observation{Bookmark: &bookmark}})
			ids[from.kind] = append(ids[from.kind], from.id)
		}
	}

	for kind, wanted := range ids {
		latest, err := s.store.LatestSnapshots(ctx, kind, wanted)
		if err != nil {
			return nil, fmt.Errorf("read latest snapshots: %w", err)
		}

		for _, snapshot := range latest {
			at := slices.IndexFunc(found, func(one observed) bool { return one.kind == kind && one.id == snapshot.SourceID })
			found[at].seen.Snapshot = snapshot
			found[at].heardAt = snapshot.RecordedAt

			if kind == domain.SourceBookmark {
				found[at].seen.Reason = bookmarks.ResultOf(snapshot).Reason
			}
		}
	}

	return found, nil
}

// replay goes through the snapshots of one source.
type replay struct {
	service *Service
	rule    domain.AlertRule
	about   observed
	states  map[string]domain.AlertState
	preview *Preview
	last    time.Time
}

func (r *replay) run(ctx context.Context, now time.Time) error {
	after, afterID := r.preview.Since, int64(0)

	for {
		page, err := r.service.store.SnapshotPage(ctx, r.about.kind, r.about.id, after, afterID, previewPage)
		if err != nil {
			return fmt.Errorf("read snapshots: %w", err)
		}

		for _, snapshot := range page {
			// Each may have to ask a plugin.
			if err := ctx.Err(); err != nil {
				return err
			}

			r.silence(snapshot.RecordedAt)
			r.look(ctx, snapshot)

			after, afterID, r.last = snapshot.RecordedAt, snapshot.ID, snapshot.RecordedAt
			r.preview.Snapshots++
		}

		if len(page) < previewPage {
			break
		}
	}

	r.silence(now)

	return nil
}

func (r *replay) take(seen reading, at time.Time) {
	state, ok := r.states[seen.entity]
	if !ok {
		state = newState(r.rule, r.about.source, seen.entity)
	}

	next, result := step(r.rule, state, seen, at)
	r.states[seen.entity] = next

	switch result {
	case fired:
		r.preview.FireCount++
		r.say(at, domain.AlertFire, describe(r.rule, r.about.source, seen, false).title)
	case reminded:
		r.say(at, domain.AlertRenotify, describe(r.rule, r.about.source, seen, false).title)
	case resolved:
		r.say(at, domain.AlertResolve, describe(r.rule, r.about.source, seen, true).title)
	case nothing, began:
	}
}

func (r *replay) say(at time.Time, event domain.AlertEvent, title string) {
	r.preview.Events = append(r.preview.Events, PreviewEvent{At: at, Event: event, Source: r.about.name, Title: title})

	// The oldest go first, and more than are shown are of no use.
	if len(r.preview.Events) > 4*maxPreviewEvents {
		slices.SortStableFunc(r.preview.Events, func(a, b PreviewEvent) int { return b.At.Compare(a.At) })
		r.preview.Events = r.preview.Events[:maxPreviewEvents]
	}
}

func (r *replay) look(ctx context.Context, snapshot domain.Snapshot) {
	observation := r.about.seen
	observation.Snapshot, observation.Reason = snapshot, ""

	var (
		signals  []domain.Signal
		complete bool
	)

	if r.rule.SignalKey != "" {
		signals, complete = r.service.signalsOf(ctx, observation)
	}

	seen := map[string]bool{}

	for _, one := range readings(r.rule, snapshot, "", signals) {
		seen[one.entity] = true
		r.take(one, snapshot.RecordedAt)
	}

	if complete {
		r.missing(snapshot, seen)
	}
}

// missing does what the same does for what is measured now.
func (r *replay) missing(snapshot domain.Snapshot, seen map[string]bool) {
	for entity, state := range r.states {
		if seen[entity] {
			continue
		}

		switch {
		case snapshot.Status == domain.StatusError:
			if r.rule.Type == domain.RuleNoData && state.Phase == domain.PhaseOK {
				state.LastEvalAt = snapshot.RecordedAt
				r.states[entity] = state
			}
		case r.rule.Type == domain.RuleNoData:
			if state.Phase == domain.PhaseOK && r.long(snapshot.RecordedAt.Sub(state.LastEvalAt)) {
				r.take(reading{entity: entity, label: state.LastLabel, verdict: bad}, snapshot.RecordedAt)
			}
		case !state.Phase.Firing():
			delete(r.states, entity)
		case snapshot.RecordedAt.Sub(state.LastEvalAt) >= goneAfter:
			r.say(snapshot.RecordedAt, domain.AlertResolve, cmp.Or(state.LastLabel, entity, r.about.name)+" is not reported any more")
			delete(r.states, entity)
		}
	}
}

func (r *replay) long(silence time.Duration) bool {
	return silence > max(silentAfter*r.about.interval, shortestSilence)
}

// silence looks whether the source was silent for too long until a time.
func (r *replay) silence(until time.Time) {
	if r.rule.Type != domain.RuleNoData || r.rule.SignalKey != "" || r.last.IsZero() || !r.long(until.Sub(r.last)) {
		return
	}

	if r.states[""].Phase != domain.PhaseNoData {
		r.take(reading{verdict: bad}, r.last.Add(max(silentAfter*r.about.interval, shortestSilence)))
	}
}

// RuleReading is what a rule sees of one thing now.
type RuleReading struct {
	SourceKind domain.SourceKind
	SourceID   uuid.UUID
	SourceName string
	Entity     string
	Label      string
	// Signal is what people call what was looked at.
	Signal string
	Unit   string
	Value  *float64
	// Status is that of the source.
	Status domain.Status
	// Bad says whether the condition of the rule is met.
	Bad  bool
	Text string
	At   time.Time
}

// RuleTest is what a rule would do now.
type RuleTest struct {
	// WouldFire says whether anything is bad enough. The rule waits for a while before it says so.
	WouldFire bool
	Readings  []RuleReading
}

// TestRule looks at the latest snapshots with a rule. Nothing is changed or sent.
func (s *Service) TestRule(ctx context.Context, id uuid.UUID) (RuleTest, error) {
	rule, err := s.store.AlertRule(ctx, id)
	if err != nil {
		return RuleTest{}, fmt.Errorf("read rule: %w", err)
	}

	test := RuleTest{Readings: []RuleReading{}}

	if rule.Type == domain.RuleArkEvent {
		return test, nil
	}

	all, err := s.observed(ctx, func(from source) bool { return from.watched && from.about(rule) })
	if err != nil {
		return RuleTest{}, err
	}

	now := s.now().UTC()

	for _, one := range all {
		if one.heardAt.IsZero() {
			continue
		}

		for _, seen := range s.readNow(ctx, rule, one, now) {
			reading := RuleReading{
				SourceKind: one.kind, SourceID: one.id, SourceName: one.name, Entity: seen.entity, Label: seen.label,
				Value: seen.value, Status: one.seen.Snapshot.Status, Bad: seen.verdict == bad, At: one.heardAt,
				Text: describe(rule, one.source, seen, seen.verdict == good).title,
			}

			if seen.signal != nil {
				reading.Signal, reading.Unit = seen.signal.Label, seen.signal.Unit
			}

			test.WouldFire = test.WouldFire || reading.Bad
			test.Readings = append(test.Readings, reading)
		}
	}

	return test, nil
}

func (s *Service) readNow(ctx context.Context, rule domain.AlertRule, one observed, now time.Time) []reading {
	snapshot := one.seen.Snapshot
	if rule.Type == domain.RuleExpiry {
		// The end has come closer since.
		snapshot.RecordedAt = now
	}

	signals, _ := s.signalsOf(ctx, one.seen)
	found := readings(rule, snapshot, one.seen.Reason, signals)

	if rule.Type == domain.RuleNoData && now.Sub(one.heardAt) > max(silentAfter*one.interval, shortestSilence) {
		for i := range found {
			found[i].verdict, found[i].reason = bad, lastHeard(one.heardAt)
		}
	}

	return found
}

// SourceSignals is a source and what there is to look at.
type SourceSignals struct {
	Kind      domain.SourceKind
	ID        uuid.UUID
	Name      string
	Connector domain.ConnectorKind
	Status    domain.Status
	Signals   []domain.Signal
}

// Signals lists what there is to look at in every source that is watched, as of its latest snapshot.
func (s *Service) Signals(ctx context.Context) ([]SourceSignals, error) {
	all, err := s.observed(ctx, func(from source) bool { return from.watched })
	if err != nil {
		return nil, err
	}

	found := make([]SourceSignals, len(all))

	for i, one := range all {
		found[i] = SourceSignals{
			Kind: one.kind, ID: one.id, Name: one.name, Connector: one.connector, Status: domain.StatusUnknown, Signals: []domain.Signal{},
		}

		if !one.heardAt.IsZero() {
			found[i].Status = one.seen.Snapshot.Status
			found[i].Signals, _ = s.signalsOf(ctx, one.seen)
		}
	}

	return found, nil
}
