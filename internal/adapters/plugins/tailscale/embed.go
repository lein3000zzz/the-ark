package tailscale

import (
	"encoding/json"
	"fmt"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/public"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// What an embed says about the keys of a tailnet.
const (
	keysOK      = "ok"
	keysWarning = "warning"
)

// embedView is a tailnet in numbers, and never by name or address.
type embedView struct {
	DevicesOnline   int        `json:"devices_online"`
	DevicesTotal    int        `json:"devices_total"`
	ExitNodesOnline int        `json:"exit_nodes_online"`
	KeyHealth       string     `json:"key_health"`
	Times           []int64    `json:"times"`
	Online          []*float64 `json:"online"`
}

// rawEmbed is the part of a snapshot that is read at all for an embed.
type rawEmbed struct {
	Summary *struct {
		DevicesOnline    int `json:"devices_online"`
		DevicesTotal     int `json:"devices_total"`
		ExitNodesOnline  int `json:"exit_nodes_online"`
		KeysExpired      int `json:"keys_expired"`
		KeysExpiringSoon int `json:"keys_expiring_soon"`
	} `json:"summary"`
}

func tailnetView(latest domain.Snapshot, hour []domain.Snapshot) *embedView {
	var raw rawEmbed
	if err := json.Unmarshal(latest.Payload, &raw); err != nil || raw.Summary == nil {
		return nil
	}

	keys := keysOK
	if raw.Summary.KeysExpired > 0 || raw.Summary.KeysExpiringSoon > 0 {
		keys = keysWarning
	}

	times, lines := public.Trend(hour, "devices_online")

	return &embedView{
		DevicesOnline:   raw.Summary.DevicesOnline,
		DevicesTotal:    raw.Summary.DevicesTotal,
		ExitNodesOnline: raw.Summary.ExitNodesOnline,
		KeyHealth:       keys,
		Times:           times,
		Online:          lines[0],
	}
}

// ValidateEmbedConfig has nothing to add: every tailnet can be shown.
func (d *Driver) ValidateEmbedConfig(domain.EmbedKind, json.RawMessage, domain.EmbedConfig) error {
	return nil
}

// SanitizeEmbed shows a tailnet in numbers, and never a device.
func (d *Driver) SanitizeEmbed(
	_ domain.EmbedKind, latest domain.Snapshot, hour []domain.Snapshot, _ json.RawMessage, _ domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	return public.View("", tailnetView(latest, hour))
}

// RenderBadge counts the devices that are online.
func (d *Driver) RenderBadge(
	_ domain.EmbedKind, latest domain.Snapshot, _ json.RawMessage, _ domain.EmbedConfig,
) (label, value, tone string, ok bool) {
	view := tailnetView(latest, nil)
	if view == nil {
		return "", "", "", false
	}

	value = fmt.Sprintf("%d/%d online", view.DevicesOnline, view.DevicesTotal)
	if view.KeyHealth != keysOK {
		value += public.Separator + "check keys"
	}

	return "", value, "", true
}
