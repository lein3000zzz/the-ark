package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// Client calls a plugin. The Ark has one for each that runs, and the tests of a plugin can use one too.
//
// What the plugin says is wrong comes back as one of the errors of this package. All others are those of
// gRPC, and mean that the call itself did not work.
type Client struct{ conn grpc.ClientConnInterface }

// NewClient returns a Client for a connection to a plugin.
func NewClient(conn grpc.ClientConnInterface) *Client { return &Client{conn: conn} }

// Plugins is what a host gives to go-plugin.
func Plugins() goplugin.PluginSet { return goplugin.PluginSet{pluginName: &grpcPlugin{}} }

// Dispense returns the Client of a plugin that go-plugin has started.
func Dispense(protocol goplugin.ClientProtocol) (*Client, error) {
	raw, err := protocol.Dispense(pluginName)
	if err != nil {
		return nil, fmt.Errorf("connect to the plugin: %w", err)
	}

	client, ok := raw.(*Client)
	if !ok {
		return nil, fmt.Errorf("connect to the plugin: got a %T", raw)
	}

	return client, nil
}

// Register adds a plugin to a server, for a test that does without a process.
func Register(server grpc.ServiceRegistrar, plugin Plugin) { server.RegisterService(service(), plugin) }

// call returns what the plugin made of a call, along with the error that the plugin returned. With any
// other error there is no result.
func call[T any](ctx context.Context, c *Client, name string, in request) (result T, err error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return result, fmt.Errorf("encode the request: %w", err)
	}

	out := &wrapperspb.BytesValue{}

	if err := c.conn.Invoke(ctx, "/"+serviceName+"/"+name, wrapperspb.Bytes(raw), out,
		grpc.MaxCallRecvMsgSize(maxMessage), grpc.MaxCallSendMsgSize(maxMessage)); err != nil {
		if status.Code(err) == codes.Unimplemented {
			return result, ErrUnsupported
		}

		return result, err
	}

	var answer reply
	if err := json.Unmarshal(out.GetValue(), &answer); err != nil {
		return result, fmt.Errorf("the plugin answered with something unexpected: %w", err)
	}

	limit := maxParts
	if name == "Poll" || name == "ExecuteAction" || name == "ExecuteQuery" {
		limit = maxPartsRaw
	}

	if parts(answer.Result) > limit {
		return result, errTooMuch
	}

	if len(answer.Result) > 0 {
		if err := json.Unmarshal(answer.Result, &result); err != nil {
			var none T

			return none, fmt.Errorf("the plugin answered with something unexpected: %w", err)
		}
	}

	return result, answer.Error.err()
}

var errTooMuch = errors.New("the plugin answered with too much")

// parts is about how many values there are in JSON, which has to be valid.
func parts(raw []byte) (count int) {
	inText := false

	for i := 0; i < len(raw); i++ {
		switch letter := raw[i]; {
		case inText && letter == '\\':
			// Whatever comes next does not end the text.
			i++
		case letter == '"':
			inText = !inText
		case !inText && (letter == ',' || letter == '[' || letter == '{'):
			count++
		}
	}

	return count
}

// nothing is the result of a call that has none.
type nothing = json.RawMessage

// Manifest returns what the plugin says about itself, and the names of the methods that it has.
func (c *Client) Manifest(ctx context.Context) (Manifest, []string, error) {
	about, err := call[description](ctx, c, "Manifest", request{})

	return about.Manifest, about.Methods, err
}

// ValidateConfig calls the method of that name.
func (c *Client) ValidateConfig(ctx context.Context, config json.RawMessage) error {
	_, err := call[nothing](ctx, c, "ValidateConfig", request{Config: config})

	return err
}

// ValidateSecret calls the method of that name.
func (c *Client) ValidateSecret(ctx context.Context, secret json.RawMessage) error {
	_, err := call[nothing](ctx, c, "ValidateSecret", request{Secret: secret})

	return err
}

// Endpoint calls the method of that name.
func (c *Client) Endpoint(ctx context.Context, config json.RawMessage) (string, error) {
	return call[string](ctx, c, "Endpoint", request{Config: config})
}

// Test calls the method of that name of a ConnectorPlugin.
func (c *Client) Test(ctx context.Context, config, secret json.RawMessage) (TestResult, error) {
	return call[TestResult](ctx, c, "Test", request{Config: config, Secret: secret})
}

