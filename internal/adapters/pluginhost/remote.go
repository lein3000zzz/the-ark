package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

const (
	// quickly is how long a call may take that only thinks. Some of them are waited for in a transaction.
	quickly = 3 * time.Second
	// goneTimeout is how long to wait for the end of a plugin once it does not answer any more.
	goneTimeout = 2 * time.Second
)

var noSecret = json.RawMessage("{}")

var (
	_ ports.ConnectorPlugin    = (*remote)(nil)
	_ ports.ConnectorEndpoint  = (*remote)(nil)
	_ ports.SignalExtractor    = (*remote)(nil)
	_ ports.EmbedSanitizer     = (*remote)(nil)
	_ ports.BadgeRenderer      = (*remote)(nil)
	_ ports.ActionExecutor     = (*remote)(nil)
	_ ports.QueryExecutor      = (*remote)(nil)
	_ ports.UIProvider         = (*remote)(nil)
	_ ports.AlertChannelPlugin = (*remote)(nil)
	_ ports.ActionDescriber    = describing{}
)

// remote is a plugin in another process. It has every method there is, and the manifest says which of them
// are of use.
//
// Some methods cannot return an error. If the call does not get through they panic with it instead: whoever
// calls a plugin goes through ports.Guarded, which makes an error of that again. Without it, a plugin that
// has just ended would look like a system in which there is nothing.
type remote struct {
	client   *pluginsdk.Client
	runtime  *running
	manifest domain.PluginManifest
	methods  []string
	// secrets says whether it may have any.
	secrets bool
	// channel says that it is for alerts, and not a connector.
	channel bool
}

// describing is a remote that can say what an action is about. The core does that by itself for others.
type describing struct{ *remote }

// newRemote asks a plugin who it is, and makes sure that this is what was installed and allowed.
func newRemote(ctx context.Context, client *pluginsdk.Client, plugin domain.InstalledPlugin, runtime *running) (ports.Plugin, error) {
	ctx, cancel := context.WithTimeout(ctx, quickly)
	defer cancel()

	said, methods, err := client.Manifest(ctx)
	if err != nil {
		return nil, runtime.broken(ctx, err)
	}

	manifest, err := manifestOf(said)
	if err == nil {
		manifest, err = manifest.Normalize()
	}

	if err != nil {
		return nil, refuse(domain.ExternalCrashed, "what it says about itself makes no sense: %s", err)
	}

	if manifest.ID != plugin.ID {
		return nil, refuse(domain.ExternalCrashed, "it says that it is %q, and not %q", manifest.ID, plugin.ID)
	}

	if manifest.Category != plugin.Category {
		return nil, refuse(domain.ExternalCrashed, "it says that it is a %s, and not a %s", manifest.Category, plugin.Category)
	}

	if err := covered(manifest, plugin); err != nil {
		return nil, err
	}

	plain := &remote{
		client: client, runtime: runtime, manifest: manifest, methods: methods, secrets: plugin.May(domain.PermissionSecretsRead),
		channel: manifest.Category == domain.PluginAlertChannel,
	}

	if slices.Contains(methods, "DescribeAction") {
		return describing{plain}, nil
	}

	return plain, nil
}

// covered says whether a plugin was allowed to do what it brings.
func covered(manifest domain.PluginManifest, plugin domain.InstalledPlugin) error {
	for _, need := range []struct {
		permission domain.PluginPermission
		needed     bool
		what       string
	}{
		{domain.PermissionSecretsRead, len(manifest.SecretSchema) > 0, "credentials"},
		{domain.PermissionActionsExecute, manifest.Has(domain.CapabilityActions), "actions"},
		{domain.PermissionEmbedsPublic, manifest.Has(domain.CapabilityEmbeds) || manifest.Has(domain.CapabilityBadges), "embeds"},
	} {
		if need.needed && !plugin.May(need.permission) {
			return refuse(domain.ExternalCrashed, "it brings %s, but its %s does not ask for %s",
				need.what, domain.PluginBundleFile, need.permission)
		}
	}

	return nil
}

func (r *remote) Manifest() domain.PluginManifest { return r.manifest }

