package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres/sqlcgen"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// alertsLock is another of the advisory locks.
const alertsLock = 0x61726b5f616c7274

// LockAlerts waits for its turn and keeps it until the transaction ends.
func (s *Store) LockAlerts(ctx context.Context) error { return s.queries.TakeLock(ctx, alertsLock) }

// AlertChannels lists the channels, the oldest first.
func (s *Store) AlertChannels(ctx context.Context) ([]domain.AlertChannel, error) {
	return all(toAlertChannel)(s.queries.ListAlertChannels(ctx))
}

// AlertChannel finds a channel by its ID.
func (s *Store) AlertChannel(ctx context.Context, id uuid.UUID) (domain.AlertChannel, error) {
	return found(toAlertChannel)(s.queries.GetAlertChannel(ctx, id))
}

// CreateAlertChannel stores a new channel.
func (s *Store) CreateAlertChannel(ctx context.Context, c domain.AlertChannel) error {
	return s.queries.CreateAlertChannel(ctx, sqlcgen.CreateAlertChannelParams{
		ID:           c.ID,
		Kind:         c.Kind,
		Name:         c.Name,
		Enabled:      c.Enabled,
		Config:       object(c.Config),
		SealedSecret: c.SealedSecret,
		LastError:    c.LastError,
		LastSentAt:   c.LastSentAt,
		CreatedAt:    c.CreatedAt,
		UpdatedAt:    c.UpdatedAt,
	})
}

// UpdateAlertChannel replaces everything but the kind, when it was created, and how sending went.
func (s *Store) UpdateAlertChannel(ctx context.Context, c domain.AlertChannel) error {
	return changed(s.queries.UpdateAlertChannel(ctx, sqlcgen.UpdateAlertChannelParams{
		ID:           c.ID,
		Name:         c.Name,
		Enabled:      c.Enabled,
		Config:       object(c.Config),
		SealedSecret: c.SealedSecret,
		UpdatedAt:    c.UpdatedAt,
	}))
}

// NoteAlertChannel notes how sending went.
func (s *Store) NoteAlertChannel(ctx context.Context, id uuid.UUID, lastError string, sentAt *time.Time) error {
	return changed(s.queries.NoteAlertChannel(ctx, sqlcgen.NoteAlertChannelParams{
		ID: id, LastError: lastError, SentAt: sentAt,
	}))
}

// DeleteAlertChannel removes a channel, its deliveries and its link tokens.
func (s *Store) DeleteAlertChannel(ctx context.Context, id uuid.UUID) error {
	return changed(s.queries.DeleteAlertChannel(ctx, id))
}

// AlertRules lists the rules, the oldest first.
func (s *Store) AlertRules(ctx context.Context) ([]domain.AlertRule, error) {
	return decodeAll(toAlertRule)(s.queries.ListAlertRules(ctx))
}

// AlertRule finds a rule by its ID.
func (s *Store) AlertRule(ctx context.Context, id uuid.UUID) (domain.AlertRule, error) {
	return decode(toAlertRule)(s.queries.GetAlertRule(ctx, id))
}

// CreateAlertRule stores a new rule.
func (s *Store) CreateAlertRule(ctx context.Context, r domain.AlertRule) error {
	config, err := json.Marshal(r.Config)
	if err != nil {
		return fmt.Errorf("encode alert rule: %w", err)
	}

	return s.queries.CreateAlertRule(ctx, sqlcgen.CreateAlertRuleParams{
		ID:                 r.ID,
		Name:               r.Name,
		Enabled:            r.Enabled,
		Severity:           string(r.Severity),
		RuleType:           string(r.Type),
		TargetScope:        string(r.Scope),
		SourceKind:         string(r.SourceKind),
		ConnectorKind:      string(r.ConnectorKind),
		SourceID:           optionalID(r.SourceID),
		SignalKey:          r.SignalKey,
		EntityPattern:      r.EntityPattern,
		Config:             config,
		ChannelIds:         append([]uuid.UUID{}, r.ChannelIDs...),
		StarterKey:         r.StarterKey,
		MutedUntil:         r.MutedUntil,
		MuteUntilRecovered: r.MuteUntilRecovered,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
	})
}

