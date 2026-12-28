package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

const connectorsPath = basePath + "/connectors"

var connectorsTag = []string{"Connectors"}

// ConnectorSettings is a connector as it is entered.
type ConnectorSettings struct {
	Name            string         `json:"name" minLength:"1" maxLength:"100"`
	Enabled         *bool          `json:"enabled,omitempty" doc:"Whether it is polled, which it is unless this says otherwise"`
	Config          map[string]any `json:"config,omitempty" doc:"Where the system is, and what to read there. The fields depend on the kind. proxmox: base_url, tls_skip_verify, allow_power_actions. tailscale: tailnet, auth_mode, base_url, expiry_warn_days. grafana: base_url, tls_skip_verify, dashboard_tag, starred_only, and up to 12 queries, each with id, title, datasource_uid, expr, unit and legend. cliproxy: base_url, tls_skip_verify, allow_management_actions"`
	Secret          map[string]any `json:"secret,omitempty" writeOnly:"true" doc:"The credentials, which are never shown again. proxmox: token_id, token_secret. tailscale: client_id and client_secret, or api_key. grafana: service_account_token. cliproxy: management_key. Empty keeps the saved ones, unless the connector now leads somewhere else"`
	PollIntervalSec int            `json:"poll_interval_sec,omitempty" minimum:"10" maximum:"86400" default:"30"`
}

func (r ConnectorSettings) input() (telemetry.ConnectorInput, error) {
	config, err := objectFrom(r.Config)
	if err != nil {
		return telemetry.ConnectorInput{}, err
	}

	secret, err := objectFrom(r.Secret)
	if err != nil {
		return telemetry.ConnectorInput{}, err
	}

	return telemetry.ConnectorInput{
		Name:            r.Name,
		Enabled:         r.Enabled == nil || *r.Enabled,
		Config:          config,
		PollIntervalSec: r.PollIntervalSec,
		Secret:          secret,
	}, nil
}

// ConnectorRequest is a new connector.
type ConnectorRequest struct {
	Kind string `json:"kind" enum:"proxmox,tailscale,grafana,cliproxy"`

	ConnectorSettings
}

// ConnectorBody is a connector and how its last poll went. The credentials are never shown.
type ConnectorBody struct {
	ID              uuid.UUID      `json:"id" format:"uuid"`
	Kind            string         `json:"kind" enum:"proxmox,tailscale,grafana,cliproxy"`
	Name            string         `json:"name"`
	Enabled         bool           `json:"enabled"`
	Config          map[string]any `json:"config"`
	HasSecret       bool           `json:"has_secret" doc:"Whether credentials are saved"`
	PollIntervalSec int            `json:"poll_interval_sec"`
	LastStatus      string         `json:"last_status" enum:"unknown,ok,degraded,error"`
	LastError       string         `json:"last_error"`
	LastPolledAt    *time.Time     `json:"last_polled_at" doc:"Null before the first poll"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

type connectorOutput struct{ Body ConnectorBody }

// ConnectorList is the connectors, the oldest first.
type ConnectorList struct {
	Connectors []ConnectorBody `json:"connectors" nullable:"false"`
	Available  []string        `json:"available" nullable:"false" doc:"The kinds that this version can connect to"`
}

type connectorsOutput struct{ Body ConnectorList }

// SnapshotBody is what a system said at one time.
type SnapshotBody struct {
	Status     string         `json:"status" enum:"ok,degraded,error"`
	LatencyMS  *int           `json:"latency_ms" doc:"Null when there was no answer"`
	Payload    map[string]any `json:"payload" doc:"The fields depend on the kind of connector"`
	RecordedAt time.Time      `json:"recorded_at"`
}

// ConnectorReport is a connector and what it said last.
type ConnectorReport struct {
	Connector ConnectorBody `json:"connector"`
	Snapshot  *SnapshotBody `json:"snapshot,omitempty" doc:"Missing before the first poll"`
}

type connectorReportOutput struct{ Body ConnectorReport }

// ConnectorTestReport is how a test went.
type ConnectorTestReport struct {
	OK        bool   `json:"ok"`
	Message   string `json:"message,omitempty" doc:"What answered"`
	LatencyMS *int   `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty" doc:"Why it did not work"`
}

type connectorTestOutput struct{ Body ConnectorTestReport }

