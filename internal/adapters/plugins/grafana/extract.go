package grafana

import (
	"encoding/json"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// ExtractSignals lists how many alerts fire and are silenced, and the latest value of every metric.
func (d *Driver) ExtractSignals(snapshot json.RawMessage, _ domain.Connector) []domain.Signal {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil {
		return nil
	}

	var signals []domain.Signal

	// Without these, nobody could read the alerts.
	if firing := known.Summary.AlertsFiring; firing != nil {
		silenced := 0

		for _, one := range known.Alerts {
			if one.Silenced {
				silenced++
			}
		}

		signals = append(signals,
			domain.Signal{Key: "alerts.firing", Label: "Alerts firing", Kind: domain.SignalNumeric, Value: float64(*firing)},
			domain.Signal{Key: "alerts.silenced", Label: "Alerts silenced", Kind: domain.SignalNumeric, Value: float64(silenced)},
		)
	}

	for _, card := range known.Queries {
		if card.Value != nil {
			signals = append(signals, domain.Signal{
				Key: "query." + card.ID, Label: card.Title, Unit: card.Unit, Kind: domain.SignalNumeric, Value: *card.Value,
			})
		}
	}

	return signals
}
