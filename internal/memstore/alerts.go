package memstore

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

var errNoParent = errors.New("what this belongs to does not exist")

// stateKey is what a state is about.
type stateKey struct {
	rule   uuid.UUID
	kind   domain.SourceKind
	source uuid.UUID
	entity string
}

type linkToken struct {
	domain.AlertLinkToken

	used bool
}

func keyOf(state domain.AlertState) stateKey {
	return stateKey{rule: state.RuleID, kind: state.SourceKind, source: state.SourceID, entity: state.Entity}
}

// What is stored is never changed in place, but replaced by a copy. So a transaction only has to copy
// the maps. Whatever comes in or goes out is copied too, as its owner may change it.

func clonePointer[T any](value *T) *T {
	if value == nil {
		return nil
	}

	copied := *value

	return &copied
}

func cloneAssertions(assertions domain.ProbeAssertions) domain.ProbeAssertions {
	// None at all and an empty list are stored as the same.
	assertions.ExpectedStatuses = append([]int(nil), assertions.ExpectedStatuses...)
	assertions.MaxLatencyMS = clonePointer(assertions.MaxLatencyMS)

	return assertions
}

func cloneBookmark(bookmark domain.Bookmark) domain.Bookmark {
	bookmark.ProbeAssertions = cloneAssertions(bookmark.ProbeAssertions)

	return bookmark
}

func cloneObject(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}

	return bytes.Clone(raw)
}

func cloneChannel(channel domain.AlertChannel) domain.AlertChannel {
	channel.Config = cloneObject(channel.Config)
	channel.LastSentAt = clonePointer(channel.LastSentAt)

	return channel
}

func cloneRule(rule domain.AlertRule) domain.AlertRule {
	config := &rule.Config
	config.HoldSeconds, config.MinSamples = clonePointer(config.HoldSeconds), clonePointer(config.MinSamples)
	config.Statuses = append([]domain.Status(nil), config.Statuses...)
	config.FireValue, config.ClearValue = clonePointer(config.FireValue), clonePointer(config.ClearValue)
	config.Days, config.RenotifyHours = clonePointer(config.Days), clonePointer(config.RenotifyHours)
	rule.ChannelIDs = append([]uuid.UUID{}, rule.ChannelIDs...)
	rule.MutedUntil = clonePointer(rule.MutedUntil)

	return rule
}

func cloneState(state domain.AlertState) domain.AlertState {
	state.FirstBadAt, state.LastValue = clonePointer(state.FirstBadAt), clonePointer(state.LastValue)
	state.MutedUntil, state.LastNotifiedAt = clonePointer(state.MutedUntil), clonePointer(state.LastNotifiedAt)

	return state
}

func cloneRefs(refs domain.AlertRefs) domain.AlertRefs {
	copied := make(domain.AlertRefs, len(refs))
	maps.Copy(copied, refs)

	return copied
}

func cloneIncident(incident domain.AlertIncident) domain.AlertIncident {
	refs := make(map[string]domain.AlertRefs, len(incident.Refs))
	for channel, said := range incident.Refs {
		refs[channel] = cloneRefs(said)
	}

	incident.Refs, incident.ResolvedAt = refs, clonePointer(incident.ResolvedAt)

	return incident
}

func cloneDelivery(delivery domain.AlertDelivery) domain.AlertDelivery {
	delivery.Item.ResolvedAt, delivery.SentAt = clonePointer(delivery.Item.ResolvedAt), clonePointer(delivery.SentAt)
	delivery.Item.Refs = nil

	return delivery
}

// clones copies each of what was listed.
func clones[T any](clone func(T) T, values []T) []T {
	copied := make([]T, len(values))
	for i, value := range values {
		copied[i] = clone(value)
	}

	return copied
}

// LockAlerts has nothing to wait for, as transactions run one after another.
func (m *Store) LockAlerts(context.Context) error { return nil }

// AlertChannels lists the channels, the oldest first.
func (m *Store) AlertChannels(context.Context) ([]domain.AlertChannel, error) {
	defer m.lock()()

	return clones(cloneChannel, slices.SortedFunc(maps.Values(m.s.alertChannels), func(a, b domain.AlertChannel) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), compareIDs(a.ID, b.ID))
	})), nil
}

