package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

// CLIProxyActionRequest is something to do with a CLIProxyAPI. A field that the action has no use
// for is refused.
type CLIProxyActionRequest struct {
	Action    string `json:"action" enum:"refresh_quota,refresh_models,reset_cooldown,reset_quota,set_credential_status,verify_credential,refresh_credentials,set_switch" doc:"All but refresh_quota and refresh_models need allow_management_actions in the connector's config"`
	AuthIndex string `json:"auth_index,omitempty" maxLength:"128" pattern:"^[A-Za-z0-9][A-Za-z0-9_-]*$" patternDescription:"letters, digits, dashes and underscores" doc:"The account. Needed for reset_cooldown and reset_quota. Without it, refresh_quota is about all of them"`
	Name      string `json:"name,omitempty" maxLength:"255" doc:"The file of the account, for set_credential_status and verify_credential. Either this or auth_index is enough"`
	PluginID  string `json:"plugin_id,omitempty" maxLength:"128" pattern:"^[A-Za-z0-9][A-Za-z0-9._-]*$" patternDescription:"letters, digits, dots, dashes and underscores" doc:"The plugin that resets the quota, for reset_quota. The proxy finds one by itself if this is missing"`
	Disabled  *bool  `json:"disabled,omitempty" doc:"Whether to turn the account off, for set_credential_status"`
	Key       string `json:"key,omitempty" enum:"switch_project,switch_preview_model,debug,request_log,logging_to_file,usage_statistics_enabled" doc:"The setting, for set_switch"`
	Value     *bool  `json:"value,omitempty" doc:"Whether to turn the setting on, for set_switch"`
}

// CLIProxyActionReport is what was done.
type CLIProxyActionReport struct {
	Action  string `json:"action" enum:"refresh_quota,refresh_models,reset_cooldown,reset_quota,set_credential_status,verify_credential,refresh_credentials,set_switch"`
	Account string `json:"account,omitempty" doc:"The account it was about"`
	Message string `json:"message,omitempty" doc:"What else there is to say"`
}

type cliproxyActionOutput struct{ Body CLIProxyActionReport }

// CLIProxyLogs is a part of the log of a CLIProxyAPI.
type CLIProxyLogs struct {
	LoggingToFile bool     `json:"logging_to_file" doc:"Whether the proxy writes its log to a file. Without that there is nothing to read"`
	Lines         []string `json:"lines" nullable:"false" doc:"The oldest first, with the credentials taken out"`
	NextCursor    string   `json:"next_cursor" doc:"Where to go on from. Empty if this version of the proxy cannot do that"`
	CursorReset   bool     `json:"cursor_reset" doc:"Whether the log did not go on from the cursor, so that this is the end of it instead"`
}

type cliproxyLogsOutput struct{ Body CLIProxyLogs }

// CLIProxyErrorLog is a file about a request that failed.
type CLIProxyErrorLog struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size" doc:"In bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// CLIProxyErrorLogList is the files there are, the newest first.
type CLIProxyErrorLogList struct {
	Files []CLIProxyErrorLog `json:"files" nullable:"false"`
}

type cliproxyErrorLogsOutput struct{ Body CLIProxyErrorLogList }

// CLIProxyErrorLogBody is what is in a file.
type CLIProxyErrorLogBody struct {
	Name      string `json:"name"`
	Text      string `json:"text" doc:"At most 256 KiB, with the credentials taken out"`
	Truncated bool   `json:"truncated" doc:"Whether the middle was left out"`
}

type cliproxyErrorLogOutput struct{ Body CLIProxyErrorLogBody }

