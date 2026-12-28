package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// File is what a settings file has about alerts. There are no credentials in it, not even whether there
// are any, and no chat that was linked.
type File struct {
	// QuietHours and Heartbeat may be nil, and then what is here stays. The latter is without its address.
	QuietHours *domain.QuietHours
	Heartbeat  *Heartbeat
	Channels   []domain.AlertChannel
	Rules      []domain.AlertRule
}

// Heartbeat is whether, and how often, to say that The Ark is alive.
type Heartbeat struct {
	Enabled     bool
	IntervalSec int
}

// Export returns what goes into a file.
func (s *Service) Export(ctx context.Context) (File, error) {
	var file File

	_, err := s.store.Setting(ctx, settingsKey)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return File{}, fmt.Errorf("read settings: %w", err)
	}

	// What nobody has chosen is left out, so that a file does not change it elsewhere.
	if err == nil {
		settings, err := s.Settings(ctx)
		if err != nil {
			return File{}, err
		}

		file.QuietHours = &settings.QuietHours
		file.Heartbeat = &Heartbeat{Enabled: settings.HeartbeatEnabled, IntervalSec: settings.HeartbeatIntervalSec}
	}

	channels, err := s.store.AlertChannels(ctx)
	if err != nil {
		return File{}, fmt.Errorf("list channels: %w", err)
	}

	for _, channel := range channels {
		channel.SealedSecret, channel.LastError, channel.LastSentAt = "", "", nil

		if linker, ok := s.linker(channel.Kind); ok {
			if channel.Config, err = replaceFields(channel.Config, nil, linker.LinkFields()); err != nil {
				return File{}, err
			}
		}

		file.Channels = append(file.Channels, channel)
	}

	if file.Rules, err = s.store.AlertRules(ctx); err != nil {
		return File{}, fmt.Errorf("list rules: %w", err)
	}

	return file, nil
}

// Merge stores what comes from a file, within a transaction. Channels and rules that are here already are
// updated, and the others stay. connectors has the ID that a connector has here by the one it has in the
// file. It returns the names of the channels whose credentials have to be entered.
func (s *Service) Merge(
	ctx context.Context, tx ports.Store, file File, connectors map[uuid.UUID]uuid.UUID,
) (incomplete []string, err error) {
	if err := tx.LockAlerts(ctx); err != nil {
		return nil, fmt.Errorf("lock alerts: %w", err)
	}

	if file.QuietHours != nil || file.Heartbeat != nil {
		if err := s.mergeSettings(ctx, tx, file); err != nil {
			return nil, err
		}
	}

	channels := map[uuid.UUID]uuid.UUID{}

	for _, channel := range file.Channels {
		here, complete, err := s.mergeChannel(ctx, tx, channel)
		if err != nil {
			return nil, domain.InvalidIn(fmt.Sprintf("alert channel %q", channel.Name), err)
		}

		if channels[channel.ID] = here; !complete {
			incomplete = append(incomplete, channel.Name)
		}
	}

	for _, rule := range file.Rules {
		if err := s.mergeRule(ctx, tx, rule, channels, connectors); err != nil {
			return nil, domain.InvalidIn(fmt.Sprintf("alert rule %q", rule.Name), err)
		}
	}

	return incomplete, nil
}

// mergeSettings leaves the heartbeat off where no address for it is known.
func (s *Service) mergeSettings(ctx context.Context, tx ports.Store, file File) error {
	record, err := readSettings(ctx, tx.LockSetting)
	if err != nil {
		return err
	}

	settings := Settings{
		QuietHours: record.quietHours(), HeartbeatEnabled: record.HeartbeatEnabled, HeartbeatIntervalSec: record.HeartbeatIntervalSec,
	}

	if file.QuietHours != nil {
		settings.QuietHours = *file.QuietHours
	}

	if file.Heartbeat != nil {
		settings.HeartbeatEnabled = file.Heartbeat.Enabled && record.HeartbeatURL != ""
		settings.HeartbeatIntervalSec = file.Heartbeat.IntervalSec
	}

	_, err = s.saveSettings(ctx, tx, SettingsInput{Settings: settings})

	return err
}