// AlertChannel finds a channel by its ID.
func (m *Store) AlertChannel(_ context.Context, id uuid.UUID) (domain.AlertChannel, error) {
	defer m.lock()()

	channel, err := get(m.s.alertChannels, id)
	if err != nil {
		return domain.AlertChannel{}, err
	}

	return cloneChannel(channel), nil
}

// CreateAlertChannel stores a new channel.
func (m *Store) CreateAlertChannel(_ context.Context, channel domain.AlertChannel) error {
	defer m.lock()()

	if _, ok := m.s.alertChannels[channel.ID]; ok {
		return errDuplicate
	}

	m.s.alertChannels[channel.ID] = cloneChannel(channel)

	return nil
}

// UpdateAlertChannel replaces everything but the kind, when it was created, and how sending went.
func (m *Store) UpdateAlertChannel(_ context.Context, channel domain.AlertChannel) error {
	defer m.lock()()

	saved, err := get(m.s.alertChannels, channel.ID)
	if err != nil {
		return err
	}

	saved.Name, saved.Enabled, saved.Config = channel.Name, channel.Enabled, channel.Config
	saved.SealedSecret, saved.UpdatedAt = channel.SealedSecret, channel.UpdatedAt
	m.s.alertChannels[saved.ID] = cloneChannel(saved)

	return nil
}

// NoteAlertChannel notes how sending went.
func (m *Store) NoteAlertChannel(_ context.Context, id uuid.UUID, lastError string, sentAt *time.Time) error {
	defer m.lock()()

	saved, err := get(m.s.alertChannels, id)
	if err != nil {
		return err
	}

	saved.LastError = lastError

	if sentAt != nil {
		saved.LastSentAt = clonePointer(sentAt)
	}

	m.s.alertChannels[id] = saved

	return nil
}

// DeleteAlertChannel removes a channel, its deliveries and its link tokens.
func (m *Store) DeleteAlertChannel(_ context.Context, id uuid.UUID) error {
	defer m.lock()()

	if err := remove(m.s.alertChannels, id); err != nil {
		return err
	}

	maps.DeleteFunc(m.s.alertDeliveries, func(_ uuid.UUID, v domain.AlertDelivery) bool { return v.ChannelID == id })
	maps.DeleteFunc(m.s.linkTokens, func(_ string, v linkToken) bool { return v.ChannelID == id })

	return nil
}

// AlertRules lists the rules, the oldest first.
func (m *Store) AlertRules(context.Context) ([]domain.AlertRule, error) {
	defer m.lock()()

	return clones(cloneRule, slices.SortedFunc(maps.Values(m.s.alertRules), func(a, b domain.AlertRule) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), compareIDs(a.ID, b.ID))
	})), nil
}

// AlertRule finds a rule by its ID.
func (m *Store) AlertRule(_ context.Context, id uuid.UUID) (domain.AlertRule, error) {
	defer m.lock()()

	rule, err := get(m.s.alertRules, id)
	if err != nil {
		return domain.AlertRule{}, err
	}

	return cloneRule(rule), nil
}

// starterTaken says whether another rule is the same one of the starter pack.
func (m *Store) starterTaken(rule domain.AlertRule) bool {
	if rule.StarterKey == "" {
		return false
	}

	for _, other := range m.s.alertRules {
		if other.StarterKey == rule.StarterKey && other.ID != rule.ID {
			return true
		}
	}

	return false
}

// CreateAlertRule stores a new rule.
func (m *Store) CreateAlertRule(_ context.Context, rule domain.AlertRule) error {
	defer m.lock()()

	if _, ok := m.s.alertRules[rule.ID]; ok || m.starterTaken(rule) {
		return errDuplicate
	}

	m.s.alertRules[rule.ID] = cloneRule(rule)

	return nil
}

