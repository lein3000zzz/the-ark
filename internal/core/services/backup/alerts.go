package backup

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
)

// alertSection has no field for the address of the heartbeat, which whoever has it could call.
type alertSection struct {
	QuietHours *quietSection       `yaml:"quiet_hours,omitempty"`
	Heartbeat  *heartbeatSection   `yaml:"heartbeat,omitempty"`
	Channels   []alertChannelEntry `yaml:"channels,omitempty"`
	Rules      []alertRuleEntry    `yaml:"rules,omitempty"`
}

type quietSection struct {
	Enabled  bool   `yaml:"enabled"`
	Start    string `yaml:"start"`
	End      string `yaml:"end"`
	Timezone string `yaml:"timezone"`
}

type heartbeatSection struct {
	Enabled     bool `yaml:"enabled"`
	IntervalSec int  `yaml:"interval_sec,omitempty"`
}

// alertChannelEntry has no field for credentials or for the chat that is linked, not even for whether
// there are any.
type alertChannelEntry struct {
	ID      string         `yaml:"id,omitempty"`
	Kind    string         `yaml:"kind"`
	Name    string         `yaml:"name"`
	Enabled *bool          `yaml:"enabled,omitempty"`
	Config  map[string]any `yaml:"config,omitempty"`
}

type alertRuleEntry struct {
	ID            string              `yaml:"id,omitempty"`
	Name          string              `yaml:"name"`
	Enabled       *bool               `yaml:"enabled,omitempty"`
	Severity      string              `yaml:"severity"`
	Type          string              `yaml:"type"`
	Scope         string              `yaml:"scope,omitempty"`
	SourceKind    string              `yaml:"source_kind"`
	ConnectorKind string              `yaml:"connector_kind,omitempty"`
	SourceID      string              `yaml:"source_id,omitempty"`
	Signal        string              `yaml:"signal,omitempty"`
	Entity        string              `yaml:"entity,omitempty"`
	Config        *alertConfigSection `yaml:"config,omitempty"`
	// Channels are the IDs of those in the file, or of those that are here.
	Channels []string `yaml:"channels,omitempty"`
	Starter  string   `yaml:"starter,omitempty"`
}

type alertConfigSection struct {
	HoldSeconds   *int     `yaml:"hold_seconds,omitempty"`
	MinSamples    *int     `yaml:"min_samples,omitempty"`
	Statuses      []string `yaml:"statuses,omitempty,flow"`
	Op            string   `yaml:"op,omitempty"`
	FireValue     *float64 `yaml:"fire_value,omitempty"`
	ClearValue    *float64 `yaml:"clear_value,omitempty"`
	Days          *int     `yaml:"days,omitempty"`
	RenotifyHours *int     `yaml:"renotify_hours,omitempty"`
}

func (s *Service) addAlerts(ctx context.Context, doc *document) error {
	if s.alerts == nil {
		return nil
	}

	file, err := s.alerts.Export(ctx)
	if err != nil {
		return err
	}

	section := alertSection{}

	if file.QuietHours != nil {
		quiet := quietSection(*file.QuietHours)
		section.QuietHours = &quiet
	}

	if file.Heartbeat != nil {
		heartbeat := heartbeatSection(*file.Heartbeat)
		section.Heartbeat = &heartbeat
	}

	for _, channel := range file.Channels {
		config, err := toYAML(channel.Config)
		if err != nil {
			return fmt.Errorf("read alert channel: %w", err)
		}

		section.Channels = append(section.Channels, alertChannelEntry{
			ID: channel.ID.String(), Kind: channel.Kind, Name: channel.Name, Enabled: &channel.Enabled, Config: config,
		})
	}

	for _, rule := range file.Rules {
		section.Rules = append(section.Rules, fromRule(rule))
	}

	if section.QuietHours != nil || section.Channels != nil || section.Rules != nil {
		doc.Alerts = &section
	}

	return nil
}

