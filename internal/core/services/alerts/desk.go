package alerts

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// maxFiring is how many incidents that go on are looked at. There can hardly be more.
const maxFiring = 1000

// LinkChat spends a code and links a chat to a channel.
func (s *Service) LinkChat(ctx context.Context, channel uuid.UUID, code string, chat domain.AlertChat) error {
	entry := domain.AuditFrom(domain.Client{}, nil, domain.AuditAlertChannelLinked)

	_, err := s.setChat(ctx, channel, &chat, entry.With(map[string]any{"chat": domain.CleanReason(chat.Name)}), func(tx ports.Store) error {
		if err := tx.UseAlertLinkToken(ctx, hashCode(code), channel, s.now().UTC()); err != nil {
			return fmt.Errorf("use link: %w", err)
		}

		return nil
	})
	if err != nil {
		return err
	}

	// Whatever went wrong before was with another chat.
	return wrap("store channel", s.store.NoteAlertChannel(ctx, channel, "", nil))
}

// Trouble notes why a channel cannot listen. That is apart from how sending goes, which may well work.
func (s *Service) Trouble(_ context.Context, channel uuid.UUID, reason string) {
	s.noting.Lock()

	if reason == "" {
		delete(s.troubles, channel)
	} else {
		s.troubles[channel] = domain.CleanReason(reason)
	}

	s.noting.Unlock()

	s.changed()
}

func (s *Service) trouble(channel uuid.UUID) string {
	s.noting.Lock()
	defer s.noting.Unlock()

	return s.troubles[channel]
}

// forgetTroubles is for the channels of a kind that nobody listens to any more.
func (s *Service) forgetTroubles(channels []domain.AlertChannel, kind string) {
	s.noting.Lock()
	defer s.noting.Unlock()

	for _, channel := range channels {
		if channel.Kind == kind && !channel.Enabled {
			delete(s.troubles, channel.ID)
		}
	}

	maps.DeleteFunc(s.troubles, func(id uuid.UUID, _ string) bool {
		return !slices.ContainsFunc(channels, func(channel domain.AlertChannel) bool { return channel.ID == id })
	})
}

// Overview says how everything is doing.
func (s *Service) Overview(ctx context.Context) (domain.AlertOverview, error) {
	var overview domain.AlertOverview

	connectors, err := s.store.Connectors(ctx)
	if err != nil {
		return overview, fmt.Errorf("list connectors: %w", err)
	}

	for _, connector := range connectors {
		if connector.Enabled {
			overview.Connectors = append(overview.Connectors, domain.SourceSummary{
				Name: connector.Name, Status: connector.LastStatus, Reason: connector.LastError,
			})
		}
	}

	marks, err := s.store.Bookmarks(ctx)
	if err != nil {
		return overview, fmt.Errorf("list bookmarks: %w", err)
	}

	var ids []uuid.UUID

	for _, bookmark := range marks {
		if bookmark.Probe.Type != domain.ProbeNone {
			ids = append(ids, bookmark.ID)
		}
	}

	latest, err := s.store.RecentSnapshots(ctx, domain.SourceBookmark, ids, 1)
	if err != nil {
		return overview, fmt.Errorf("read latest probes: %w", err)
	}

	statuses := map[uuid.UUID]domain.Status{}
	for _, snapshot := range latest {
		statuses[snapshot.SourceID] = snapshot.Status
	}

	for _, bookmark := range marks {
		if bookmark.Probe.Type == domain.ProbeNone {
			continue
		}

		status, ok := statuses[bookmark.ID]
		if !ok {
			status = domain.StatusUnknown
		}

		overview.Bookmarks = append(overview.Bookmarks, domain.SourceSummary{Name: bookmark.Title, Status: status})
	}

	if overview.Firing, err = s.store.CountFiringIncidents(ctx); err != nil {
		return overview, fmt.Errorf("count incidents: %w", err)
	}

	mutes, err := s.Mutes(ctx)
	if err != nil {
		return overview, err
	}

	for _, mute := range mutes {
		if mute.Scope == domain.MuteGlobal {
			until := s.local(ctx, mute.Until)
			overview.MutedUntil = &until
		}
	}

	return overview, nil
}