// failed turns an error of a call into one of the core.
func (r *remote) failed(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}

	var (
		invalid *pluginsdk.InvalidError
		limited *pluginsdk.RateLimitError
	)

	switch {
	case errors.As(err, &invalid):
		return domain.Invalid("%s", domain.CleanReason(invalid.Reason))
	case errors.As(err, &limited):
		return &domain.RateLimitError{RetryAfter: limited.RetryAfter}
	case errors.Is(err, pluginsdk.ErrNotRead):
		return domain.ErrNotRead
	case errors.Is(err, pluginsdk.ErrChatGone):
		return fmt.Errorf("%w: %s", domain.ErrChatGone, domain.CleanReason(err.Error()))
	}

	answer, ok := status.FromError(err)
	if !ok {
		return err
	}

	switch answer.Code() {
	case codes.DeadlineExceeded:
		return fmt.Errorf("the plugin took too long: %w", context.DeadlineExceeded)
	case codes.Unavailable, codes.Canceled:
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// By the time that this returns, it is known that the plugin is gone, if it is.
		select {
		case <-r.runtime.done:
		case <-time.After(goneTimeout):
		case <-ctx.Done():
		}

		return errors.New("the plugin has stopped")
	case codes.ResourceExhausted:
		return errors.New("the plugin answered with too much")
	default:
		return errors.New(domain.CleanReason(answer.Message()))
	}
}