func (h *handlers) registerConnectors() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-connectors",
		Method:      http.MethodGet,
		Path:        connectorsPath,
		Summary:     "The connectors",
		Tags:        connectorsTag,
	}), h.listConnectors)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "create-connector",
		Method:        http.MethodPost,
		Path:          connectorsPath,
		Summary:       "Add a connector",
		Tags:          connectorsTag,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnprocessableEntity},
	}), h.createConnector)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-connector",
		Method:      http.MethodGet,
		Path:        connectorsPath + "/{id}",
		Summary:     "A connector and what it said last",
		Tags:        connectorsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.getConnector)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-connector",
		Method:      http.MethodPut,
		Path:        connectorsPath + "/{id}",
		Summary:     "Replace a connector's settings",
		Tags:        connectorsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.updateConnector)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "delete-connector",
		Method:        http.MethodDelete,
		Path:          connectorsPath + "/{id}",
		Summary:       "Remove a connector and what was read from it",
		Tags:          connectorsTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.deleteConnector)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "test-connector",
		Method:      http.MethodPost,
		Path:        connectorsPath + "/{id}/test",
		Summary:     "Try a connector's saved settings",
		Description: "Answers 200 whether or not they work, and says which.",
		Tags:        connectorsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.testConnector)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "poll-connector",
		Method:      http.MethodPost,
		Path:        connectorsPath + "/{id}/poll",
		Summary:     "Read from a connector now",
		Description: "Answers 200 whether or not the system answered, and says which.",
		Tags:        connectorsTag,
		Errors:      []int{http.StatusNotFound, http.StatusConflict},
	}), h.pollConnector)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-connector-history",
		Method:      http.MethodGet,
		Path:        connectorsPath + "/{id}/history",
		Summary:     "A connector's metrics over time",
		Description: "Up to a day from single polls, further back by the hour.",
		Tags:        connectorsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.connectorHistory)
}

func connectorBody(connector domain.Connector) ConnectorBody {
	return ConnectorBody{
		ID:              connector.ID,
		Kind:            string(connector.Kind),
		Name:            connector.Name,
		Enabled:         connector.Enabled,
		Config:          objectBody(connector.Config),
		HasSecret:       connector.HasSecret(),
		PollIntervalSec: connector.PollIntervalSec,
		LastStatus:      string(connector.LastStatus),
		LastError:       connector.LastError,
		LastPolledAt:    connector.LastPolledAt,
		CreatedAt:       connector.CreatedAt,
		UpdatedAt:       connector.UpdatedAt,
	}
}

func snapshotBody(snapshot domain.Snapshot) *SnapshotBody {
	return &SnapshotBody{
		Status:     string(snapshot.Status),
		LatencyMS:  snapshot.LatencyMS,
		Payload:    objectBody(snapshot.Payload),
		RecordedAt: snapshot.RecordedAt,
	}
}

func (h *handlers) listConnectors(ctx context.Context, _ *struct{}) (*connectorsOutput, error) {
	connectors, err := h.Connectors.List(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	kinds := h.Connectors.Kinds()
	out := &connectorsOutput{Body: ConnectorList{
		Connectors: make([]ConnectorBody, len(connectors)), Available: make([]string, len(kinds)),
	}}

	for i, connector := range connectors {
		out.Body.Connectors[i] = connectorBody(connector)
	}

	for i, kind := range kinds {
		out.Body.Available[i] = string(kind)
	}

	return out, nil
}

func (h *handlers) createConnector(
	ctx context.Context, in *struct{ Body ConnectorRequest },
) (*connectorOutput, error) {
	input, err := in.Body.input()
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	connector, err := h.Connectors.Create(
		ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, domain.ConnectorKind(in.Body.Kind), input)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &connectorOutput{Body: connectorBody(connector)}, nil
}

func (h *handlers) getConnector(ctx context.Context, in *idInput) (*connectorReportOutput, error) {
	connector, snapshot, err := h.Connectors.Get(ctx, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &connectorReportOutput{Body: ConnectorReport{Connector: connectorBody(connector)}}
	if snapshot != nil {
		out.Body.Snapshot = snapshotBody(*snapshot)
	}

	return out, nil
}

func (h *handlers) updateConnector(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body ConnectorSettings
},
) (*connectorOutput, error) {
	input, err := in.Body.input()
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	connector, err := h.Connectors.Update(
		ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID, input)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &connectorOutput{Body: connectorBody(connector)}, nil
}

func (h *handlers) deleteConnector(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := h.Connectors.Delete(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

// testConnector answers 200 for a failure too, as testMail does.
func (h *handlers) testConnector(ctx context.Context, in *idInput) (*connectorTestOutput, error) {
	result, err := h.Connectors.Test(ctx, in.ID)

	switch {
	case err == nil:
		return &connectorTestOutput{Body: ConnectorTestReport{
			OK: true, Message: result.Message, LatencyMS: result.LatencyMS,
		}}, nil
	case errors.Is(err, domain.ErrConnectorFailed):
		return &connectorTestOutput{Body: ConnectorTestReport{Error: sentence(err.Error())}}, nil
	default:
		return nil, h.answer(ctx, err)
	}
}

func (h *handlers) pollConnector(ctx context.Context, in *idInput) (*connectorReportOutput, error) {
	connector, snapshot, err := h.Connectors.PollNow(ctx, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &connectorReportOutput{Body: ConnectorReport{
		Connector: connectorBody(connector), Snapshot: snapshotBody(snapshot),
	}}, nil
}

func (h *handlers) connectorHistory(ctx context.Context, in *historyInput) (*historyOutput, error) {
	history, err := h.Connectors.History(ctx, in.ID, domain.HistoryRange(in.Range))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &historyOutput{Body: historyBody(history)}, nil
}
