package alerts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// RuleView is a rule and how what it looks at is doing.
type RuleView struct {
	domain.AlertRule

	Firing  int
	Pending int
}

// Rules lists the rules, the oldest first.
func (s *Service) Rules(ctx context.Context) ([]RuleView, error) {
	rules, err := s.store.AlertRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list rules: %w", err)
	}

	states, err := s.store.AlertStates(ctx)
	if err != nil {
		return nil, fmt.Errorf("list alert states: %w", err)
	}

	views := make([]RuleView, len(rules))

	for i, rule := range rules {
		views[i].AlertRule = rule

		for _, state := range states {
			switch {
			case state.RuleID != rule.ID:
			case state.Phase.Firing():
				views[i].Firing++
			case state.Phase == domain.PhasePending:
				views[i].Pending++
			}
		}
	}

	return views, nil
}

// checkRule returns a rule ready to be stored, if there is what it is about and where it goes.
func (s *Service) checkRule(ctx context.Context, store ports.Store, rule domain.AlertRule) (domain.AlertRule, error) {
	rule, err := rule.Normalize()
	if err != nil {
		return domain.AlertRule{}, err
	}

	if rule.Scope == domain.ScopeSingle && rule.SourceKind != domain.SourceArk {
		if _, err := findSource(ctx, s.registry, store, rule.SourceKind, rule.SourceID); err != nil {
			return domain.AlertRule{}, err
		}
	}

	if rule.ConnectorKind != "" {
		if _, ok := s.registry.Connector(rule.ConnectorKind); !ok {
			return domain.AlertRule{}, domain.Invalid("this version cannot connect to %s", rule.ConnectorKind)
		}
	}

	channels, err := store.AlertChannels(ctx)
	if err != nil {
		return domain.AlertRule{}, fmt.Errorf("list channels: %w", err)
	}

	for _, id := range rule.ChannelIDs {
		if !slices.ContainsFunc(channels, func(channel domain.AlertChannel) bool { return channel.ID == id }) {
			return domain.AlertRule{}, domain.Invalid("one of the channels is not there any more")
		}
	}

	return rule, nil
}

func addRule(ctx context.Context, tx ports.Store, rule domain.AlertRule) error {
	all, err := tx.AlertRules(ctx)
	if err != nil {
		return fmt.Errorf("list rules: %w", err)
	}

	if len(all) >= domain.MaxAlertRules {
		return domain.Invalid("there can be at most %d rules", domain.MaxAlertRules)
	}

	return wrap("store rule", tx.CreateAlertRule(ctx, rule))
}

func auditRule(entry domain.AuditEntry, rule domain.AlertRule) domain.AuditEntry {
	return entry.On(domain.TargetAlertRule, rule.ID.String()).With(map[string]any{
		"name": rule.Name, "type": string(rule.Type), "severity": string(rule.Severity), "enabled": rule.Enabled,
	})
}

// CreateRule stores a new rule.
func (s *Service) CreateRule(
	ctx context.Context, client domain.Client, actor uuid.UUID, rule domain.AlertRule,
) (RuleView, error) {
	now := s.now().UTC()
	rule.ID, rule.StarterKey, rule.CreatedAt, rule.UpdatedAt = uuid.New(), "", now, now
	rule.MutedUntil, rule.MuteUntilRecovered = nil, false

	err := s.locked(ctx, func(tx ports.Store) error {
		var err error
		if rule, err = s.checkRule(ctx, tx, rule); err != nil {
			return err
		}

		if err := addRule(ctx, tx, rule); err != nil {
			return err
		}

		return addAudit(ctx, tx, auditRule(domain.AuditFrom(client, &actor, domain.AuditAlertRuleCreated), rule))
	})
	if err != nil {
		return RuleView{}, err
	}

	s.changed()

	return RuleView{AlertRule: rule}, nil
}

