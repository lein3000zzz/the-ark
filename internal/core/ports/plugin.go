package ports

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Plugin is something that The Ark can do more with than by itself. Adding a system to it is writing
// one of these and registering it: the core, the API and the pages go by the manifest.
type Plugin interface {
	// Manifest says what the plugin is and can do. It must be the same every time.
	Manifest() domain.PluginManifest
}

// ConnectorPlugin knows how to read from one kind of system. The kind is the ID of the plugin.
//
// A config and a secret are JSON objects whose fields are the plugin's own. The secret is
// everything that must not be shown: it is stored encrypted and never leaves the server. The
// config is shown, exported and stored as it is.
type ConnectorPlugin interface {
	Plugin

	// ValidateConfig says what is wrong with a config, with a domain.InvalidError. It has to
	// refuse fields it does not know, so that a credential in the wrong place is not stored in
	// the clear.
	ValidateConfig(raw json.RawMessage) error
	// ValidateSecret does the same for a secret. A plugin that needs none accepts {}.
	ValidateSecret(raw json.RawMessage) error

	// Test tries the connection and says what is there.
	Test(ctx context.Context, cfg, secret json.RawMessage) (TestResult, error)
	// Poll reads the system once. An error means that it did not answer; one that answered but
	// is not well is a result with another status than ok.
	Poll(ctx context.Context, cfg, secret json.RawMessage) (PollResult, error)

	// SearchItems lists what can be found in the payload of a snapshot. The connector is the
	// one it is from, for the links to lead to it.
	SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem
}

// What follows is optional for a ConnectorPlugin. All but the first go along with a capability in the
// manifest, without which they are not used.

// ConnectorEndpoint is for plugins that can tell where a config leads. Saved credentials are
// dropped when that changes, so that they cannot be sent to a server they were not meant for.
// For a plugin without it, any change to the config counts.
type ConnectorEndpoint interface {
	// Endpoint returns everything that decides who receives the credentials, such as the
	// address and whether its certificate is checked.
	Endpoint(cfg json.RawMessage) string
}

// SignalExtractor finds what someone may want to be told of.
type SignalExtractor interface {
	// ExtractSignals reads the payload of a snapshot. What is not known is left out.
	ExtractSignals(snapshot json.RawMessage, connector domain.Connector) []domain.Signal
}

// EmbedSanitizer decides what strangers get to see. Whatever it returns is public.
type EmbedSanitizer interface {
	// ValidateEmbedConfig says whether an embed fits the connector it is about, with a
	// domain.InvalidError. That its config has the right fields was checked before.
	ValidateEmbedConfig(kind domain.EmbedKind, connectorCfg json.RawMessage, embedCfg domain.EmbedConfig) error
	// SanitizeEmbed copies what may be public out of the last snapshot. It is not asked about a system
	// that did not answer. The hour has the snapshots since then without their payloads, the oldest
	// first, and is empty unless the spec of the kind asks for it.
	SanitizeEmbed(
		kind domain.EmbedKind, latest domain.Snapshot, hour []domain.Snapshot, connectorCfg json.RawMessage, embedCfg domain.EmbedConfig,
	) (domain.EmbedPluginView, error)
}

// BadgeRenderer says the most important thing about an embed in a few words, which are public too.
type BadgeRenderer interface {
	// RenderBadge returns the left and the right side of a badge. An empty label is the usual one of
	// the kind, and an empty tone that of the embed. It is not ok if there is nothing to say.
	RenderBadge(
		kind domain.EmbedKind, latest domain.Snapshot, connectorCfg json.RawMessage, embedCfg domain.EmbedConfig,
	) (label, value, tone string, ok bool)
}

// ActionExecutor does something with what a connector leads to.
type ActionExecutor interface {
	// ActionAllowed says whether the config has the action turned on.
	ActionAllowed(action string, cfg json.RawMessage) bool
	// ExecuteAction does it. It is called only if someone may, and if the config allows it. An error
	// that is a domain.InvalidError or domain.ErrNotRead means that nothing was done; after any other,
	// nobody knows.
	ExecuteAction(ctx context.Context, request domain.PluginActionRequest) (domain.PluginActionResult, error)
}

// ActionDescriber is for an ActionExecutor that can tell what a request is about before it does
// anything. Without it, the audit log has the names of the parameters alone.
type ActionDescriber interface {
	// DescribeAction gets the request without the secret, and without a connector if it is not there.
	// A domain.InvalidError means that the request makes no sense by itself. Such a one is refused and
	// not recorded.
	DescribeAction(request domain.PluginActionRequest) (domain.PluginActionDescription, error)
}

// QueryExecutor looks something up that is shown once, and not stored. What it returns must not have
// credentials in it.
type QueryExecutor interface {
	// ExecuteQuery answers a query. A domain.InvalidError means that the query makes no sense.
	ExecuteQuery(ctx context.Context, request domain.PluginQueryRequest) (domain.PluginQueryResult, error)
}

// UIProvider describes pages and widgets, for a plugin that has none in the web app.
type UIProvider interface {
	// RenderPage describes the page of a connector from the payload of a snapshot.
	RenderPage(snapshot json.RawMessage, connector domain.Connector) []domain.UIBlock
	// RenderWidget does the same for a widget of a kind of the plugin.
	RenderWidget(
		kind domain.WidgetKind, snapshot json.RawMessage, connector domain.Connector, widgetCfg json.RawMessage,
	) []domain.UIBlock
}

// AlertChannelPlugin tells people something, such as by mail.
type AlertChannelPlugin interface {
	Plugin

	// ValidateConfig and ValidateSecret are as for a ConnectorPlugin.
	ValidateConfig(raw json.RawMessage) error
	ValidateSecret(raw json.RawMessage) error

	// Test sends a message that says that it is a test, as far as the channel is set up, and says what is
	// there.
	Test(ctx context.Context, cfg, secret json.RawMessage) (TestResult, error)
	// Send returns once the other side has taken the message, with what is needed to refer to it later, if
	// anything. A domain.InvalidError means that it is of no use to try again, and an error that wraps
	// domain.ErrChatGone that the chat is to be unlinked. No error may have a credential in it.
	Send(ctx context.Context, cfg, secret json.RawMessage, message domain.AlertMessage) (domain.AlertRefs, error)
}

// TestResult is how a connection that works looks.
type TestResult struct {
	// Message says what answered, such as its name and version.
	Message   string
	LatencyMS *int
}

// PollResult is what a system said.
type PollResult struct {
	Status domain.Status
	// Reason says why the status is not ok.
	Reason    string
	LatencyMS *int
	// Payload is a JSON object for the pages to show.
	Payload json.RawMessage
	// Samples are the numbers to keep over time. The latency is added to them by itself.
	Samples []domain.MetricSample
}

// Guarded calls a plugin and turns a panic into an error: what somebody else's code does with what
// another machine sent must not take the whole server down.
func Guarded(plugin string, call func()) (err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("plugin %s panicked: %v", plugin, cause)
		}
	}()

	call()

	return nil
}