func (h *handlers) registerCLIProxy() {
	path := connectorsPath + "/{id}/cliproxy"
	readErrors := []int{http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusFailedDependency}

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "manage-cliproxy",
		Method:      http.MethodPost,
		Path:        path + "/action",
		Summary:     "Look after a CLIProxyAPI",
		Description: "What changes something needs allow_management_actions in the connector's config. Every request that makes sense by itself goes into the audit log, also when it is refused. " +
			"The connector is read again afterwards. Answers 424 when the proxy refuses or does not answer.",
		Tags: connectorsTag,
		Errors: []int{
			http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusFailedDependency,
		},
	}), h.manageCLIProxy)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-cliproxy-logs",
		Method:      http.MethodGet,
		Path:        path + "/logs",
		Summary:     "The log of a CLIProxyAPI",
		Description: "Read from the proxy each time, and not stored. Answers 424 when the proxy refuses or does not answer.",
		Tags:        connectorsTag,
		Errors:      readErrors,
	}), h.cliproxyLogs)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-cliproxy-error-logs",
		Method:      http.MethodGet,
		Path:        path + "/error-logs",
		Summary:     "What a CLIProxyAPI has written down about requests that failed",
		Description: "There are none while the proxy writes down all requests. Answers 424 when the proxy refuses or does not answer.",
		Tags:        connectorsTag,
		Errors:      readErrors,
	}), h.cliproxyErrorLogs)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-cliproxy-error-log",
		Method:      http.MethodGet,
		Path:        path + "/error-logs/{name}",
		Summary:     "One request that failed",
		Description: "Read from the proxy each time, and not stored. Answers 424 when the proxy refuses or does not answer.",
		Tags:        connectorsTag,
		Errors:      readErrors,
	}), h.cliproxyErrorLog)
}

func (h *handlers) manageCLIProxy(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body CLIProxyActionRequest
},
) (*cliproxyActionOutput, error) {
	result, err := h.act(ctx, in.ID, pluginCLIProxy, "manage", in.Body)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	report := CLIProxyActionReport{Action: in.Body.Action, Message: result.Message}
	if err := json.Unmarshal(result.Data, &report); err != nil {
		return nil, h.answer(ctx, err)
	}

	return &cliproxyActionOutput{Body: report}, nil
}

// lookUp answers a query of the plugin. What it says has the fields of the body.
func (h *handlers) lookUp(ctx context.Context, id uuid.UUID, query string, params map[string]any, body any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return h.answer(ctx, domain.Invalid("this cannot be sent"))
	}

	result, err := h.Connectors.Query(ctx, id, telemetry.Command{Plugin: pluginCLIProxy, Name: query, Params: raw})
	if err != nil {
		return h.answer(ctx, err)
	}

	if err := json.Unmarshal(result.Data, body); err != nil {
		return h.answer(ctx, err)
	}

	return nil
}

func (h *handlers) cliproxyLogs(ctx context.Context, in *struct {
	ID     uuid.UUID `path:"id" format:"uuid"`
	Cursor string    `query:"cursor" maxLength:"2048" pattern:"^[A-Za-z0-9_-]*$" patternDescription:"a cursor" doc:"The next_cursor of an earlier answer. Without it, the end of the log is read"`
	Limit  int       `query:"limit" minimum:"1" maximum:"1000" default:"200" doc:"How many lines to read"`
},
) (*cliproxyLogsOutput, error) {
	out := &cliproxyLogsOutput{}
	if err := h.lookUp(ctx, in.ID, "logs", map[string]any{"cursor": in.Cursor, "limit": in.Limit}, &out.Body); err != nil {
		return nil, err
	}

	return out, nil
}

func (h *handlers) cliproxyErrorLogs(ctx context.Context, in *idInput) (*cliproxyErrorLogsOutput, error) {
	out := &cliproxyErrorLogsOutput{}
	if err := h.lookUp(ctx, in.ID, "error_logs", nil, &out.Body); err != nil {
		return nil, err
	}

	return out, nil
}

func (h *handlers) cliproxyErrorLog(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Name string    `path:"name" maxLength:"255" pattern:"^error-[A-Za-z0-9._-]+\\.log$" patternDescription:"the name of an error log"`
},
) (*cliproxyErrorLogOutput, error) {
	out := &cliproxyErrorLogOutput{}
	if err := h.lookUp(ctx, in.ID, "error_log", map[string]any{"name": in.Name}, &out.Body); err != nil {
		return nil, err
	}

	return out, nil
}
