package pluginhost

import (
	"encoding/json"
	"fmt"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

func each[From, To any](all []From, convert func(From) To) []To {
	converted := make([]To, len(all))
	for i, one := range all {
		converted[i] = convert(one)
	}

	return converted
}

// recode turns something of the SDK into what the core has under the same names. That they are the same is
// up to a test.
func recode[T any](from any) (to T, err error) {
	raw, err := json.Marshal(from)
	if err == nil {
		err = json.Unmarshal(raw, &to)
	}

	if err != nil {
		return to, fmt.Errorf("the plugin says something unexpected: %w", err)
	}

	return to, nil
}

// manifestOf leaves out what only the plugins that come with The Ark can say of themselves, and says of
// each that it does not.
func manifestOf(said pluginsdk.Manifest) (domain.PluginManifest, error) {
	manifest, err := recode[domain.PluginManifest](said)
	if err != nil {
		return domain.PluginManifest{}, err
	}

	manifest.Source = domain.PluginExternal

	for i := range manifest.EmbedSpecs {
		manifest.EmbedSpecs[i].NeedsHistory = said.EmbedSpecs[i].NeedsHistory
	}

	return manifest, nil
}

func blocksOf(said []pluginsdk.Block) ([]domain.UIBlock, error) {
	return recode[[]domain.UIBlock](said)
}

// connectorFor is all that a plugin gets to know of a connector.
func connectorFor(connector domain.Connector) pluginsdk.Connector {
	config := connector.Config
	if len(config) == 0 {
		config = json.RawMessage("{}")
	}

	return pluginsdk.Connector{ID: connector.ID.String(), Name: connector.Name, Config: config}
}

func snapshotFor(snapshot domain.Snapshot) pluginsdk.Snapshot {
	return pluginsdk.Snapshot{
		Status: pluginsdk.Status(snapshot.Status), LatencyMS: snapshot.LatencyMS, Payload: snapshot.Payload, Metrics: snapshot.Metrics,
		RecordedAt: snapshot.RecordedAt,
	}
}

func actionFor(request domain.PluginActionRequest) pluginsdk.ActionRequest {
	wanted := pluginsdk.ActionRequest{
		Action: request.Action, Params: request.Params, Connector: connectorFor(request.Connector), Config: request.Config,
	}

	if request.Snapshot != nil {
		snapshot := snapshotFor(*request.Snapshot)
		wanted.Snapshot = &snapshot
	}

	return wanted
}

func messageFor(message domain.AlertMessage) pluginsdk.AlertMessage {
	return pluginsdk.AlertMessage{
		Event: pluginsdk.AlertEvent(message.Event), Severity: pluginsdk.AlertSeverity(message.Severity), Title: message.Title, Text: message.Text,
		URL: message.URL, At: message.At,
		Items: each(message.Items, func(item domain.AlertItem) pluginsdk.AlertItem {
			return pluginsdk.AlertItem{
				IncidentID: item.IncidentID.String(), Event: pluginsdk.AlertEvent(item.Event), Severity: pluginsdk.AlertSeverity(item.Severity),
				Title: item.Title, Place: item.Place, Detail: item.Detail, StartedAt: item.StartedAt, ResolvedAt: item.ResolvedAt,
				Instant: item.Instant, Refs: pluginsdk.AlertRefs(item.Refs),
			}
		}),
	}
}

func pollOf(result pluginsdk.PollResult) ports.PollResult {
	return ports.PollResult{
		Status: domain.Status(result.Status), Reason: result.Reason, LatencyMS: result.LatencyMS, Payload: result.Payload,
		Samples: each(result.Samples, func(sample pluginsdk.Sample) domain.MetricSample {
			return domain.MetricSample{Key: sample.Key, Value: sample.Value}
		}),
	}
}

func searchItemOf(item pluginsdk.SearchItem) domain.SearchItem { return domain.SearchItem(item) }

func signalOf(signal pluginsdk.Signal) domain.Signal {
	return domain.Signal{
		Key: signal.Key, Entity: signal.Entity, EntityLabel: signal.EntityLabel, Label: signal.Label, Unit: signal.Unit,
		Kind: domain.SignalKind(signal.Kind), Value: signal.Value, Timestamp: signal.Timestamp,
	}
}