// UpdateAlertRule replaces everything but when it was created.
func (s *Store) UpdateAlertRule(ctx context.Context, r domain.AlertRule) error {
	config, err := json.Marshal(r.Config)
	if err != nil {
		return fmt.Errorf("encode alert rule: %w", err)
	}

	return changed(s.queries.UpdateAlertRule(ctx, sqlcgen.UpdateAlertRuleParams{
		ID:                 r.ID,
		Name:               r.Name,
		Enabled:            r.Enabled,
		Severity:           string(r.Severity),
		RuleType:           string(r.Type),
		TargetScope:        string(r.Scope),
		SourceKind:         string(r.SourceKind),
		ConnectorKind:      string(r.ConnectorKind),
		SourceID:           optionalID(r.SourceID),
		SignalKey:          r.SignalKey,
		EntityPattern:      r.EntityPattern,
		Config:             config,
		ChannelIds:         append([]uuid.UUID{}, r.ChannelIDs...),
		StarterKey:         r.StarterKey,
		MutedUntil:         r.MutedUntil,
		MuteUntilRecovered: r.MuteUntilRecovered,
		UpdatedAt:          r.UpdatedAt,
	}))
}

// DeleteAlertRule removes a rule and its states. Its incidents stay.
func (s *Store) DeleteAlertRule(ctx context.Context, id uuid.UUID) error {
	return changed(s.queries.DeleteAlertRule(ctx, id))
}

// AlertStates lists the states by rule, source and entity.
func (s *Store) AlertStates(ctx context.Context) ([]domain.AlertState, error) {
	return all(toAlertState)(s.queries.ListAlertStates(ctx))
}

// AlertStatesOf lists the states about one source.
func (s *Store) AlertStatesOf(ctx context.Context, kind domain.SourceKind, id uuid.UUID) ([]domain.AlertState, error) {
	return all(toAlertState)(s.queries.ListAlertStatesOf(ctx, sqlcgen.ListAlertStatesOfParams{
		SourceKind: string(kind), SourceID: id,
	}))
}

// PutAlertStates stores each state in place of the one that is about the same.
func (s *Store) PutAlertStates(ctx context.Context, states []domain.AlertState) error {
	if len(states) == 0 {
		return nil
	}

	params := make([]sqlcgen.PutAlertStateParams, len(states))

	for i, state := range states {
		params[i] = sqlcgen.PutAlertStateParams{
			RuleID:             state.RuleID,
			SourceKind:         string(state.SourceKind),
			SourceID:           state.SourceID,
			Entity:             state.Entity,
			State:              string(state.Phase),
			FirstBadAt:         state.FirstBadAt,
			LastEvalAt:         state.LastEvalAt,
			BadSamples:         int32(state.BadSamples), //nolint:gosec // G115: one every few seconds, for as long as it is bad.
			LastValue:          optionalFloat(state.LastValue),
			LastLabel:          state.LastLabel,
			LastReason:         state.LastReason,
			ActiveIncidentID:   optionalID(state.IncidentID),
			MutedUntil:         state.MutedUntil,
			MuteUntilRecovered: state.MuteUntilRecovered,
			LastNotifiedAt:     state.LastNotifiedAt,
			LastExpiryBucket:   int32(state.ExpiryBucket), //nolint:gosec // G115: a number of days, at most a year.
		}
	}

	return finish(s.queries.PutAlertState(ctx, params))
}

// DeleteAlertStates removes the states that are about the same as those given.
func (s *Store) DeleteAlertStates(ctx context.Context, states []domain.AlertState) error {
	if len(states) == 0 {
		return nil
	}

	params := make([]sqlcgen.DeleteAlertStateParams, len(states))

	for i, state := range states {
		params[i] = sqlcgen.DeleteAlertStateParams{
			RuleID: state.RuleID, SourceKind: string(state.SourceKind), SourceID: state.SourceID, Entity: state.Entity,
		}
	}

	return finish(s.queries.DeleteAlertState(ctx, params))
}

// AlertIncident finds an incident by its ID.
func (s *Store) AlertIncident(ctx context.Context, id uuid.UUID) (domain.AlertIncident, error) {
	return decode(toAlertIncident)(s.queries.GetAlertIncident(ctx, id))
}

// AlertIncidents lists the incidents that began before a time, the newest first.
func (s *Store) AlertIncidents(
	ctx context.Context, status domain.IncidentStatus, before time.Time, limit int,
) ([]domain.AlertIncident, error) {
	params := sqlcgen.ListAlertIncidentsParams{
		Status: string(status), MaxRows: int32(limit), //nolint:gosec // G115: the size of a page.
	}

	if !before.IsZero() {
		params.Before = &before
	}

	return decodeAll(toAlertIncident)(s.queries.ListAlertIncidents(ctx, params))
}

