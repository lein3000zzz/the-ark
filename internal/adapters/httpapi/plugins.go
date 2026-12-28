package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

const pluginsPath = basePath + "/plugins"

var pluginsTag = []string{"Plugins"}

// PluginList is the plugins there are.
type PluginList struct {
	Plugins []domain.PluginManifest `json:"plugins" nullable:"false"`
	// Widgets and Embeds are what there is without any plugin.
	Widgets []domain.WidgetSpec `json:"widgets" nullable:"false" doc:"The kinds of widgets that need no plugin"`
	Embeds  []domain.EmbedSpec  `json:"embeds" nullable:"false" doc:"The kinds of embeds that need no plugin"`
}

type pluginsOutput struct{ Body PluginList }

type pluginOutput struct{ Body domain.PluginManifest }

// PluginActionRequest is something for a plugin to do.
type PluginActionRequest struct {
	Params    map[string]any `json:"params,omitempty" doc:"What else the action needs. The fields depend on the plugin"`
	Confirmed bool           `json:"confirmed,omitempty" doc:"Whether someone was asked if they mean it, which some actions need"`
}

// PluginActionReport is what came of it.
type PluginActionReport struct {
	Action  string         `json:"action"`
	Message string         `json:"message,omitempty" doc:"What there is to say"`
	Pending bool           `json:"pending" doc:"Whether it was accepted and goes on by itself"`
	Data    map[string]any `json:"data" doc:"What else came of it. The fields depend on the plugin"`
}

type pluginActionOutput struct{ Body PluginActionReport }

// PluginQueryRequest is something for a plugin to look up.
type PluginQueryRequest struct {
	Params map[string]any `json:"params,omitempty" doc:"What else the query needs. The fields depend on the plugin"`
}

// PluginQueryReport is what was found.
type PluginQueryReport struct {
	Query string         `json:"query"`
	Data  map[string]any `json:"data" doc:"The fields depend on the plugin"`
}

type pluginQueryOutput struct{ Body PluginQueryReport }

// ConnectorView is how a plugin describes the page of a connector, or a widget about it.
type ConnectorView struct {
	Plugin    string           `json:"plugin" doc:"The id of the plugin"`
	Supported bool             `json:"supported" doc:"Whether the plugin describes any pages. If not, there are no blocks"`
	Blocks    []domain.UIBlock `json:"blocks" nullable:"false"`
	UpdatedAt *time.Time       `json:"updated_at" doc:"When the connector was read. Null before that"`
}

type connectorViewOutput struct{ Body ConnectorView }

func (h *handlers) registerPlugins() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-plugins",
		Method:      http.MethodGet,
		Path:        pluginsPath,
		Summary:     "The plugins, and what they bring",
		Tags:        pluginsTag,
	}), h.listPlugins)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-plugin",
		Method:      http.MethodGet,
		Path:        pluginsPath + "/{id}",
		Summary:     "A plugin, and what it brings",
		Tags:        pluginsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.getPlugin)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "execute-connector-action",
		Method:      http.MethodPost,
		Path:        connectorsPath + "/{id}/actions/{action}",
		Summary:     "Have the plugin of a connector do something",
		Description: "The actions are the action_specs of the plugin. Most have to be allowed in the connector's config. Every request that makes sense by itself goes into the audit log, also when it is refused. " +
			"The connector is read again afterwards. Answers 424 when the system refuses or does not answer.",
		Tags: pluginsTag,
		Errors: []int{
			http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusFailedDependency,
		},
	}), h.executeAction)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "query-connector",
		Method:      http.MethodPost,
		Path:        connectorsPath + "/{id}/queries/{query}",
		Summary:     "Have the plugin of a connector look something up",
		Description: "The queries are the query_specs of the plugin. The answer is read each time, and not stored. " +
			"Answers 424 when the system refuses or does not answer.",
		Tags:   pluginsTag,
		Errors: []int{http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusFailedDependency},
	}), h.queryConnector)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "view-connector",
		Method:      http.MethodGet,
		Path:        connectorsPath + "/{id}/view",
		Summary:     "How the plugin of a connector shows it",
		Description: "Blocks of data, which the pages know how to draw. There is no markup in them.",
		Tags:        pluginsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.viewConnector)
}

func (h *handlers) listPlugins(context.Context, *struct{}) (*pluginsOutput, error) {
	return &pluginsOutput{Body: PluginList{
		Plugins: h.Connectors.Plugins(), Widgets: domain.CoreWidgetSpecs(), Embeds: domain.CoreEmbedSpecs(),
	}}, nil
}

func (h *handlers) getPlugin(ctx context.Context, in *struct {
	ID string `path:"id" maxLength:"32"`
},
) (*pluginOutput, error) {
	manifest, err := h.Connectors.Plugin(in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &pluginOutput{Body: manifest}, nil
}

func (h *handlers) executeAction(ctx context.Context, in *struct {
	ID     uuid.UUID `path:"id" format:"uuid"`
	Action string    `path:"action" maxLength:"32"`
	Body   PluginActionRequest
},
) (*pluginActionOutput, error) {
	params, err := objectFrom(in.Body.Params)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	result, err := h.Connectors.Execute(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID, telemetry.Command{
		Name: in.Action, Params: params, Confirmed: in.Body.Confirmed,
	})
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &pluginActionOutput{Body: PluginActionReport{
		Action: in.Action, Message: result.Message, Pending: result.Pending, Data: objectBody(result.Data),
	}}, nil
}

func (h *handlers) queryConnector(ctx context.Context, in *struct {
	ID    uuid.UUID `path:"id" format:"uuid"`
	Query string    `path:"query" maxLength:"32"`
	Body  PluginQueryRequest
},
) (*pluginQueryOutput, error) {
	params, err := objectFrom(in.Body.Params)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	result, err := h.Connectors.Query(ctx, in.ID, telemetry.Command{Name: in.Query, Params: params})
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &pluginQueryOutput{Body: PluginQueryReport{Query: in.Query, Data: objectBody(result.Data)}}, nil
}

func (h *handlers) viewConnector(ctx context.Context, in *struct {
	ID       uuid.UUID `path:"id" format:"uuid"`
	WidgetID uuid.UUID `query:"widget_id" format:"uuid" doc:"A widget of a kind that the plugin brings. Without it, this is about the page of the connector"`
},
) (*connectorViewOutput, error) {
	view, err := h.Connectors.View(ctx, in.ID, in.WidgetID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &connectorViewOutput{Body: ConnectorView{
		Plugin: view.Plugin, Supported: view.Supported, Blocks: view.Blocks, UpdatedAt: view.UpdatedAt,
	}}, nil
}
