package pluginsdk

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"runtime/debug"
	"slices"

	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// method is one of the calls of the protocol.
type method struct {
	// able says whether the plugin has what the call is about.
	able func(Plugin) bool
	run  func(context.Context, Plugin, request) (any, error)
}

// for a plugin that is a T.
func on[T any](run func(ctx context.Context, plugin T, in request) (any, error)) method {
	return method{
		able: func(plugin Plugin) bool {
			_, ok := plugin.(T)

			return ok
		},
		run: func(ctx context.Context, plugin Plugin, in request) (any, error) { return run(ctx, plugin.(T), in) },
	}
}

// methods are the calls by their names. Those of plugin.proto are the same.
func methods() map[string]method {
	return map[string]method{
		"Manifest": on(func(_ context.Context, plugin Plugin, _ request) (any, error) {
			return description{Manifest: plugin.Manifest(), Methods: methodsOf(plugin)}, nil
		}),
		"ValidateConfig": on(func(_ context.Context, plugin Validator, in request) (any, error) {
			return nil, plugin.ValidateConfig(in.Config)
		}),
		"ValidateSecret": on(func(_ context.Context, plugin Validator, in request) (any, error) {
			return nil, plugin.ValidateSecret(in.Secret)
		}),
		"Endpoint": on(func(_ context.Context, plugin EndpointProvider, in request) (any, error) {
			return plugin.Endpoint(in.Config), nil
		}),
		"Test": on(func(ctx context.Context, plugin ConnectorPlugin, in request) (any, error) {
			return plugin.Test(ctx, in.Config, in.Secret)
		}),
		"Poll": on(func(ctx context.Context, plugin ConnectorPlugin, in request) (any, error) {
			return plugin.Poll(ctx, in.Config, in.Secret)
		}),
		"ExtractSignals": on(func(_ context.Context, plugin SignalExtractor, in request) (any, error) {
			return plugin.ExtractSignals(in.Payload, in.connector()), nil
		}),
		"SearchItems": on(func(_ context.Context, plugin Searcher, in request) (any, error) {
			return plugin.SearchItems(in.Payload, in.connector()), nil
		}),
		"ValidateEmbedConfig": on(func(_ context.Context, plugin EmbedSanitizer, in request) (any, error) {
			return nil, plugin.ValidateEmbedConfig(in.Kind, in.Config, in.embed())
		}),
		"SanitizeEmbed": on(func(_ context.Context, plugin EmbedSanitizer, in request) (any, error) {
			return plugin.SanitizeEmbed(in.Kind, in.latest(), in.Hour, in.Config, in.embed())
		}),
		"RenderBadge": on(func(_ context.Context, plugin BadgeRenderer, in request) (any, error) {
			badge, ok := plugin.RenderBadge(in.Kind, in.latest(), in.Config, in.embed())
			if !ok {
				return nil, nil
			}

			return badge, nil
		}),
		"ActionAllowed": on(func(_ context.Context, plugin ActionExecutor, in request) (any, error) {
			return plugin.ActionAllowed(in.Name, in.Config), nil
		}),
		"DescribeAction": on(func(_ context.Context, plugin ActionDescriber, in request) (any, error) {
			about, err := plugin.DescribeAction(in.action())

			return described{ActionDescription: about, Refusal: failureOf(about.Refusal)}, err
		}),
		"ExecuteAction": on(func(ctx context.Context, plugin ActionExecutor, in request) (any, error) {
			return plugin.ExecuteAction(ctx, in.action())
		}),
		"ExecuteQuery": on(func(ctx context.Context, plugin QueryExecutor, in request) (any, error) {
			return plugin.ExecuteQuery(ctx, in.query())
		}),
		"RenderPage": on(func(_ context.Context, plugin UIProvider, in request) (any, error) {
			return plugin.RenderPage(in.Payload, in.connector()), nil
		}),
		"RenderWidget": on(func(_ context.Context, plugin UIProvider, in request) (any, error) {
			return plugin.RenderWidget(in.Kind, in.Payload, in.connector(), in.WidgetConfig), nil
		}),
		"AlertTest": on(func(ctx context.Context, plugin AlertChannelPlugin, in request) (any, error) {
			return plugin.Test(ctx, in.Config, in.Secret)
		}),
		"AlertSend": on(func(ctx context.Context, plugin AlertChannelPlugin, in request) (any, error) {
			return plugin.Send(ctx, in.Config, in.Secret, in.message())
		}),
	}
}