// CountFiringIncidents says how many incidents are going on.
func (s *Store) CountFiringIncidents(ctx context.Context) (int, error) {
	count, err := s.queries.CountAlertIncidents(ctx, string(domain.IncidentFiring))

	return int(count), err
}

// CreateAlertIncident stores a new incident.
func (s *Store) CreateAlertIncident(ctx context.Context, i domain.AlertIncident) error {
	refs := []byte("{}")

	if len(i.Refs) > 0 {
		var err error
		if refs, err = json.Marshal(i.Refs); err != nil {
			return fmt.Errorf("encode alert refs: %w", err)
		}
	}

	return s.queries.CreateAlertIncident(ctx, sqlcgen.CreateAlertIncidentParams{
		ID:           i.ID,
		RuleID:       optionalID(i.RuleID),
		RuleName:     i.RuleName,
		Severity:     string(i.Severity),
		SourceKind:   string(i.SourceKind),
		SourceID:     optionalID(i.SourceID),
		SourceName:   i.SourceName,
		Entity:       i.Entity,
		EntityLabel:  i.EntityLabel,
		Status:       string(i.Status),
		Summary:      i.Summary,
		Detail:       i.Detail,
		StartedAt:    i.StartedAt,
		ResolvedAt:   i.ResolvedAt,
		ExternalRefs: refs,
	})
}

// UpdateAlertIncident replaces the status, the summary, the detail and when it was resolved.
func (s *Store) UpdateAlertIncident(ctx context.Context, i domain.AlertIncident) error {
	return changed(s.queries.UpdateAlertIncident(ctx, sqlcgen.UpdateAlertIncidentParams{
		ID: i.ID, Status: string(i.Status), Summary: i.Summary, Detail: i.Detail, ResolvedAt: i.ResolvedAt,
	}))
}

// SetAlertRefs stores what one channel said about its message on an incident.
func (s *Store) SetAlertRefs(ctx context.Context, incident, channel uuid.UUID, refs domain.AlertRefs) error {
	if refs == nil {
		refs = domain.AlertRefs{}
	}

	raw, err := json.Marshal(refs)
	if err != nil {
		return fmt.Errorf("encode alert refs: %w", err)
	}

	return changed(s.queries.SetAlertRefs(ctx, sqlcgen.SetAlertRefsParams{
		ID: incident, ChannelID: channel.String(), Refs: raw,
	}))
}

// AddAlertDeliveries stores what is to be sent, all of it or nothing.
func (s *Store) AddAlertDeliveries(ctx context.Context, deliveries []domain.AlertDelivery) error {
	if len(deliveries) == 0 {
		return nil
	}

	params := make([]sqlcgen.AddAlertDeliveryParams, len(deliveries))

	for i, delivery := range deliveries {
		payload, err := json.Marshal(delivery.Item)
		if err != nil {
			return fmt.Errorf("encode alert delivery: %w", err)
		}

		params[i] = sqlcgen.AddAlertDeliveryParams{
			ID:            delivery.ID,
			IncidentID:    optionalID(delivery.IncidentID),
			ChannelID:     delivery.ChannelID,
			EventType:     string(delivery.Event),
			Severity:      string(delivery.Severity),
			GroupKey:      delivery.GroupKey,
			Payload:       payload,
			Status:        string(delivery.Status),
			Attempts:      int32(delivery.Attempts), //nolint:gosec // G115: it is given up after a few.
			NextAttemptAt: delivery.NextAttemptAt,
			LastError:     delivery.LastError,
			CreatedAt:     delivery.CreatedAt,
			SentAt:        delivery.SentAt,
		}
	}

	return finish(s.queries.AddAlertDelivery(ctx, params))
}

// PendingAlertDeliveries lists what is still to be sent, what has to wait last.
func (s *Store) PendingAlertDeliveries(ctx context.Context, limit int) ([]domain.AlertDelivery, error) {
	//nolint:gosec // G115: as many as are sent at once.
	return decodeAll(toAlertDelivery)(s.queries.ListPendingAlertDeliveries(ctx, int32(limit)))
}

// AlertDeliveriesOf lists everything about an incident, the oldest first.
func (s *Store) AlertDeliveriesOf(ctx context.Context, incident uuid.UUID) ([]domain.AlertDelivery, error) {
	return decodeAll(toAlertDelivery)(s.queries.ListAlertDeliveriesOf(ctx, incident))
}

