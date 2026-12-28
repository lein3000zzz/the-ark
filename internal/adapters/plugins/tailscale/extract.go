package tailscale

import (
	"cmp"
	"encoding/json"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const hoursOfDay = 24

// ExtractSignals lists how many devices are online, and each device with its key.
func (d *Driver) ExtractSignals(snapshot json.RawMessage, _ domain.Connector) []domain.Signal {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil || known.Devices == nil {
		return nil
	}

	signals := []domain.Signal{
		{Key: "devices.online", Label: "Devices online", Kind: domain.SignalNumeric, Value: float64(known.Summary.DevicesOnline)},
		{Key: "devices.total", Label: "Devices", Kind: domain.SignalNumeric, Value: float64(known.Summary.DevicesTotal)},
		{Key: "keys.expiring", Label: "Keys that expire soon", Kind: domain.SignalNumeric, Value: float64(known.Summary.KeysExpiringSoon)},
	}

	for _, device := range known.Devices {
		name := cmp.Or(device.Hostname, device.Name, device.ID)
		entity := cmp.Or(device.ID, device.Name)

		if entity == "" {
			continue
		}

		signals = append(signals, domain.Signal{
			Key: "device.online", Entity: entity, EntityLabel: name, Label: "Device is online",
			Kind: domain.SignalState, Value: domain.SignalOf(device.Online),
		})

		if device.Expires != nil && !device.KeyExpiryDisabled {
			signals = append(signals, domain.Signal{
				Key: "device.key_expiry", Entity: entity, EntityLabel: name, Label: "Key of the device expires", Unit: "days",
				Kind: domain.SignalExpiry, Value: rest.Round(device.Expires.Sub(d.now()).Hours() / hoursOfDay), Timestamp: device.Expires,
			})
		}
	}

	return signals
}