// UpdateAlertRule replaces everything but when it was created.
func (m *Store) UpdateAlertRule(_ context.Context, rule domain.AlertRule) error {
	defer m.lock()()

	saved, err := get(m.s.alertRules, rule.ID)
	if err != nil {
		return err
	}

	if m.starterTaken(rule) {
		return errDuplicate
	}

	rule.CreatedAt = saved.CreatedAt
	m.s.alertRules[rule.ID] = cloneRule(rule)

	return nil
}

// DeleteAlertRule removes a rule and its states. Its incidents stay.
func (m *Store) DeleteAlertRule(_ context.Context, id uuid.UUID) error {
	defer m.lock()()

	if err := remove(m.s.alertRules, id); err != nil {
		return err
	}

	maps.DeleteFunc(m.s.alertStates, func(key stateKey, _ domain.AlertState) bool { return key.rule == id })

	for incidentID, incident := range m.s.alertIncidents {
		if incident.RuleID == id {
			incident.RuleID = uuid.Nil
			m.s.alertIncidents[incidentID] = incident
		}
	}

	return nil
}

func compareStates(a, b domain.AlertState) int {
	return cmp.Or(
		compareIDs(a.RuleID, b.RuleID), cmp.Compare(a.SourceKind, b.SourceKind),
		compareIDs(a.SourceID, b.SourceID), cmp.Compare(a.Entity, b.Entity),
	)
}

// AlertStates lists the states by rule, source and entity.
func (m *Store) AlertStates(context.Context) ([]domain.AlertState, error) {
	defer m.lock()()

	return clones(cloneState, slices.SortedFunc(maps.Values(m.s.alertStates), compareStates)), nil
}

// AlertStatesOf lists the states about one source.
func (m *Store) AlertStatesOf(_ context.Context, kind domain.SourceKind, id uuid.UUID) ([]domain.AlertState, error) {
	defer m.lock()()

	states := []domain.AlertState{}

	for key, state := range m.s.alertStates {
		if key.kind == kind && key.source == id {
			states = append(states, cloneState(state))
		}
	}

	slices.SortFunc(states, compareStates)

	return states, nil
}

// PutAlertStates stores each state in place of the one that is about the same.
func (m *Store) PutAlertStates(_ context.Context, states []domain.AlertState) error {
	defer m.lock()()

	for _, state := range states {
		if _, ok := m.s.alertRules[state.RuleID]; !ok {
			return errNoParent
		}
	}

	for _, state := range states {
		m.s.alertStates[keyOf(state)] = cloneState(state)
	}

	return nil
}

// DeleteAlertStates removes the states that are about the same as those given.
func (m *Store) DeleteAlertStates(_ context.Context, states []domain.AlertState) error {
	defer m.lock()()

	for _, state := range states {
		delete(m.s.alertStates, keyOf(state))
	}

	return nil
}

// AlertIncident finds an incident by its ID.
func (m *Store) AlertIncident(_ context.Context, id uuid.UUID) (domain.AlertIncident, error) {
	defer m.lock()()

	incident, err := get(m.s.alertIncidents, id)
	if err != nil {
		return domain.AlertIncident{}, err
	}

	return cloneIncident(incident), nil
}

// AlertIncidents lists the incidents that began before a time, the newest first.
func (m *Store) AlertIncidents(
	_ context.Context, status domain.IncidentStatus, before time.Time, limit int,
) ([]domain.AlertIncident, error) {
	defer m.lock()()

	incidents := []domain.AlertIncident{}

	for _, incident := range m.s.alertIncidents {
		if (status == "" || incident.Status == status) && (before.IsZero() || incident.StartedAt.Before(before)) {
			incidents = append(incidents, cloneIncident(incident))
		}
	}

	slices.SortFunc(incidents, func(a, b domain.AlertIncident) int {
		return cmp.Or(b.StartedAt.Compare(a.StartedAt), compareIDs(b.ID, a.ID))
	})

	return incidents[:min(limit, len(incidents))], nil
}

// CountFiringIncidents says how many incidents are going on.
func (m *Store) CountFiringIncidents(context.Context) (int, error) {
	defer m.lock()()

	firing := 0

	for _, incident := range m.s.alertIncidents {
		if incident.Status == domain.IncidentFiring {
			firing++
		}
	}

	return firing, nil
}