// Poll calls the method of that name.
func (c *Client) Poll(ctx context.Context, config, secret json.RawMessage) (PollResult, error) {
	return call[PollResult](ctx, c, "Poll", request{Config: config, Secret: secret})
}

// ExtractSignals calls the method of that name.
func (c *Client) ExtractSignals(ctx context.Context, payload json.RawMessage, connector Connector) ([]Signal, error) {
	return call[[]Signal](ctx, c, "ExtractSignals", request{Payload: payload, Connector: &connector})
}

// SearchItems calls the method of that name.
func (c *Client) SearchItems(ctx context.Context, payload json.RawMessage, connector Connector) ([]SearchItem, error) {
	return call[[]SearchItem](ctx, c, "SearchItems", request{Payload: payload, Connector: &connector})
}

// ValidateEmbedConfig calls the method of that name.
func (c *Client) ValidateEmbedConfig(ctx context.Context, kind string, connectorConfig json.RawMessage, config EmbedConfig) error {
	_, err := call[nothing](ctx, c, "ValidateEmbedConfig", request{Kind: kind, Config: connectorConfig, Embed: &config})

	return err
}

// SanitizeEmbed calls the method of that name.
func (c *Client) SanitizeEmbed(
	ctx context.Context, kind string, latest Snapshot, hour []Snapshot, connectorConfig json.RawMessage, config EmbedConfig,
) (EmbedView, error) {
	return call[EmbedView](ctx, c, "SanitizeEmbed", request{
		Kind: kind, Latest: &latest, Hour: hour, Config: connectorConfig, Embed: &config,
	})
}

// RenderBadge calls the method of that name.
func (c *Client) RenderBadge(
	ctx context.Context, kind string, latest Snapshot, connectorConfig json.RawMessage, config EmbedConfig,
) (badge Badge, ok bool, err error) {
	found, err := call[*Badge](ctx, c, "RenderBadge", request{Kind: kind, Latest: &latest, Config: connectorConfig, Embed: &config})

	return valueOf(found), found != nil, err
}

// ActionAllowed calls the method of that name.
func (c *Client) ActionAllowed(ctx context.Context, action string, config json.RawMessage) (bool, error) {
	return call[bool](ctx, c, "ActionAllowed", request{Name: action, Config: config})
}

// DescribeAction calls the method of that name.
func (c *Client) DescribeAction(ctx context.Context, action ActionRequest) (ActionDescription, error) {
	about, err := call[described](ctx, c, "DescribeAction", request{Action: &action})
	about.ActionDescription.Refusal = about.Refusal.err()

	return about.ActionDescription, err
}

// ExecuteAction calls the method of that name. There can be a result along with an error.
func (c *Client) ExecuteAction(ctx context.Context, action ActionRequest) (ActionResult, error) {
	return call[ActionResult](ctx, c, "ExecuteAction", request{Action: &action})
}

// ExecuteQuery calls the method of that name.
func (c *Client) ExecuteQuery(ctx context.Context, query QueryRequest) (QueryResult, error) {
	return call[QueryResult](ctx, c, "ExecuteQuery", request{Query: &query})
}

// RenderPage calls the method of that name.
func (c *Client) RenderPage(ctx context.Context, payload json.RawMessage, connector Connector) ([]Block, error) {
	return call[[]Block](ctx, c, "RenderPage", request{Payload: payload, Connector: &connector})
}

// RenderWidget calls the method of that name.
func (c *Client) RenderWidget(
	ctx context.Context, kind string, payload json.RawMessage, connector Connector, widgetConfig json.RawMessage,
) ([]Block, error) {
	return call[[]Block](ctx, c, "RenderWidget", request{
		Kind: kind, Payload: payload, Connector: &connector, WidgetConfig: widgetConfig,
	})
}

// AlertTest calls Test of an AlertChannelPlugin.
func (c *Client) AlertTest(ctx context.Context, config, secret json.RawMessage) (TestResult, error) {
	return call[TestResult](ctx, c, "AlertTest", request{Config: config, Secret: secret})
}

// AlertSend calls Send of an AlertChannelPlugin.
func (c *Client) AlertSend(ctx context.Context, config, secret json.RawMessage, message AlertMessage) (AlertRefs, error) {
	return call[AlertRefs](ctx, c, "AlertSend", request{Config: config, Secret: secret, Message: &message})
}