// Firing lists the incidents that are going on, the newest first.
func (s *Service) Firing(ctx context.Context) ([]domain.AlertIncident, error) {
	return s.Incidents(ctx, domain.IncidentFiring, time.Time{}, maxFiring)
}

// Incidents lists incidents, the newest first.
func (s *Service) Incidents(
	ctx context.Context, status domain.IncidentStatus, before time.Time, limit int,
) ([]domain.AlertIncident, error) {
	incidents, err := s.store.AlertIncidents(ctx, status, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list incidents: %w", err)
	}

	return incidents, nil
}

// IncidentView is an incident and whether it is muted by itself.
type IncidentView struct {
	domain.AlertIncident

	MutedUntil         *time.Time
	MuteUntilRecovered bool
}

// IncidentViews is Incidents for an admin to see.
func (s *Service) IncidentViews(
	ctx context.Context, status domain.IncidentStatus, before time.Time, limit int,
) ([]IncidentView, error) {
	incidents, err := s.Incidents(ctx, status, before, limit)
	if err != nil {
		return nil, err
	}

	states, err := s.store.AlertStates(ctx)
	if err != nil {
		return nil, fmt.Errorf("list alert states: %w", err)
	}

	muted := map[uuid.UUID]domain.AlertState{}

	for _, state := range states {
		if state.IncidentID != uuid.Nil && state.Muted(s.now()) {
			muted[state.IncidentID] = state
		}
	}

	views := make([]IncidentView, len(incidents))
	for i, incident := range incidents {
		state := muted[incident.ID]
		views[i] = IncidentView{AlertIncident: incident, MutedUntil: state.MutedUntil, MuteUntilRecovered: state.MuteUntilRecovered}
	}

	return views, nil
}

// MuteIncidentOf mutes what one incident of a rule is about, and returns the rule.
func (s *Service) MuteIncidentOf(
	ctx context.Context, client domain.Client, actor, rule, id uuid.UUID, length time.Duration,
) (RuleView, error) {
	incident, err := s.store.AlertIncident(ctx, id)
	if err != nil {
		return RuleView{}, fmt.Errorf("read incident: %w", err)
	}

	if incident.RuleID != rule {
		return RuleView{}, domain.ErrNotFound
	}

	if _, err := s.muteIncident(ctx, domain.AuditFrom(client, &actor, domain.AuditAlertMuted), inMessage{}, id, length); err != nil {
		return RuleView{}, err
	}

	return s.ruleView(ctx, rule)
}

// CountFiring is how many incidents are going on.
func (s *Service) CountFiring(ctx context.Context) (int, error) {
	count, err := s.store.CountFiringIncidents(ctx)

	return count, wrap("count incidents", err)
}

// MuteAll mutes everything for a while, in place of what was muted before.
func (s *Service) MuteAll(ctx context.Context, length time.Duration) (time.Time, error) {
	mute, err := s.AddMute(ctx, domain.AuditFrom(domain.Client{}, nil, domain.AuditAlertMuted), domain.AlertMute{Scope: domain.MuteGlobal}, length)

	return s.local(ctx, mute.Until), err
}

// local is a time as whoever set the quiet hours reads it.
func (s *Service) local(ctx context.Context, at time.Time) time.Time {
	record, err := readSettings(ctx, s.store.Setting)
	if err != nil {
		return at
	}

	zone, err := time.LoadLocation(record.QuietTimezone)
	if err != nil {
		return at
	}

	return at.In(zone)
}

// UnmuteAll ends what MuteAll began.
func (s *Service) UnmuteAll(ctx context.Context) error {
	return s.EndGlobalMute(ctx, domain.AuditFrom(domain.Client{}, nil, domain.AuditAlertUnmuted))
}