// UpdateRule replaces a rule. If it now looks at something else, or in another way, it begins anew.
func (s *Service) UpdateRule(
	ctx context.Context, client domain.Client, actor uuid.UUID, rule domain.AlertRule,
) (RuleView, error) {
	err := s.locked(ctx, func(tx ports.Store) error {
		before, err := tx.AlertRule(ctx, rule.ID)
		if err != nil {
			return fmt.Errorf("read rule: %w", err)
		}

		if rule, err = s.checkRule(ctx, tx, rule); err != nil {
			return err
		}

		if err := s.replaceRule(ctx, tx, before, &rule); err != nil {
			return err
		}

		return addAudit(ctx, tx, auditRule(domain.AuditFrom(client, &actor, domain.AuditAlertRuleUpdated), rule))
	})
	if err != nil {
		return RuleView{}, err
	}

	s.changed()

	return s.ruleView(ctx, rule.ID)
}

func (s *Service) ruleView(ctx context.Context, id uuid.UUID) (RuleView, error) {
	rules, err := s.Rules(ctx)
	if err != nil {
		return RuleView{}, err
	}

	at := slices.IndexFunc(rules, func(rule RuleView) bool { return rule.ID == id })
	if at < 0 {
		return RuleView{}, domain.ErrNotFound
	}

	return rules[at], nil
}

// replaceRule stores a rule in place of one, which keeps what is not entered.
func (s *Service) replaceRule(ctx context.Context, tx ports.Store, before domain.AlertRule, rule *domain.AlertRule) error {
	rule.ID, rule.CreatedAt, rule.UpdatedAt = before.ID, before.CreatedAt, s.now().UTC()
	rule.StarterKey, rule.MutedUntil, rule.MuteUntilRecovered = before.StarterKey, before.MutedUntil, before.MuteUntilRecovered

	if !rule.SameCondition(before) {
		rule.MuteUntilRecovered = false

		if err := s.closeRule(ctx, tx, rule.ID); err != nil {
			return err
		}
	}

	return wrap("store rule", tx.UpdateAlertRule(ctx, *rule))
}

// closeRule ends what is going on by a rule.
func (s *Service) closeRule(ctx context.Context, tx ports.Store, id uuid.UUID) error {
	states, err := tx.AlertStates(ctx)
	if err != nil {
		return fmt.Errorf("list alert states: %w", err)
	}

	p := &pass{tx: tx, at: s.now().UTC()}

	return p.close(ctx, slices.DeleteFunc(states, func(state domain.AlertState) bool { return state.RuleID != id }))
}

// DeleteRule removes a rule. Its incidents stay.
func (s *Service) DeleteRule(ctx context.Context, client domain.Client, actor, id uuid.UUID) error {
	err := s.locked(ctx, func(tx ports.Store) error {
		rule, err := tx.AlertRule(ctx, id)
		if err != nil {
			return fmt.Errorf("read rule: %w", err)
		}

		if err := s.closeRule(ctx, tx, id); err != nil {
			return err
		}

		if err := tx.DeleteAlertRule(ctx, id); err != nil {
			return fmt.Errorf("delete rule: %w", err)
		}

		return addAudit(ctx, tx, auditRule(domain.AuditFrom(client, &actor, domain.AuditAlertRuleDeleted), rule))
	})
	if err != nil {
		return err
	}

	s.changed()

	return nil
}

// MuteRule mutes a rule for a while or, with a length of 0, until nothing of it is bad any more.
func (s *Service) MuteRule(
	ctx context.Context, client domain.Client, actor, id uuid.UUID, length time.Duration,
) (RuleView, error) {
	if length < 0 || length > domain.MaxMute {
		return RuleView{}, errMuteLength()
	}

	return s.setRuleMute(ctx, domain.AuditFrom(client, &actor, domain.AuditAlertMuted), id, func(tx ports.Store, rule *domain.AlertRule) error {
		if length > 0 {
			until := s.now().UTC().Add(length)
			rule.MutedUntil = &until

			return nil
		}

		states, err := tx.AlertStates(ctx)
		if err != nil {
			return fmt.Errorf("list alert states: %w", err)
		}

		if !slices.ContainsFunc(states, func(state domain.AlertState) bool { return state.RuleID == id && state.Phase != domain.PhaseOK }) {
			return domain.Invalid("nothing is wrong now, so choose for how long to mute it")
		}

		rule.MuteUntilRecovered = true

		return nil
	})
}