func (s *Service) mergeChannel(ctx context.Context, tx ports.Store, channel domain.AlertChannel) (id uuid.UUID, complete bool, err error) {
	all, err := tx.AlertChannels(ctx)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("list channels: %w", err)
	}

	at := slices.IndexFunc(all, func(other domain.AlertChannel) bool { return other.ID == channel.ID })
	if at < 0 {
		at = slices.IndexFunc(all, func(other domain.AlertChannel) bool { return other.Kind == channel.Kind && other.Name == channel.Name })
	}

	var before domain.AlertChannel
	if at >= 0 {
		if before = all[at]; before.Kind != channel.Kind {
			return uuid.Nil, false, domain.Invalid("it is of another kind here")
		}
	}

	now := s.now().UTC()
	channel.SealedSecret, channel.CreatedAt, channel.UpdatedAt = before.SealedSecret, now, now

	next, plugin, err := s.checkChannel(channel, before.Config)
	if err != nil {
		return uuid.Nil, false, err
	}

	if at >= 0 {
		if before.HasSecret() && leadsElsewhere(plugin, before.Config, next.Config) {
			next.SealedSecret = ""
		}

		next.ID = before.ID
		err = wrap("store channel", tx.UpdateAlertChannel(ctx, next))
	} else {
		if next.ID == uuid.Nil {
			next.ID = uuid.New()
		}

		err = addChannel(ctx, tx, next)
	}

	return next.ID, next.HasSecret() || plugin.ValidateSecret(json.RawMessage("{}")) == nil, err
}

func (s *Service) mergeRule(
	ctx context.Context, tx ports.Store, rule domain.AlertRule, channels, connectors map[uuid.UUID]uuid.UUID,
) error {
	if here, ok := connectors[rule.SourceID]; ok && rule.SourceID != uuid.Nil {
		rule.SourceID = here
	}

	known, err := tx.AlertChannels(ctx)
	if err != nil {
		return fmt.Errorf("list channels: %w", err)
	}

	named := len(rule.ChannelIDs)

	var ids []uuid.UUID

	for _, id := range rule.ChannelIDs {
		if here, ok := channels[id]; ok {
			id = here
		}

		if slices.ContainsFunc(known, func(channel domain.AlertChannel) bool { return channel.ID == id }) {
			ids = append(ids, id)
		}
	}

	if rule.ChannelIDs = ids; named > 0 && len(ids) == 0 {
		// None would mean all of them.
		return domain.Invalid("none of its channels is here or in the file")
	}

	if rule.StarterKey != "" && !slices.ContainsFunc(starterPack(), func(starter StarterRule) bool { return starter.Key == rule.StarterKey }) {
		rule.StarterKey = ""
	}

	next, err := s.checkRule(ctx, tx, rule)
	if err != nil {
		return err
	}

	before, err := ruleLike(ctx, tx, next)
	if err != nil {
		return err
	}

	if before.ID != uuid.Nil {
		return s.replaceRule(ctx, tx, before, &next)
	}

	now := s.now().UTC()
	next.MutedUntil, next.MuteUntilRecovered, next.CreatedAt, next.UpdatedAt = nil, false, now, now

	if next.ID == uuid.Nil {
		next.ID = uuid.New()
	}

	return addRule(ctx, tx, next)
}

// ruleLike finds the rule that one from a file stands for. It is empty if there is none.
func ruleLike(ctx context.Context, tx ports.Store, wanted domain.AlertRule) (domain.AlertRule, error) {
	rules, err := tx.AlertRules(ctx)
	if err != nil {
		return domain.AlertRule{}, fmt.Errorf("list rules: %w", err)
	}

	for _, rule := range rules {
		if wanted.StarterKey != "" && rule.StarterKey == wanted.StarterKey {
			return rule, nil
		}
	}

	rule, err := tx.AlertRule(ctx, wanted.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.AlertRule{}, nil
	}

	return rule, wrap("read rule", err)
}

// Imported says that Merge was committed.
func (s *Service) Imported(ctx context.Context) {
	s.channelsChanged(ctx)
	s.settingsChanged()
}
