// Package pluginsdk is for writing plugins of The Ark in Go.
//
// A plugin is a program of its own, which The Ark starts and talks to over gRPC. It is a type that says
// what it is in a Manifest and has the methods of one of the interfaces below, and a main function that
// hands it to Serve:
//
//	func main() { pluginsdk.Serve(&weather{}) }
//
// A plugin that reads from a system is a ConnectorPlugin, and one that tells people something an
// AlertChannelPlugin. The other interfaces are optional, and go along with a capability in the manifest.
//
// Configs, secrets and payloads are JSON objects whose fields are up to the plugin. What a plugin writes
// to its standard error goes into the log of The Ark, so credentials must not be in there.
package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Plugin is what every plugin is.
type Plugin interface {
	// Manifest says what the plugin is and can do. It must be the same every time.
	Manifest() Manifest
}

// Validator is what ConnectorPlugin and AlertChannelPlugin have in common.
type Validator interface {
	Plugin

	// ValidateConfig says what is wrong with a config, with an InvalidError. It has to refuse fields it
	// does not know, so that a credential in the wrong place is not stored in the clear: see Decode.
	ValidateConfig(config json.RawMessage) error
	// ValidateSecret does the same for a secret. A plugin that needs none accepts {}.
	ValidateSecret(secret json.RawMessage) error
}

// ConnectorPlugin knows how to read from one kind of system.
type ConnectorPlugin interface {
	Validator

	// Test tries the connection and says what is there.
	Test(ctx context.Context, config, secret json.RawMessage) (TestResult, error)
	// Poll reads the system once. An error means that it did not answer; one that answered but is not well
	// is a result with another status than ok.
	Poll(ctx context.Context, config, secret json.RawMessage) (PollResult, error)
}

// AlertChannelPlugin tells people something, such as by mail.
type AlertChannelPlugin interface {
	Validator

	// Test sends a message that says that it is a test, and says what is there.
	Test(ctx context.Context, config, secret json.RawMessage) (TestResult, error)
	// Send returns once the other side has taken the message, with what is needed to refer to it later, if
	// anything. An InvalidError means that it is of no use to try again, and a RateLimitError when to.
	Send(ctx context.Context, config, secret json.RawMessage, message AlertMessage) (AlertRefs, error)
}

// EndpointProvider is for a ConnectorPlugin or an AlertChannelPlugin that can tell where a config leads.
// Saved credentials are dropped when that changes. Without it, any change to the config counts.
type EndpointProvider interface {
	// Endpoint returns everything that decides who receives the credentials, such as the address and
	// whether its certificate is checked.
	Endpoint(config json.RawMessage) string
}

// SignalExtractor finds what alert rules can look at. It needs CapabilitySignals.
type SignalExtractor interface {
	// ExtractSignals reads the payload of a snapshot. What is not known is left out.
	ExtractSignals(payload json.RawMessage, connector Connector) []Signal
}

// Searcher lists what the command palette can find. It needs CapabilitySearch.
type Searcher interface {
	SearchItems(payload json.RawMessage, connector Connector) []SearchItem
}

// EmbedSanitizer decides what strangers get to see: whatever it returns is public. It needs
// CapabilityEmbeds and PermissionEmbedsPublic.
type EmbedSanitizer interface {
	// ValidateEmbedConfig says whether an embed fits the connector it is about.
	ValidateEmbedConfig(kind string, connectorConfig json.RawMessage, config EmbedConfig) error
	// SanitizeEmbed copies what may be public out of the last snapshot. The hour is empty unless the spec
	// of the kind asks for it.
	SanitizeEmbed(kind string, latest Snapshot, hour []Snapshot, connectorConfig json.RawMessage, config EmbedConfig) (EmbedView, error)
}

// BadgeRenderer says the most important thing about an embed in a few words, which are public too. It
// needs CapabilityBadges and PermissionEmbedsPublic.
type BadgeRenderer interface {
	// RenderBadge is not ok if there is nothing to say.
	RenderBadge(kind string, latest Snapshot, connectorConfig json.RawMessage, config EmbedConfig) (badge Badge, ok bool)
}

// ActionExecutor does something with what a connector leads to. It needs CapabilityActions and
// PermissionActionsExecute.
type ActionExecutor interface {
	// ActionAllowed says whether the config has the action turned on.
	ActionAllowed(action string, config json.RawMessage) bool
	// ExecuteAction does it. An error that is an InvalidError or ErrNotRead means that nothing was done;
	// after any other, nobody knows.
	ExecuteAction(ctx context.Context, request ActionRequest) (ActionResult, error)
}

// ActionDescriber is for an ActionExecutor that can tell what a request is about before it does anything.
// Without it, the audit log has the names of the parameters alone.
type ActionDescriber interface {
	// DescribeAction gets the request without the secret. An InvalidError means that the request makes no
	// sense by itself.
	DescribeAction(request ActionRequest) (ActionDescription, error)
}

// QueryExecutor looks something up that is shown once, and not stored. It needs CapabilityQueries.
type QueryExecutor interface {
	ExecuteQuery(ctx context.Context, request QueryRequest) (QueryResult, error)
}

// UIProvider describes the page of a connector, and widgets. It needs CapabilityUIBlocks.
type UIProvider interface {
	// RenderPage describes the page of a connector from the payload of a snapshot.
	RenderPage(payload json.RawMessage, connector Connector) []Block
	// RenderWidget does the same for a widget of a kind of the plugin.
	RenderWidget(kind string, payload json.RawMessage, connector Connector, widgetConfig json.RawMessage) []Block
}

var (
	// ErrNotRead means that nobody knows yet what there is, as the connector was not polled since it was
	// last changed.
	ErrNotRead = errors.New("this connector was not read since it was last changed, poll it first")
	// ErrChatGone is wrapped by an AlertChannelPlugin when whoever it writes to does not want to hear from
	// it any more.
	ErrChatGone = errors.New("the chat does not take messages any more")
	// ErrUnsupported is what a Client returns for a method that the plugin does not have.
	ErrUnsupported = errors.New("the plugin cannot do this")
)

// InvalidError says what is wrong with an input, for the person who entered it.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// Invalid returns an InvalidError.
func Invalid(format string, args ...any) error {
	return &InvalidError{Reason: fmt.Sprintf(format, args...)}
}

// RateLimitError means that the other side wants to be left alone for a while.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("too many requests, try again in %s", e.RetryAfter)
}