func fromRule(rule domain.AlertRule) alertRuleEntry {
	entry := alertRuleEntry{
		ID: rule.ID.String(), Name: rule.Name, Enabled: &rule.Enabled, Severity: string(rule.Severity), Type: string(rule.Type),
		Scope: string(rule.Scope), SourceKind: string(rule.SourceKind), ConnectorKind: string(rule.ConnectorKind),
		Signal: rule.SignalKey, Entity: rule.EntityPattern, Starter: rule.StarterKey,
	}

	if rule.SourceID != uuid.Nil {
		entry.SourceID = rule.SourceID.String()
	}

	for _, id := range rule.ChannelIDs {
		entry.Channels = append(entry.Channels, id.String())
	}

	config := alertConfigSection{
		HoldSeconds: rule.Config.HoldSeconds, MinSamples: rule.Config.MinSamples, Op: string(rule.Config.Op),
		FireValue: rule.Config.FireValue, ClearValue: rule.Config.ClearValue, Days: rule.Config.Days,
		RenotifyHours: rule.Config.RenotifyHours,
	}

	for _, status := range rule.Config.Statuses {
		config.Statuses = append(config.Statuses, string(status))
	}

	entry.Config = &config

	return entry
}

// importAlerts comes after everything that a rule can be about.
func (s *Service) importAlerts(
	ctx context.Context, tx ports.Store, section alertSection, connectors map[uuid.UUID]uuid.UUID, result *Imported, details map[string]any,
) error {
	if s.alerts == nil {
		return domain.Invalid("this version cannot import alerts")
	}

	file, err := section.file()
	if err != nil {
		return err
	}

	if result.IncompleteChannels, err = s.alerts.Merge(ctx, tx, file, connectors); err != nil {
		return err
	}

	result.Sections = append(result.Sections, "alerts")
	details["alert_channels"], details["alert_rules"] = len(file.Channels), len(file.Rules)

	return nil
}

func (a alertSection) file() (alerts.File, error) {
	var file alerts.File

	if a.QuietHours != nil {
		quiet := domain.QuietHours(*a.QuietHours)
		file.QuietHours = &quiet
	}

	if a.Heartbeat != nil {
		heartbeat := alerts.Heartbeat(*a.Heartbeat)
		file.Heartbeat = &heartbeat
	}

	for _, entry := range a.Channels {
		what := fmt.Sprintf("alert channel %q", entry.Name)

		id, err := parseID(entry.ID)
		if err != nil {
			return alerts.File{}, domain.InvalidIn(what, err)
		}

		config, err := toJSON(entry.Config)
		if err != nil {
			return alerts.File{}, domain.InvalidIn(what, err)
		}

		file.Channels = append(file.Channels, domain.AlertChannel{
			ID: id, Kind: entry.Kind, Name: entry.Name, Enabled: entry.Enabled == nil || *entry.Enabled, Config: config,
		})
	}

	for _, entry := range a.Rules {
		rule, err := entry.rule()
		if err != nil {
			return alerts.File{}, domain.InvalidIn(fmt.Sprintf("alert rule %q", entry.Name), err)
		}

		file.Rules = append(file.Rules, rule)
	}

	return file, nil
}

func (e alertRuleEntry) rule() (domain.AlertRule, error) {
	id, err := parseID(e.ID)
	if err != nil {
		return domain.AlertRule{}, err
	}

	source, err := parseID(e.SourceID)
	if err != nil {
		return domain.AlertRule{}, err
	}

	rule := domain.AlertRule{
		ID: id, Name: e.Name, Enabled: e.Enabled == nil || *e.Enabled, Severity: domain.AlertSeverity(e.Severity),
		Type: domain.AlertRuleType(e.Type), Scope: domain.AlertScope(e.Scope), SourceKind: domain.SourceKind(e.SourceKind),
		ConnectorKind: domain.ConnectorKind(e.ConnectorKind), SourceID: source, SignalKey: e.Signal, EntityPattern: e.Entity,
		StarterKey: e.Starter,
	}

	for _, raw := range e.Channels {
		channel, err := parseID(raw)
		if err != nil {
			return domain.AlertRule{}, err
		}

		rule.ChannelIDs = append(rule.ChannelIDs, channel)
	}

	if e.Config != nil {
		rule.Config = domain.AlertRuleConfig{
			HoldSeconds: e.Config.HoldSeconds, MinSamples: e.Config.MinSamples, Op: domain.CompareOp(e.Config.Op),
			FireValue: e.Config.FireValue, ClearValue: e.Config.ClearValue, Days: e.Config.Days, RenotifyHours: e.Config.RenotifyHours,
		}

		for _, status := range e.Config.Statuses {
			rule.Config.Statuses = append(rule.Config.Statuses, domain.Status(status))
		}
	}

	return rule, nil
}