// MuteIncident mutes what an incident is about, and what else was in the same message.
func (s *Service) MuteIncident(
	ctx context.Context, channel, incident uuid.UUID, message domain.AlertRefs, length time.Duration,
) (int, error) {
	about := inMessage{channel: channel, message: message}

	return s.muteIncident(ctx, domain.AuditFrom(domain.Client{}, nil, domain.AuditAlertMuted), about, incident, length)
}

// inMessage names a message of a channel. If it is empty, a mute is about one incident alone.
type inMessage struct {
	channel uuid.UUID
	message domain.AlertRefs
}

// muteIncident is MuteIncident with who did it, as the start of an entry for the audit log. A length of 0
// is until it is over.
func (s *Service) muteIncident(
	ctx context.Context, entry domain.AuditEntry, about inMessage, id uuid.UUID, length time.Duration,
) (muted int, err error) {
	if length < 0 || length > domain.MaxMute {
		return 0, errMuteLength()
	}

	err = s.locked(ctx, func(tx ports.Store) error {
		muted = 0

		incident, err := tx.AlertIncident(ctx, id)
		if err != nil {
			return fmt.Errorf("read incident: %w", err)
		}

		if incident.SourceKind == domain.SourceArk {
			muted, err = s.muteEvent(ctx, tx, incident, length)
		} else {
			muted, err = s.muteStates(ctx, tx, incident, about, length)
		}

		if err != nil {
			return err
		}

		if muted == 0 {
			return domain.ErrNotFound
		}

		return addAudit(ctx, tx, entry.On(domain.TargetAlertIncident, id.String()).With(map[string]any{
			"summary": incident.Summary, "for": lengthText(length), "count": muted,
		}))
	})
	if err != nil {
		return 0, err
	}

	s.changed()

	return muted, nil
}

func lengthText(length time.Duration) string {
	if length == 0 {
		return "until recovered"
	}

	return length.String()
}

// muteEvent mutes the rule for something that happened, as there is nothing that goes on.
func (s *Service) muteEvent(ctx context.Context, tx ports.Store, incident domain.AlertIncident, length time.Duration) (int, error) {
	if incident.RuleID == uuid.Nil || length == 0 {
		return 0, nil
	}

	rule, err := tx.AlertRule(ctx, incident.RuleID)
	if err != nil {
		return 0, fmt.Errorf("read rule: %w", err)
	}

	until := s.now().UTC().Add(length)
	rule.MutedUntil = &until

	return 1, wrap("store rule", tx.UpdateAlertRule(ctx, rule))
}

func (s *Service) muteStates(
	ctx context.Context, tx ports.Store, incident domain.AlertIncident, from inMessage, length time.Duration,
) (int, error) {
	about := map[uuid.UUID]bool{incident.ID: true}

	if len(from.message) > 0 {
		name := nameOf(from.message)

		firing, err := tx.AlertIncidents(ctx, domain.IncidentFiring, time.Time{}, maxFiring)
		if err != nil {
			return 0, fmt.Errorf("list incidents: %w", err)
		}

		for _, other := range firing {
			if slices.Contains(messagesOf(other.Refs[from.channel.String()]), name) {
				about[other.ID] = true
			}
		}
	}

	states, err := tx.AlertStates(ctx)
	if err != nil {
		return 0, fmt.Errorf("list alert states: %w", err)
	}

	var (
		muted []domain.AlertState
		until = s.now().UTC().Add(length)
	)

	for _, state := range states {
		if state.IncidentID == uuid.Nil || !about[state.IncidentID] {
			continue
		}

		if length == 0 {
			state.MuteUntilRecovered = true
		} else {
			state.MutedUntil = &until
		}

		muted = append(muted, state)
	}

	return len(muted), wrap("store alert states", tx.PutAlertStates(ctx, muted))
}