// CreateAlertIncident stores a new incident.
func (m *Store) CreateAlertIncident(_ context.Context, incident domain.AlertIncident) error {
	defer m.lock()()

	if _, ok := m.s.alertIncidents[incident.ID]; ok {
		return errDuplicate
	}

	if _, ok := m.s.alertRules[incident.RuleID]; !ok && incident.RuleID != uuid.Nil {
		return errNoParent
	}

	m.s.alertIncidents[incident.ID] = cloneIncident(incident)

	return nil
}

// UpdateAlertIncident replaces the status, the summary, the detail and when it was resolved.
func (m *Store) UpdateAlertIncident(_ context.Context, incident domain.AlertIncident) error {
	defer m.lock()()

	saved, err := get(m.s.alertIncidents, incident.ID)
	if err != nil {
		return err
	}

	saved.Status, saved.Summary, saved.Detail = incident.Status, incident.Summary, incident.Detail
	saved.ResolvedAt = clonePointer(incident.ResolvedAt)
	m.s.alertIncidents[saved.ID] = saved

	return nil
}

// SetAlertRefs stores what one channel said about its message on an incident.
func (m *Store) SetAlertRefs(_ context.Context, incident, channel uuid.UUID, refs domain.AlertRefs) error {
	defer m.lock()()

	saved, err := get(m.s.alertIncidents, incident)
	if err != nil {
		return err
	}

	saved = cloneIncident(saved)
	saved.Refs[channel.String()] = cloneRefs(refs)
	m.s.alertIncidents[incident] = saved

	return nil
}

// AddAlertDeliveries stores what is to be sent, all of it or nothing.
func (m *Store) AddAlertDeliveries(_ context.Context, deliveries []domain.AlertDelivery) error {
	defer m.lock()()

	stored := maps.Clone(m.s.alertDeliveries)

	for _, delivery := range deliveries {
		if _, ok := stored[delivery.ID]; ok {
			return errDuplicate
		}

		if _, ok := m.s.alertChannels[delivery.ChannelID]; !ok {
			return errNoParent
		}

		if _, ok := m.s.alertIncidents[delivery.IncidentID]; !ok && delivery.IncidentID != uuid.Nil {
			return errNoParent
		}

		stored[delivery.ID] = cloneDelivery(delivery)
	}

	m.s.alertDeliveries = stored

	return nil
}

// PendingAlertDeliveries lists what is still to be sent, what has to wait last.
func (m *Store) PendingAlertDeliveries(_ context.Context, limit int) ([]domain.AlertDelivery, error) {
	defer m.lock()()

	pending := []domain.AlertDelivery{}

	for _, delivery := range m.s.alertDeliveries {
		if delivery.Status == domain.DeliveryPending {
			pending = append(pending, cloneDelivery(delivery))
		}
	}

	rank := func(delivery domain.AlertDelivery) int {
		switch {
		case delivery.GroupKey == domain.GroupDigest:
			return 2
		case delivery.Attempts > 0:
			return 1
		default:
			return 0
		}
	}

	slices.SortFunc(pending, func(a, b domain.AlertDelivery) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), a.CreatedAt.Compare(b.CreatedAt), compareIDs(a.ID, b.ID))
	})

	return pending[:min(limit, len(pending))], nil
}

// AlertDeliveriesOf lists everything about an incident, the oldest first.
func (m *Store) AlertDeliveriesOf(_ context.Context, incident uuid.UUID) ([]domain.AlertDelivery, error) {
	defer m.lock()()

	found := []domain.AlertDelivery{}

	for _, delivery := range m.s.alertDeliveries {
		if incident != uuid.Nil && delivery.IncidentID == incident {
			found = append(found, cloneDelivery(delivery))
		}
	}

	slices.SortFunc(found, func(a, b domain.AlertDelivery) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), compareIDs(a.ID, b.ID))
	})

	return found, nil
}

