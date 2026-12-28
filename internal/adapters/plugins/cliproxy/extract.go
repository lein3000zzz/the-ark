package cliproxy

import (
	"cmp"
	"encoding/json"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	percent       = "%"
	keyQuota      = "quota.remaining_pct"
	labelQuota    = "Quota left"
	entityAccount = "account/"
	entityVendor  = "provider/"
)

// ExtractSignals lists what goes through the proxy, and what is left of the quotas: of each provider,
// and of each account.
func (d *Driver) ExtractSignals(snapshot json.RawMessage, _ domain.Connector) []domain.Signal {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil {
		return nil
	}

	var (
		signals []domain.Signal
		sum     = known.Summary
	)

	// Nothing is not the same as zero.
	if sum.InFlight != nil {
		signals = append(signals, domain.Signal{
			Key: "requests.in_flight", Label: "Requests in flight", Kind: domain.SignalNumeric, Value: float64(*sum.InFlight),
		})
	}

	if sum.AccountsHealthy != nil {
		signals = append(signals, domain.Signal{
			Key: "accounts.active", Label: "Active accounts", Kind: domain.SignalNumeric, Value: float64(*sum.AccountsHealthy),
		})
	}

	if sum.RecentErrorRatePct != nil {
		signals = append(signals, domain.Signal{
			Key: "error_rate.recent_pct", Label: "Requests that failed in the last hour", Unit: percent,
			Kind: domain.SignalNumeric, Value: *sum.RecentErrorRatePct,
		})
	}

	for _, quota := range sum.LowestQuotas {
		signals = append(signals, quotaSignal(entityVendor+quota.Provider, quota.Provider, quota.RemainingPct))
	}

	return append(signals, accountSignals(known.Quotas)...)
}

// accountSignals has the window of each account that has the least left. Nothing depends on an account
// that is off.
func accountSignals(quotas []quotaWindow) []domain.Signal {
	var (
		signals []domain.Signal
		at      = map[string]int{}
	)

	for _, quota := range quotas {
		if quota.Disabled || quota.AccountID == "" {
			continue
		}

		index, known := at[quota.AccountID]
		if !known {
			at[quota.AccountID] = len(signals)
			signals = append(signals, quotaSignal(
				entityAccount+quota.AccountID, cmp.Or(quota.Account, quota.AccountID), quota.RemainingPct))

			continue
		}

		signals[index].Value = min(signals[index].Value, quota.RemainingPct)
	}

	return signals
}

func quotaSignal(entity, label string, left float64) domain.Signal {
	return domain.Signal{
		Key: keyQuota, Entity: entity, EntityLabel: label, Label: labelQuota, Unit: percent, Kind: domain.SignalNumeric, Value: left,
	}
}
