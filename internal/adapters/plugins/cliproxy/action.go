package cliproxy

import (
	"context"
	"encoding/json"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// AuditAction is what the audit log calls an action, followed by its name, as in
// cliproxy.action.reset_quota.
const AuditAction = ID + ".action."

// commandOf reads a command from what was sent along with an action.
func commandOf(params json.RawMessage) (ProxyCommand, error) {
	var command ProxyCommand
	if err := rest.Decode(params, "command", &command); err != nil {
		return ProxyCommand{}, err
	}

	return command, command.Validate()
}

// ActionAllowed says whether the config has management actions turned on.
func (d *Driver) ActionAllowed(action string, cfg json.RawMessage) bool {
	return action == ActionManage && d.ManagementAllowed(cfg)
}

// DescribeAction says what a command is about.
func (d *Driver) DescribeAction(request domain.PluginActionRequest) (domain.PluginActionDescription, error) {
	command, err := commandOf(request.Params)
	if err != nil {
		return domain.PluginActionDescription{}, err
	}

	details := map[string]any{}

	for name, value := range map[string]string{
		"auth_index": command.AuthIndex, "name": command.Name, "plugin_id": command.PluginID, "key": string(command.Switch),
	} {
		if value != "" {
			details[name] = value
		}
	}

	if command.Disabled != nil {
		details["disabled"] = *command.Disabled
	}

	if command.Value != nil {
		details["value"] = *command.Value
	}

	return domain.PluginActionDescription{
		AuditAction: AuditAction + string(command.Action), Details: details, Harmless: !command.Action.Guarded(),
		OffReason: "management actions are turned off for this connector",
	}, nil
}

// ExecuteAction carries out a command. The data of its result has the account that it was about, if
// any.
func (d *Driver) ExecuteAction(ctx context.Context, request domain.PluginActionRequest) (domain.PluginActionResult, error) {
	if request.Action != ActionManage {
		return domain.PluginActionResult{}, domain.Invalid("there is no such action")
	}

	command, err := commandOf(request.Params)
	if err != nil {
		return domain.PluginActionResult{}, err
	}

	outcome, err := d.Manage(ctx, request.Config, request.Secret, command)
	result := domain.PluginActionResult{Message: outcome.Message}

	// Which account it was is of interest also when it failed.
	if outcome.Account != "" {
		result.Details = map[string]any{"account": outcome.Account}
		result.Data, _ = json.Marshal(map[string]string{"account": outcome.Account})
	}

	return result, err
}

// ExecuteQuery reads what the proxy has written down.
func (d *Driver) ExecuteQuery(ctx context.Context, request domain.PluginQueryRequest) (domain.PluginQueryResult, error) {
	var (
		found any
		err   error
	)

	switch request.Query {
	case QueryLogs:
		query := ProxyLogQuery{Limit: DefaultProxyLogLines}
		if err := rest.Decode(request.Params, "query", &query); err != nil {
			return domain.PluginQueryResult{}, err
		}

		found, err = d.Logs(ctx, request.Config, request.Secret, query)
	case QueryErrorLogs:
		if err := rest.Decode(request.Params, "query", &struct{}{}); err != nil {
			return domain.PluginQueryResult{}, err
		}

		files, failure := d.ErrorLogs(ctx, request.Config, request.Secret)
		found, err = map[string]any{"files": files}, failure
	case QueryErrorLog:
		var query struct {
			Name string `json:"name"`
		}

		if err := rest.Decode(request.Params, "query", &query); err != nil {
			return domain.PluginQueryResult{}, err
		}

		found, err = d.ErrorLog(ctx, request.Config, request.Secret, query.Name)
	default:
		return domain.PluginQueryResult{}, domain.Invalid("there is no such query")
	}

	if err != nil {
		return domain.PluginQueryResult{}, err
	}

	data, err := json.Marshal(found)

	return domain.PluginQueryResult{Data: data}, err
}