func methodsOf(plugin Plugin) []string {
	able := []string{}

	for name, method := range methods() {
		if method.able(plugin) {
			able = append(able, name)
		}
	}

	slices.Sort(able)

	return able
}

func valueOf[T any](value *T) T {
	if value == nil {
		var none T

		return none
	}

	return *value
}

func (r request) connector() Connector  { return valueOf(r.Connector) }
func (r request) latest() Snapshot      { return valueOf(r.Latest) }
func (r request) embed() EmbedConfig    { return valueOf(r.Embed) }
func (r request) action() ActionRequest { return valueOf(r.Action) }
func (r request) query() QueryRequest   { return valueOf(r.Query) }
func (r request) message() AlertMessage { return valueOf(r.Message) }

// answer runs one call. What goes wrong within the plugin is a part of the answer.
func answer(ctx context.Context, plugin Plugin, name string, method method, raw []byte) (out []byte, err error) {
	if !method.able(plugin) {
		return nil, status.Error(codes.Unimplemented, ErrUnsupported.Error())
	}

	// One call that goes wrong must not take the others with it.
	defer func() {
		if cause := recover(); cause != nil {
			fmt.Fprintf(os.Stderr, "%s panicked: %v\n%s", name, cause, debug.Stack())

			out, err = nil, status.Errorf(codes.Internal, "%s panicked: %v", name, cause)
		}
	}()

	var in request
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, status.Error(codes.InvalidArgument, "the request is no JSON object")
	}

	result, failed := method.run(ctx, plugin, in)
	answer := reply{Error: failureOf(failed)}

	if result != nil {
		if answer.Result, err = json.Marshal(finite(result)); err != nil {
			return nil, status.Errorf(codes.Internal, "the result of %s cannot be encoded: %v", name, err)
		}
	}

	return json.Marshal(answer)
}

// service describes the calls to gRPC. Each takes and returns a google.protobuf.BytesValue with JSON in it.
func service() *grpc.ServiceDesc {
	described := &grpc.ServiceDesc{ServiceName: serviceName, HandlerType: (*Plugin)(nil), Metadata: "plugin.proto"}
	all := methods()

	for _, name := range slices.Sorted(maps.Keys(all)) {
		method := all[name]

		described.Methods = append(described.Methods, grpc.MethodDesc{MethodName: name, Handler: func(
			plugin any, ctx context.Context, decode func(any) error, _ grpc.UnaryServerInterceptor,
		) (any, error) {
			in := &wrapperspb.BytesValue{}
			if err := decode(in); err != nil {
				return nil, err
			}

			out, err := answer(ctx, plugin.(Plugin), name, method, in.GetValue())
			if err != nil {
				return nil, err
			}

			return wrapperspb.Bytes(out), nil
		}})
	}

	return described
}

// grpcPlugin is how go-plugin sees a plugin: on one side the plugin itself, on the other a Client.
type grpcPlugin struct {
	goplugin.NetRPCUnsupportedPlugin

	plugin Plugin
}

func (p *grpcPlugin) GRPCServer(_ *goplugin.GRPCBroker, server *grpc.Server) error {
	server.RegisterService(service(), p.plugin)

	return nil
}

func (*grpcPlugin) GRPCClient(_ context.Context, _ *goplugin.GRPCBroker, conn *grpc.ClientConn) (any, error) {
	return NewClient(conn), nil
}