// UpdateAlertDeliveries notes how far the deliveries got.
func (m *Store) UpdateAlertDeliveries(_ context.Context, deliveries []domain.AlertDelivery) error {
	defer m.lock()()

	for _, delivery := range deliveries {
		saved, ok := m.s.alertDeliveries[delivery.ID]
		if !ok {
			continue
		}

		saved.GroupKey, saved.Status, saved.Attempts = delivery.GroupKey, delivery.Status, delivery.Attempts
		saved.NextAttemptAt, saved.LastError = delivery.NextAttemptAt, delivery.LastError
		saved.SentAt = clonePointer(delivery.SentAt)
		m.s.alertDeliveries[saved.ID] = saved
	}

	return nil
}

// AlertMutes lists the mutes that have not ended, the first to end first.
func (m *Store) AlertMutes(_ context.Context, now time.Time) ([]domain.AlertMute, error) {
	defer m.lock()()

	mutes := []domain.AlertMute{}

	for _, mute := range m.s.alertMutes {
		if mute.Until.After(now) {
			mutes = append(mutes, mute)
		}
	}

	slices.SortFunc(mutes, func(a, b domain.AlertMute) int {
		return cmp.Or(a.Until.Compare(b.Until), compareIDs(a.ID, b.ID))
	})

	return mutes, nil
}

// AddAlertMute stores a new mute.
func (m *Store) AddAlertMute(_ context.Context, mute domain.AlertMute) error {
	defer m.lock()()

	if _, ok := m.s.alertMutes[mute.ID]; ok {
		return errDuplicate
	}

	m.s.alertMutes[mute.ID] = mute

	return nil
}

// DeleteAlertMute removes a mute.
func (m *Store) DeleteAlertMute(_ context.Context, id uuid.UUID) error {
	defer m.lock()()

	return remove(m.s.alertMutes, id)
}

// AddAlertLinkToken stores a token of a channel.
func (m *Store) AddAlertLinkToken(_ context.Context, token domain.AlertLinkToken) error {
	defer m.lock()()

	if _, ok := m.s.linkTokens[token.TokenHash]; ok {
		return errDuplicate
	}

	if _, ok := m.s.alertChannels[token.ChannelID]; !ok {
		return errNoParent
	}

	m.s.linkTokens[token.TokenHash] = linkToken{AlertLinkToken: token}

	return nil
}

// UseAlertLinkToken spends a token of a channel, once.
func (m *Store) UseAlertLinkToken(_ context.Context, tokenHash string, channel uuid.UUID, now time.Time) error {
	defer m.lock()()

	token, ok := m.s.linkTokens[tokenHash]
	if !ok || token.used || token.ChannelID != channel || !token.ExpiresAt.After(now) {
		return domain.ErrNotFound
	}

	token.used = true
	m.s.linkTokens[tokenHash] = token

	return nil
}

// settledAt is when a delivery was sent or, as that is not noted, when it was last to be tried.
func settledAt(delivery domain.AlertDelivery) time.Time {
	if delivery.SentAt != nil {
		return *delivery.SentAt
	}

	return delivery.NextAttemptAt
}

// PruneAlerts removes what was over before a time.
func (m *Store) PruneAlerts(_ context.Context, before time.Time) error {
	defer m.lock()()

	maps.DeleteFunc(m.s.alertDeliveries, func(_ uuid.UUID, v domain.AlertDelivery) bool {
		return v.Status != domain.DeliveryPending && settledAt(v).Before(before)
	})
	maps.DeleteFunc(m.s.alertIncidents, func(_ uuid.UUID, v domain.AlertIncident) bool {
		return v.Status == domain.IncidentResolved && v.ResolvedAt != nil && v.ResolvedAt.Before(before)
	})
	maps.DeleteFunc(m.s.alertMutes, func(_ uuid.UUID, v domain.AlertMute) bool { return v.Until.Before(before) })
	maps.DeleteFunc(m.s.linkTokens, func(_ string, v linkToken) bool { return v.ExpiresAt.Before(before) })

	for id, delivery := range m.s.alertDeliveries {
		if _, ok := m.s.alertIncidents[delivery.IncidentID]; !ok {
			delivery.IncidentID = uuid.Nil
			m.s.alertDeliveries[id] = delivery
		}
	}

	return nil
}