// UpdateAlertDeliveries notes how far the deliveries got.
func (s *Store) UpdateAlertDeliveries(ctx context.Context, deliveries []domain.AlertDelivery) error {
	if len(deliveries) == 0 {
		return nil
	}

	params := make([]sqlcgen.UpdateAlertDeliveryParams, len(deliveries))

	for i, delivery := range deliveries {
		params[i] = sqlcgen.UpdateAlertDeliveryParams{
			ID:            delivery.ID,
			GroupKey:      delivery.GroupKey,
			Status:        string(delivery.Status),
			Attempts:      int32(delivery.Attempts), //nolint:gosec // G115: it is given up after a few.
			NextAttemptAt: delivery.NextAttemptAt,
			LastError:     delivery.LastError,
			SentAt:        delivery.SentAt,
		}
	}

	return finish(s.queries.UpdateAlertDelivery(ctx, params))
}

// AlertMutes lists the mutes that have not ended, the first to end first.
func (s *Store) AlertMutes(ctx context.Context, now time.Time) ([]domain.AlertMute, error) {
	return all(toAlertMute)(s.queries.ListAlertMutes(ctx, now))
}

// AddAlertMute stores a new mute.
func (s *Store) AddAlertMute(ctx context.Context, m domain.AlertMute) error {
	return s.queries.AddAlertMute(ctx, sqlcgen.AddAlertMuteParams{
		ID:         m.ID,
		Scope:      string(m.Scope),
		SourceKind: string(m.SourceKind),
		SourceID:   optionalID(m.SourceID),
		UntilAt:    m.Until,
		CreatedAt:  m.CreatedAt,
	})
}

// DeleteAlertMute removes a mute.
func (s *Store) DeleteAlertMute(ctx context.Context, id uuid.UUID) error {
	return changed(s.queries.DeleteAlertMute(ctx, id))
}

// AddAlertLinkToken stores a token of a channel.
func (s *Store) AddAlertLinkToken(ctx context.Context, token domain.AlertLinkToken) error {
	return s.queries.AddAlertLinkToken(ctx, sqlcgen.AddAlertLinkTokenParams(token))
}

// UseAlertLinkToken spends a token of a channel, once.
func (s *Store) UseAlertLinkToken(ctx context.Context, tokenHash string, channel uuid.UUID, now time.Time) error {
	return changed(s.queries.UseAlertLinkToken(ctx, sqlcgen.UseAlertLinkTokenParams{
		TokenHash: tokenHash, ChannelID: channel, Now: now,
	}))
}

// PruneAlerts removes what was over before a time.
func (s *Store) PruneAlerts(ctx context.Context, before time.Time) error {
	// One after the other, as a transaction that has failed takes no more statements.
	for _, remove := range []func(context.Context, time.Time) error{
		s.queries.DeleteSettledAlertDeliveries, s.queries.DeleteResolvedAlertIncidents,
		s.queries.DeleteEndedAlertMutes, s.queries.DeleteExpiredAlertLinkTokens,
	} {
		if err := remove(ctx, before); err != nil {
			return err
		}
	}

	return nil
}

// finish waits for all the statements of a batch, and returns the first error. They are one
// transaction, so if one fails, none of them has done anything.
func finish(batch interface {
	Exec(each func(int, error))
	Close() error
}) error {
	var first error

	batch.Exec(func(_ int, err error) {
		if first == nil {
			first = err
		}
	})

	if first != nil {
		return first
	}

	// It is closed already, but only this says whether that went well.
	return batch.Close()
}

// decode is found for a row with JSON in it.
func decode[Row, T any](convert func(Row) (T, error)) func(Row, error) (T, error) {
	return func(row Row, err error) (T, error) {
		if err != nil {
			var none T

			return none, notFound(err)
		}

		return convert(row)
	}
}

// decodeAll is all for rows with JSON in them.
func decodeAll[Row, T any](convert func(Row) (T, error)) func([]Row, error) ([]T, error) {
	return func(rows []Row, err error) ([]T, error) {
		if err != nil {
			return nil, err
		}

		out := make([]T, len(rows))

		for i, row := range rows {
			if out[i], err = convert(row); err != nil {
				return nil, err
			}
		}

		return out, nil
	}
}

func object(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}

	return raw
}

// idOrNil is the opposite of optionalID.
func idOrNil(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}

	return *id
}

func optionalFloat(value *float64) pgtype.Float8 {
	if value == nil {
		return pgtype.Float8{}
	}

	return pgtype.Float8{Float64: *value, Valid: true}
}

func toAlertChannel(row sqlcgen.AlertChannel) domain.AlertChannel { return domain.AlertChannel(row) }

