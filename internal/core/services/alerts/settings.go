package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	settingsKey = "alerts.settings"
	// beatKey is apart from the settings, as it is written again and again.
	beatKey = "alerts.heartbeat"
	// urlContext ties the encrypted address to its place.
	urlContext = settingsKey + "/heartbeat_url"

	// Limits on how often to say that The Ark is alive.
	minHeartbeat     = 60
	maxHeartbeat     = 3600
	defaultHeartbeat = 300
)

// settingsRecord is the settings as they are stored.
type settingsRecord struct {
	QuietEnabled  bool   `json:"quiet_enabled"`
	QuietStart    string `json:"quiet_start"`
	QuietEnd      string `json:"quiet_end"`
	QuietTimezone string `json:"quiet_timezone"`

	HeartbeatEnabled     bool `json:"heartbeat_enabled"`
	HeartbeatIntervalSec int  `json:"heartbeat_interval_sec"`
	// HeartbeatURL is sealed by the vault, or empty: whoever has it can say that all is well.
	HeartbeatURL string `json:"heartbeat_url,omitempty"`
}

func (r settingsRecord) quietHours() domain.QuietHours {
	return domain.QuietHours{Enabled: r.QuietEnabled, Start: r.QuietStart, End: r.QuietEnd, Timezone: r.QuietTimezone}
}

// beatRecord is how saying that The Ark is alive went.
type beatRecord struct {
	LastPingAt *time.Time `json:"last_ping_at,omitempty"`
	LastError  string     `json:"last_error,omitempty"`
}

// Settings is what applies to all alerts.
type Settings struct {
	QuietHours           domain.QuietHours
	HeartbeatEnabled     bool
	HeartbeatIntervalSec int
}

// SettingsView is the settings as an admin sees them. The address of the heartbeat is never shown.
type SettingsView struct {
	Settings

	HasHeartbeatURL bool
	LastPingAt      *time.Time
	LastPingError   string
	// QuietNow says whether warnings are held back now.
	QuietNow bool
}

func readSettings(ctx context.Context, get func(context.Context, string) (json.RawMessage, error)) (settingsRecord, error) {
	usual := domain.DefaultQuietHours()
	record := settingsRecord{
		QuietStart: usual.Start, QuietEnd: usual.End, QuietTimezone: usual.Timezone, HeartbeatIntervalSec: defaultHeartbeat,
	}

	return record, readInto(ctx, get, settingsKey, &record)
}

// readInto reads a setting. One that was never stored leaves everything as it is.
func readInto(ctx context.Context, get func(context.Context, string) (json.RawMessage, error), key string, into any) error {
	raw, err := get(ctx, key)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read %s: %w", key, err)
	}

	if err := json.Unmarshal(raw, into); err != nil {
		// The cause could quote what is stored.
		return fmt.Errorf("read %s: what is stored is damaged", key)
	}

	return nil
}

func write(ctx context.Context, store ports.SettingStore, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode %s: %w", key, err)
	}

	return wrap("store "+key, store.PutSetting(ctx, key, raw))
}

// Settings returns what applies to all alerts.
func (s *Service) Settings(ctx context.Context) (SettingsView, error) {
	record, err := readSettings(ctx, s.store.Setting)
	if err != nil {
		return SettingsView{}, err
	}

	var beat beatRecord
	if err := readInto(ctx, s.store.Setting, beatKey, &beat); err != nil {
		return SettingsView{}, err
	}

	return SettingsView{
		Settings: Settings{
			QuietHours: record.quietHours(), HeartbeatEnabled: record.HeartbeatEnabled, HeartbeatIntervalSec: record.HeartbeatIntervalSec,
		},
		HasHeartbeatURL: record.HeartbeatURL != "",
		LastPingAt:      beat.LastPingAt,
		LastPingError:   beat.LastError,
		QuietNow:        record.quietHours().Cover(s.now()),
	}, nil
}

// SettingsInput is the settings as an admin enters them.
type SettingsInput struct {
	Settings

	// HeartbeatURL replaces the saved one, unless empty. ForgetURL removes it.
	HeartbeatURL string
	ForgetURL    bool
}

// SaveSettings replaces the settings.
func (s *Service) SaveSettings(
	ctx context.Context, client domain.Client, actor uuid.UUID, in SettingsInput,
) (SettingsView, error) {
	err := s.store.InTx(ctx, func(tx ports.Store) error {
		saved, err := s.saveSettings(ctx, tx, in)
		if err != nil {
			return err
		}

		return addAudit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditAlertSettings).
			On(domain.TargetConfiguration, "alerts").With(settingsMetadata(saved)))
	})
	if err != nil {
		return SettingsView{}, err
	}

	s.settingsChanged()

	return s.Settings(ctx)
}

func settingsMetadata(record settingsRecord) map[string]any {
	return map[string]any{
		"quiet_hours": record.QuietEnabled, "quiet_start": record.QuietStart, "quiet_end": record.QuietEnd,
		"timezone": record.QuietTimezone, "heartbeat": record.HeartbeatEnabled, "heartbeat_interval_sec": record.HeartbeatIntervalSec,
		"has_heartbeat_url": record.HeartbeatURL != "",
	}
}

func (s *Service) settingsChanged() {
	s.changed()
	poke(s.wake)
	poke(s.pulse)
}

func (s *Service) saveSettings(ctx context.Context, tx ports.Store, in SettingsInput) (settingsRecord, error) {
	record, err := readSettings(ctx, tx.LockSetting)
	if err != nil {
		return record, err
	}

	quiet, err := in.QuietHours.Normalize()
	if err != nil {
		return record, err
	}

	if in.HeartbeatIntervalSec == 0 {
		in.HeartbeatIntervalSec = defaultHeartbeat
	}

	if in.HeartbeatIntervalSec < minHeartbeat || in.HeartbeatIntervalSec > maxHeartbeat {
		return record, domain.Invalid("the heartbeat must be sent every %d to %d seconds", minHeartbeat, maxHeartbeat)
	}

	switch address := strings.TrimSpace(in.HeartbeatURL); {
	case address != "":
		if address, err = domain.NormalizeLink(address); err != nil {
			return record, domain.InvalidIn("the address of the heartbeat", err)
		}

		if record.HeartbeatURL, err = s.vault.Seal(address, urlContext); err != nil {
			return record, fmt.Errorf("encrypt heartbeat address: %w", err)
		}
	case in.ForgetURL:
		record.HeartbeatURL = ""
	}

	if in.HeartbeatEnabled && record.HeartbeatURL == "" {
		return record, domain.Invalid("the heartbeat needs an address to call")
	}

	record.QuietEnabled, record.QuietStart, record.QuietEnd, record.QuietTimezone = quiet.Enabled, quiet.Start, quiet.End, quiet.Timezone
	record.HeartbeatEnabled, record.HeartbeatIntervalSec = in.HeartbeatEnabled, in.HeartbeatIntervalSec

	return record, write(ctx, tx, settingsKey, record)
}
