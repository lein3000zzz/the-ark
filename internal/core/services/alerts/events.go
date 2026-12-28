package alerts

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const arkName = "The Ark"

// Raise tells of something that happened to The Ark, if a rule asks for it. Nobody waits for that.
func (s *Service) Raise(ctx context.Context, event domain.ArkEvent) {
	s.life.begin(ctx, func(ctx context.Context) {
		// It has happened, so it is stored even if the server ends now.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
		defer cancel()

		if err := s.raise(ctx, event); err != nil {
			s.log.Error(ctx, "cannot tell of an event", "event", event.Kind, logging.Err(err))
		}
	})
}

func (s *Service) raise(ctx context.Context, event domain.ArkEvent) error {
	event.Summary, event.Detail = domain.CleanReason(event.Summary), domain.CleanReason(event.Detail)

	asks := func(rule domain.AlertRule) bool {
		return rule.Enabled && rule.Type == domain.RuleArkEvent && rule.SignalKey == event.Kind
	}

	rules, err := s.store.AlertRules(ctx)
	if err != nil {
		return fmt.Errorf("list rules: %w", err)
	}

	if !slices.ContainsFunc(rules, asks) {
		return nil
	}

	var done func()

	err = s.locked(ctx, func(tx ports.Store) error {
		if rules, err = tx.AlertRules(ctx); err != nil {
			return fmt.Errorf("list rules: %w", err)
		}

		p, err := s.newPass(ctx, tx, s.now().UTC())
		if err != nil {
			return err
		}

		for _, rule := range rules {
			if !asks(rule) {
				continue
			}

			if err := s.happened(ctx, p, rule, event); err != nil {
				return err
			}
		}

		done = s.after(ctx, p, source{})

		return p.store(ctx)
	})
	if err != nil {
		return err
	}

	done()

	return nil
}

// happened makes an incident of an event, which is over as soon as it began.
func (s *Service) happened(ctx context.Context, p *pass, rule domain.AlertRule, event domain.ArkEvent) error {
	at := event.At.UTC()
	if event.At.IsZero() {
		at = p.at
	}

	incident := domain.AlertIncident{
		ID: uuid.New(), RuleID: rule.ID, RuleName: rule.Name, Severity: rule.Severity, SourceKind: domain.SourceArk,
		SourceName: arkName, Status: domain.IncidentResolved, Summary: event.Summary, Detail: event.Detail,
		StartedAt: at, ResolvedAt: &at,
	}

	if err := p.tx.CreateAlertIncident(ctx, incident); err != nil {
		return fmt.Errorf("store incident: %w", err)
	}

	state := newState(rule, source{kind: domain.SourceArk}, "")
	state.LastEvalAt, state.LastReason = p.at, event.Summary

	if !p.muted(rule, state) {
		item := itemOf(incident, arkName)
		item.Instant, item.ResolvedAt = true, nil

		if s.tell(p, rule, domain.AlertFire, item) {
			state.LastNotifiedAt = &p.at
		}
	}

	p.put, p.changed = append(p.put, state), true

	return nil
}