func toAlertRule(row sqlcgen.AlertRule) (domain.AlertRule, error) {
	rule := domain.AlertRule{
		ID:                 row.ID,
		Name:               row.Name,
		Enabled:            row.Enabled,
		Severity:           domain.AlertSeverity(row.Severity),
		Type:               domain.AlertRuleType(row.RuleType),
		Scope:              domain.AlertScope(row.TargetScope),
		SourceKind:         domain.SourceKind(row.SourceKind),
		ConnectorKind:      domain.ConnectorKind(row.ConnectorKind),
		SourceID:           idOrNil(row.SourceID),
		SignalKey:          row.SignalKey,
		EntityPattern:      row.EntityPattern,
		ChannelIDs:         row.ChannelIds,
		StarterKey:         row.StarterKey,
		MutedUntil:         row.MutedUntil,
		MuteUntilRecovered: row.MuteUntilRecovered,
		CreatedAt:          row.CreatedAt,
		UpdatedAt:          row.UpdatedAt,
	}

	if err := json.Unmarshal(row.Config, &rule.Config); err != nil {
		return domain.AlertRule{}, fmt.Errorf("decode alert rule: %w", err)
	}

	return rule, nil
}

func toAlertState(row sqlcgen.AlertState) domain.AlertState {
	state := domain.AlertState{
		RuleID:             row.RuleID,
		SourceKind:         domain.SourceKind(row.SourceKind),
		SourceID:           row.SourceID,
		Entity:             row.Entity,
		Phase:              domain.AlertPhase(row.State),
		FirstBadAt:         row.FirstBadAt,
		LastEvalAt:         row.LastEvalAt,
		BadSamples:         int(row.BadSamples),
		LastLabel:          row.LastLabel,
		LastReason:         row.LastReason,
		IncidentID:         idOrNil(row.ActiveIncidentID),
		MutedUntil:         row.MutedUntil,
		MuteUntilRecovered: row.MuteUntilRecovered,
		LastNotifiedAt:     row.LastNotifiedAt,
		ExpiryBucket:       int(row.LastExpiryBucket),
	}

	if row.LastValue.Valid {
		state.LastValue = &row.LastValue.Float64
	}

	return state
}

func toAlertIncident(row sqlcgen.AlertIncident) (domain.AlertIncident, error) {
	incident := domain.AlertIncident{
		ID:          row.ID,
		RuleID:      idOrNil(row.RuleID),
		RuleName:    row.RuleName,
		Severity:    domain.AlertSeverity(row.Severity),
		SourceKind:  domain.SourceKind(row.SourceKind),
		SourceID:    idOrNil(row.SourceID),
		SourceName:  row.SourceName,
		Entity:      row.Entity,
		EntityLabel: row.EntityLabel,
		Status:      domain.IncidentStatus(row.Status),
		Summary:     row.Summary,
		Detail:      row.Detail,
		StartedAt:   row.StartedAt,
		ResolvedAt:  row.ResolvedAt,
	}

	if err := json.Unmarshal(row.ExternalRefs, &incident.Refs); err != nil {
		return domain.AlertIncident{}, fmt.Errorf("decode alert refs: %w", err)
	}

	return incident, nil
}

func toAlertDelivery(row sqlcgen.AlertDelivery) (domain.AlertDelivery, error) {
	delivery := domain.AlertDelivery{
		ID:            row.ID,
		IncidentID:    idOrNil(row.IncidentID),
		ChannelID:     row.ChannelID,
		Event:         domain.AlertEvent(row.EventType),
		Severity:      domain.AlertSeverity(row.Severity),
		GroupKey:      row.GroupKey,
		Status:        domain.DeliveryStatus(row.Status),
		Attempts:      int(row.Attempts),
		NextAttemptAt: row.NextAttemptAt,
		LastError:     row.LastError,
		CreatedAt:     row.CreatedAt,
		SentAt:        row.SentAt,
	}

	if err := json.Unmarshal(row.Payload, &delivery.Item); err != nil {
		return domain.AlertDelivery{}, fmt.Errorf("decode alert delivery: %w", err)
	}

	return delivery, nil
}

func toAlertMute(row sqlcgen.AlertMute) domain.AlertMute {
	return domain.AlertMute{
		ID:         row.ID,
		Scope:      domain.MuteScope(row.Scope),
		SourceKind: domain.SourceKind(row.SourceKind),
		SourceID:   idOrNil(row.SourceID),
		Until:      row.UntilAt,
		CreatedAt:  row.CreatedAt,
	}
}