// think makes a call that has no context of its own, and does not ask anyone else.
func think[T any](r *remote, call func(ctx context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(context.Background(), quickly)
	defer cancel()

	result, err := call(ctx)

	return result, r.failed(ctx, err)
}

// must is think for a method that cannot return an error.
func must[T any](r *remote, call func(ctx context.Context) (T, error)) T {
	result, err := think(r, call)
	if err != nil {
		panic(err)
	}

	return result
}

type none struct{}

// secret is what the plugin gets of a secret, which is nothing unless it may have it.
func (r *remote) secret(raw json.RawMessage) json.RawMessage {
	if !r.secrets || len(raw) == 0 {
		return noSecret
	}

	// Whatever it does with it, it does not end up in the log.
	r.runtime.output.given(raw)

	return raw
}

func (r *remote) ValidateConfig(raw json.RawMessage) error {
	_, err := think(r, func(ctx context.Context) (none, error) { return none{}, r.client.ValidateConfig(ctx, raw) })

	return err
}

func (r *remote) ValidateSecret(raw json.RawMessage) error {
	if clean, err := domain.CleanObject(raw); !r.secrets && (err != nil || string(clean) != string(noSecret)) {
		return domain.Invalid("this plugin was not allowed to have credentials")
	}

	_, err := think(r, func(ctx context.Context) (none, error) { return none{}, r.client.ValidateSecret(ctx, r.secret(raw)) })

	return err
}

// Endpoint is the whole config for a plugin that does not say where it leads. If it cannot be asked, it is
// something else every time: rather enter credentials once more than send them to someone else.
func (r *remote) Endpoint(cfg json.RawMessage) string {
	if !slices.Contains(r.methods, "Endpoint") {
		if clean, err := domain.CleanObject(cfg); err == nil {
			return string(clean)
		}

		return uuid.NewString()
	}

	endpoint, err := think(r, func(ctx context.Context) (string, error) { return r.client.Endpoint(ctx, cfg) })
	if err != nil {
		return uuid.NewString()
	}

	return endpoint
}

func (r *remote) Test(ctx context.Context, cfg, secret json.RawMessage) (ports.TestResult, error) {
	test := r.client.Test
	if r.channel {
		test = r.client.AlertTest
	}

	result, err := test(ctx, cfg, r.secret(secret))

	return ports.TestResult{Message: result.Message, LatencyMS: result.LatencyMS}, r.failed(ctx, err)
}

func (r *remote) Poll(ctx context.Context, cfg, secret json.RawMessage) (ports.PollResult, error) {
	result, err := r.client.Poll(ctx, cfg, r.secret(secret))

	return pollOf(result), r.failed(ctx, err)
}

func (r *remote) SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem {
	return each(must(r, func(ctx context.Context) ([]pluginsdk.SearchItem, error) {
		return r.client.SearchItems(ctx, snapshot, connectorFor(connector))
	}), searchItemOf)
}

func (r *remote) ExtractSignals(snapshot json.RawMessage, connector domain.Connector) []domain.Signal {
	return each(must(r, func(ctx context.Context) ([]pluginsdk.Signal, error) {
		return r.client.ExtractSignals(ctx, snapshot, connectorFor(connector))
	}), signalOf)
}

func (r *remote) ValidateEmbedConfig(kind domain.EmbedKind, connectorCfg json.RawMessage, embedCfg domain.EmbedConfig) error {
	_, err := think(r, func(ctx context.Context) (none, error) {
		return none{}, r.client.ValidateEmbedConfig(ctx, string(kind), connectorCfg, pluginsdk.EmbedConfig(embedCfg))
	})

	return err
}

func (r *remote) SanitizeEmbed(
	kind domain.EmbedKind, latest domain.Snapshot, hour []domain.Snapshot, connectorCfg json.RawMessage, embedCfg domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	view, err := think(r, func(ctx context.Context) (pluginsdk.EmbedView, error) {
		return r.client.SanitizeEmbed(ctx, string(kind), snapshotFor(latest), each(hour, snapshotFor), connectorCfg, pluginsdk.EmbedConfig(embedCfg))
	})
	if err != nil {
		return domain.EmbedPluginView{}, err
	}

	blocks, err := blocksOf(view.Blocks)

	return domain.EmbedPluginView{Status: domain.Status(view.Status), Data: view.Data, Blocks: blocks}, err
}

func (r *remote) RenderBadge(
	kind domain.EmbedKind, latest domain.Snapshot, connectorCfg json.RawMessage, embedCfg domain.EmbedConfig,
) (label, value, tone string, ok bool) {
	badge := must(r, func(ctx context.Context) (*pluginsdk.Badge, error) {
		badge, ok, err := r.client.RenderBadge(ctx, string(kind), snapshotFor(latest), connectorCfg, pluginsdk.EmbedConfig(embedCfg))
		if !ok {
			return nil, err
		}

		return &badge, err
	})
	if badge == nil {
		return "", "", "", false
	}

	return badge.Label, badge.Value, string(badge.Tone), true
}

func (r *remote) ActionAllowed(action string, cfg json.RawMessage) bool {
	return must(r, func(ctx context.Context) (bool, error) { return r.client.ActionAllowed(ctx, action, cfg) })
}

func (r *remote) ExecuteAction(ctx context.Context, request domain.PluginActionRequest) (domain.PluginActionResult, error) {
	wanted := actionFor(request)
	wanted.Secret = r.secret(request.Secret)

	result, err := r.client.ExecuteAction(ctx, wanted)

	return domain.PluginActionResult(result), r.failed(ctx, err)
}

func (r describing) DescribeAction(request domain.PluginActionRequest) (domain.PluginActionDescription, error) {
	about, err := think(r.remote, func(ctx context.Context) (pluginsdk.ActionDescription, error) {
		return r.client.DescribeAction(ctx, actionFor(request))
	})

	return domain.PluginActionDescription{
		Details: about.Details, Harmless: about.Harmless, OffReason: about.OffReason, Refusal: r.failed(context.Background(), about.Refusal),
	}, err
}

func (r *remote) ExecuteQuery(ctx context.Context, request domain.PluginQueryRequest) (domain.PluginQueryResult, error) {
	result, err := r.client.ExecuteQuery(ctx, pluginsdk.QueryRequest{
		Query: request.Query, Params: request.Params, Connector: connectorFor(request.Connector), Config: request.Config,
		Secret: r.secret(request.Secret),
	})

	return domain.PluginQueryResult{Data: result.Data}, r.failed(ctx, err)
}

func (r *remote) RenderPage(snapshot json.RawMessage, connector domain.Connector) []domain.UIBlock {
	return must(r, func(ctx context.Context) ([]domain.UIBlock, error) {
		blocks, err := r.client.RenderPage(ctx, snapshot, connectorFor(connector))
		if err != nil {
			return nil, err
		}

		return blocksOf(blocks)
	})
}

func (r *remote) RenderWidget(
	kind domain.WidgetKind, snapshot json.RawMessage, connector domain.Connector, widgetCfg json.RawMessage,
) []domain.UIBlock {
	return must(r, func(ctx context.Context) ([]domain.UIBlock, error) {
		blocks, err := r.client.RenderWidget(ctx, string(kind), snapshot, connectorFor(connector), widgetCfg)
		if err != nil {
			return nil, err
		}

		return blocksOf(blocks)
	})
}

func (r *remote) Send(ctx context.Context, cfg, secret json.RawMessage, message domain.AlertMessage) (domain.AlertRefs, error) {
	refs, err := r.client.AlertSend(ctx, cfg, r.secret(secret), messageFor(message))

	return domain.AlertRefs(refs), r.failed(ctx, err)
}
