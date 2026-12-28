package pluginsdk

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
)

// Serve runs a plugin until The Ark ends it. It is all that a main function has to do. It does not return
// if the plugin does not have what its manifest claims, or if it is not The Ark that has started it.
func Serve(plugin Plugin) {
	if err := Check(plugin); err != nil {
		fmt.Fprintln(os.Stderr, "this plugin cannot work:", err)
		os.Exit(1)
	}

	stayWithinLimits()

	goplugin.Serve(&goplugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         goplugin.PluginSet{pluginName: &grpcPlugin{plugin: plugin}},
		GRPCServer: func(options []grpc.ServerOption) *grpc.Server {
			return grpc.NewServer(append(options, grpc.MaxRecvMsgSize(maxMessage), grpc.MaxSendMsgSize(maxMessage))...)
		},
		Logger: hclog.New(&hclog.LoggerOptions{Level: hclog.Warn, Output: os.Stderr}),
	})
}

// Check says whether a plugin has the methods for what its manifest claims. Serve asks this first, and a
// test can too.
func Check(plugin Plugin) error {
	manifest, able := plugin.Manifest(), methodsOf(plugin)

	needs := func(what string, methods ...string) error {
		for _, method := range methods {
			if !slices.Contains(able, method) {
				return fmt.Errorf("%s needs the method %s", what, method)
			}
		}

		return nil
	}

	var problems []error

	switch manifest.Category {
	case CategoryConnector:
		problems = append(problems, needs("a connector", "ValidateConfig", "ValidateSecret", "Test", "Poll"))
	case CategoryAlertChannel:
		problems = append(problems, needs("an alert channel", "ValidateConfig", "ValidateSecret", "AlertTest", "AlertSend"))
	case CategoryWidget:
	default:
		problems = append(problems, fmt.Errorf("there is no category %q", manifest.Category))
	}

	for _, capability := range manifest.Capabilities {
		wanted, ok := map[Capability][]string{
			CapabilityPoll:      {"Poll"},
			CapabilitySignals:   {"ExtractSignals"},
			CapabilitySearch:    {"SearchItems"},
			CapabilityActions:   {"ActionAllowed", "ExecuteAction"},
			CapabilityQueries:   {"ExecuteQuery"},
			CapabilityEmbeds:    {"ValidateEmbedConfig", "SanitizeEmbed"},
			CapabilityBadges:    {"RenderBadge"},
			CapabilityUIBlocks:  {"RenderPage", "RenderWidget"},
			CapabilityAlertSend: {"AlertSend"},
		}[capability]
		if !ok {
			problems = append(problems, fmt.Errorf("there is no capability %q", capability))
		}

		problems = append(problems, needs("the capability "+string(capability), wanted...))
	}

	return errors.Join(problems...)
}
