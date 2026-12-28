package cliproxy

import (
	"encoding/json"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/public"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const maxPublicProviders = 12

// embedView is the proxy in numbers. A nil is what its version does not say.
type embedView struct {
	InFlight          *int64       `json:"in_flight"`
	AccountsHealthy   *int         `json:"accounts_healthy"`
	AccountsTotal     *int         `json:"accounts_total"`
	QuotaRemainingPct *float64     `json:"quota_remaining_pct"`
	Quotas            []embedQuota `json:"quotas"`
}

// embedQuota is the quota of a provider that has the least left.
type embedQuota struct {
	Provider     string     `json:"provider"`
	RemainingPct float64    `json:"remaining_pct"`
	ResetsAt     *time.Time `json:"resets_at"`
}

// rawEmbed is the part of a snapshot that is read at all for an embed.
type rawEmbed struct {
	Summary *struct {
		InFlight        *int64 `json:"in_flight"`
		AccountsHealthy *int   `json:"accounts_healthy"`
		AccountsTotal   *int   `json:"accounts_total"`
		LowestQuotas    []struct {
			Provider     string     `json:"provider"`
			RemainingPct float64    `json:"remaining_pct"`
			ResetsAt     *time.Time `json:"resets_at"`
		} `json:"lowest_quotas"`
	} `json:"summary"`
}

func proxyView(latest domain.Snapshot) *embedView {
	var raw rawEmbed
	if err := json.Unmarshal(latest.Payload, &raw); err != nil || raw.Summary == nil {
		return nil
	}

	view := &embedView{
		InFlight:        raw.Summary.InFlight,
		AccountsHealthy: raw.Summary.AccountsHealthy,
		AccountsTotal:   raw.Summary.AccountsTotal,
		Quotas:          []embedQuota{},
	}

	for _, quota := range raw.Summary.LowestQuotas {
		left := *public.Percent(quota.RemainingPct)

		if view.QuotaRemainingPct == nil || left < *view.QuotaRemainingPct {
			view.QuotaRemainingPct = &left
		}

		if len(view.Quotas) < maxPublicProviders {
			view.Quotas = append(view.Quotas, embedQuota{
				Provider: public.Name(quota.Provider), RemainingPct: left, ResetsAt: quota.ResetsAt,
			})
		}
	}

	return view
}

// ValidateEmbedConfig has nothing to add: every proxy can be shown.
func (d *Driver) ValidateEmbedConfig(domain.EmbedKind, json.RawMessage, domain.EmbedConfig) error {
	return nil
}

// SanitizeEmbed shows the proxy in numbers, and never an account.
func (d *Driver) SanitizeEmbed(
	_ domain.EmbedKind, latest domain.Snapshot, _ []domain.Snapshot, _ json.RawMessage, _ domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	return public.View("", proxyView(latest))
}

// RenderBadge says how the proxy is doing, and what is left of the quota with the least.
func (d *Driver) RenderBadge(
	_ domain.EmbedKind, latest domain.Snapshot, _ json.RawMessage, _ domain.EmbedConfig,
) (label, value, tone string, ok bool) {
	view := proxyView(latest)
	if view == nil {
		return "", "", "", false
	}

	value = "healthy"
	if latest.Status != domain.StatusOK {
		value = "degraded"
	}

	if left := view.QuotaRemainingPct; left != nil {
		value += public.Separator + public.WholePercent(*left) + " quota"
	}

	return "", value, "", true
}