// UnmuteRule ends every mute of a rule, and of what it looks at.
func (s *Service) UnmuteRule(ctx context.Context, client domain.Client, actor, id uuid.UUID) (RuleView, error) {
	return s.setRuleMute(ctx, domain.AuditFrom(client, &actor, domain.AuditAlertUnmuted), id, func(tx ports.Store, rule *domain.AlertRule) error {
		rule.MutedUntil, rule.MuteUntilRecovered = nil, false

		states, err := tx.AlertStates(ctx)
		if err != nil {
			return fmt.Errorf("list alert states: %w", err)
		}

		var unmuted []domain.AlertState

		for _, state := range states {
			if state.RuleID == id && (state.MutedUntil != nil || state.MuteUntilRecovered) {
				state.MutedUntil, state.MuteUntilRecovered = nil, false
				unmuted = append(unmuted, state)
			}
		}

		return wrap("store alert states", tx.PutAlertStates(ctx, unmuted))
	})
}

func (s *Service) setRuleMute(
	ctx context.Context, entry domain.AuditEntry, id uuid.UUID, change func(tx ports.Store, rule *domain.AlertRule) error,
) (RuleView, error) {
	err := s.locked(ctx, func(tx ports.Store) error {
		rule, err := tx.AlertRule(ctx, id)
		if err != nil {
			return fmt.Errorf("read rule: %w", err)
		}

		if err := change(tx, &rule); err != nil {
			return err
		}

		if err := tx.UpdateAlertRule(ctx, rule); err != nil {
			return fmt.Errorf("store rule: %w", err)
		}

		return addAudit(ctx, tx, auditRule(entry, rule))
	})
	if err != nil {
		return RuleView{}, err
	}

	s.changed()

	return s.ruleView(ctx, id)
}

// StarterRule is one of the rules that most people want.
type StarterRule struct {
	Key         string
	Description string
	Rule        domain.AlertRule
	// Created says whether it was ever turned on. If so, Rule is as it is stored.
	Created bool
}

func number64(value float64) *float64 { return &value }

