// Package embedtest shows what strangers get to see of a poll, for the tests of the connectors:
// the sanitizer reads their snapshots by the names of the fields, which the compiler cannot check.
package embedtest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/httpapi"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/embeds"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

// View is an embed as it goes over the wire.
type View = httpapi.EmbedView

// Wire is what the API makes of what the core lets out.
func Wire(view embeds.View) View { return httpapi.NewEmbedView(view) }

// Show stores what a poll brought, and returns an embed of it along with its JSON.
func Show(
	t *testing.T, plugin ports.Plugin, kind domain.EmbedKind, config domain.EmbedConfig, connectorConfig json.RawMessage, result ports.PollResult,
) (View, string) {
	t.Helper()

	ctx, store := t.Context(), memstore.New()

	registry, err := ports.NewPluginRegistry(plugin)
	require.NoError(t, err)

	connector, err := store.CreateConnector(ctx, domain.Connector{
		ID: uuid.New(), Kind: domain.ConnectorKind(plugin.Manifest().ID), Name: "Home", Enabled: true, Config: connectorConfig,
	})
	require.NoError(t, err)

	_, err = telemetry.Record(ctx, store, domain.Snapshot{
		SourceKind: domain.SourceConnector, SourceID: connector.ID, Status: result.Status,
		LatencyMS: result.LatencyMS, Payload: result.Payload, RecordedAt: time.Now(),
	}, result.Samples)
	require.NoError(t, err)

	service := embeds.New(embeds.Options{Store: store, Events: events.New(), Registry: registry, Log: logging.Noop()})

	embed, err := service.Create(ctx, domain.Client{}, uuid.New(), domain.Embed{
		Kind: kind, Title: "Embed", SourceID: connector.ID, Config: config, Enabled: true,
	})
	require.NoError(t, err)

	shown, err := service.View(ctx, embed.Token)
	require.NoError(t, err)

	view := Wire(shown)

	raw, err := json.Marshal(view)
	require.NoError(t, err)

	return view, string(raw)
}
