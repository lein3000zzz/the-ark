package httpapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

// The plugins with addresses of their own.
const (
	pluginProxmox  = "proxmox"
	pluginCLIProxy = "cliproxy"
)

// PowerRequest is something to do with a guest.
type PowerRequest struct {
	Node        string `json:"node" minLength:"1" maxLength:"63" pattern:"^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$" patternDescription:"letters, digits, dashes and dots" doc:"The node the guest is on"`
	Kind        string `json:"kind" enum:"qemu,lxc"`
	VMID        int    `json:"vmid" minimum:"1" maximum:"999999999"`
	Action      string `json:"action" enum:"start,stop,shutdown,reboot" doc:"stop pulls the plug, shutdown asks the guest to turn itself off"`
	ConfirmName string `json:"confirm_name,omitempty" maxLength:"255" doc:"The guest's exact name. Needed for stop and shutdown"`
}

// PowerReport is what was started.
type PowerReport struct {
	UPID   string `json:"upid" doc:"The ID of the task on Proxmox, which goes on by itself"`
	Action string `json:"action" enum:"start,stop,shutdown,reboot"`
	Node   string `json:"node"`
	Kind   string `json:"kind" enum:"qemu,lxc"`
	VMID   int    `json:"vmid"`
}

type powerOutput struct{ Body PowerReport }

func (h *handlers) registerPower() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "power-proxmox-guest",
		Method:      http.MethodPost,
		Path:        connectorsPath + "/{id}/proxmox/power",
		Summary:     "Start, stop or restart a guest",
		Description: "Needs allow_power_actions in the connector's config. Every request that makes sense by itself goes into the audit log, also when it is refused. " +
			"Answers 424 when Proxmox refuses or does not answer.",
		Tags: connectorsTag,
		Errors: []int{
			http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity,
			http.StatusFailedDependency,
		},
	}), h.powerGuest)
}

func (h *handlers) powerGuest(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body PowerRequest
},
) (*powerOutput, error) {
	result, err := h.act(ctx, in.ID, pluginProxmox, "power", in.Body)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	report := PowerReport{Action: in.Body.Action, Node: in.Body.Node, Kind: in.Body.Kind, VMID: in.Body.VMID}
	if err := json.Unmarshal(result.Data, &report); err != nil {
		return nil, h.answer(ctx, err)
	}

	return &powerOutput{Body: report}, nil
}

// act carries out an action of a plugin that has an address of its own, from before there were
// plugins. The body is what the action takes as its parameters.
func (h *handlers) act(ctx context.Context, id uuid.UUID, plugin, action string, body any) (domain.PluginActionResult, error) {
	params, err := json.Marshal(body)
	if err != nil {
		return domain.PluginActionResult{}, domain.Invalid("this cannot be sent")
	}

	return h.Connectors.Execute(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, id, telemetry.Command{
		// These addresses take the confirmation along with the parameters.
		Plugin: plugin, Name: action, Params: params, Confirmed: true,
	})
}