// starterPack is the rules that most people want. A rule keeps what someone changed about it.
func starterPack() []StarterRule {
	all := func(kind domain.SourceKind, connector domain.ConnectorKind) domain.AlertRule {
		return domain.AlertRule{Scope: domain.ScopeAllKind, SourceKind: kind, ConnectorKind: connector, Severity: domain.SeverityWarning}
	}
	status := func(rule domain.AlertRule, name, signal string) domain.AlertRule {
		rule.Name, rule.Type, rule.SignalKey, rule.Severity = name, domain.RuleStatus, signal, domain.SeverityCritical

		return rule
	}
	threshold := func(rule domain.AlertRule, name, signal string, op domain.CompareOp, fire, clearAt float64) domain.AlertRule {
		rule.Name, rule.Type, rule.SignalKey = name, domain.RuleThreshold, signal
		rule.Config = domain.AlertRuleConfig{Op: op, FireValue: number64(fire), ClearValue: number64(clearAt)}

		return rule
	}
	ending := func(rule domain.AlertRule, name, signal string) domain.AlertRule {
		rule.Name, rule.Type, rule.SignalKey = name, domain.RuleExpiry, signal

		return rule
	}

	quota := threshold(all(domain.SourceConnector, "cliproxy"), "Proxy quota is low", "quota.remaining_pct", domain.OpBelow, 10, 20)
	// Each provider once, rather than each of its accounts.
	quota.EntityPattern = "provider/*"

	return []StarterRule{
		{
			Key: "bookmark_down", Description: "A bookmarked service does not answer, or answers with a server error.",
			Rule: status(all(domain.SourceBookmark, ""), "Service is down", ""),
		},
		{
			Key: "connector_down", Description: "A connector cannot read from its system.",
			Rule: status(all(domain.SourceConnector, ""), "Connector is down", ""),
		},
		{
			Key: "proxmox_node_offline", Description: "A node of a Proxmox cluster is offline.",
			Rule: status(all(domain.SourceConnector, "proxmox"), "Proxmox node is offline", "node.online"),
		},
		{
			Key: "proxmox_node_mem_high", Description: "A Proxmox node uses more than 90 % of its memory. It is over below 85 %.",
			Rule: threshold(all(domain.SourceConnector, "proxmox"), "Proxmox node is short of memory", "node.mem_pct", domain.OpAbove, 90, 85),
		},
		{
			Key: "proxmox_cluster_disk_high", Description: "The storage of a Proxmox cluster is more than 85 % full. It is over below 80 %.",
			Rule: threshold(all(domain.SourceConnector, "proxmox"), "Proxmox storage fills up", "disk_pct", domain.OpAbove, 85, 80),
		},
		{
			Key: "tls_cert_expiring", Description: "The certificate of a bookmarked service ends within 14 days. Said again 7, 3 and 1 days before.",
			Rule: ending(all(domain.SourceBookmark, ""), "Certificate expires", domain.SignalTLSExpiry),
		},
		{
			Key: "tailscale_key_expiring", Description: "The key of a device on the tailnet ends within 14 days. Said again 7, 3 and 1 days before.",
			Rule: ending(all(domain.SourceConnector, "tailscale"), "Tailscale key expires", "device.key_expiry"),
		},
		{
			Key: "cliproxy_quota_low", Description: "A provider behind the proxy has less than 10 % of its quota left. It is over above 20 %.",
			Rule: quota,
		},
	}
}

// StarterPack lists the rules that most people want, as they are here.
func (s *Service) StarterPack(ctx context.Context) ([]StarterRule, error) {
	rules, err := s.store.AlertRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list rules: %w", err)
	}

	pack := starterPack()

	for i := range pack {
		at := slices.IndexFunc(rules, func(rule domain.AlertRule) bool { return rule.StarterKey == pack[i].Key })
		if at >= 0 {
			pack[i].Rule, pack[i].Created = rules[at], true
		}
	}

	return pack, nil
}

// SetStarter turns one of the starter pack on or off. However often it is asked for, there is one rule.
func (s *Service) SetStarter(ctx context.Context, client domain.Client, actor uuid.UUID, key string, on bool) error {
	pack := starterPack()

	at := slices.IndexFunc(pack, func(starter StarterRule) bool { return starter.Key == key })
	if at < 0 {
		return domain.Invalid("there is no %q in the starter pack", key)
	}

	err := s.locked(ctx, func(tx ports.Store) error {
		rules, err := tx.AlertRules(ctx)
		if err != nil {
			return fmt.Errorf("list rules: %w", err)
		}

		here := slices.IndexFunc(rules, func(rule domain.AlertRule) bool { return rule.StarterKey == key })

		if here >= 0 {
			rule := rules[here]
			if rule.Enabled = on; on == rules[here].Enabled {
				return nil
			}

			if err := s.replaceRule(ctx, tx, rules[here], &rule); err != nil {
				return err
			}

			return addAudit(ctx, tx, auditRule(domain.AuditFrom(client, &actor, domain.AuditAlertRuleUpdated), rule))
		}

		if !on {
			return nil
		}

		rule, err := pack[at].Rule.Normalize()
		if err != nil {
			return errors.Join(errors.New("the starter pack is broken"), err)
		}

		now := s.now().UTC()
		rule.ID, rule.Enabled, rule.StarterKey, rule.CreatedAt, rule.UpdatedAt = uuid.New(), true, key, now, now

		if err := addRule(ctx, tx, rule); err != nil {
			return err
		}

		return addAudit(ctx, tx, auditRule(domain.AuditFrom(client, &actor, domain.AuditAlertRuleCreated), rule))
	})
	if err != nil {
		return err
	}

	s.changed()

	return nil
}
