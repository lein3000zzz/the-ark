package proxmox

import (
	"context"
	"encoding/json"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// AuditPower is what the audit log calls a power action, followed by the action, as in
// proxmox.power.stop.
const AuditPower = ID + ".power."

// commandOf reads a command from what was sent along with an action.
func commandOf(params json.RawMessage) (PowerCommand, error) {
	var command PowerCommand
	if err := rest.Decode(params, "command", &command); err != nil {
		return PowerCommand{}, err
	}

	return command, command.Validate()
}

// ActionAllowed says whether the config has power actions turned on.
func (d *Driver) ActionAllowed(action string, cfg json.RawMessage) bool {
	return action == ActionPower && d.PowerAllowed(cfg)
}

// DescribeAction says which guest a command is about.
func (d *Driver) DescribeAction(request domain.PluginActionRequest) (domain.PluginActionDescription, error) {
	command, err := commandOf(request.Params)
	if err != nil {
		return domain.PluginActionDescription{}, err
	}

	guest, refusal := d.target(request.Snapshot, command)

	return domain.PluginActionDescription{
		AuditAction: AuditPower + string(command.Action),
		Details: map[string]any{
			"node": command.Node, "kind": string(command.Kind), "vmid": command.VMID, "guest": guest,
		},
		OffReason: "power actions are turned off for this connector",
		Refusal:   refusal,
	}, nil
}

// target returns the name of the guest that a command is about, and why the command must not be
// carried out, if so.
func (d *Driver) target(snapshot *domain.Snapshot, command PowerCommand) (guest string, refusal error) {
	if snapshot == nil {
		return "", domain.ErrNotRead
	}

	guest, known := d.GuestName(snapshot.Payload, command)
	if !known {
		return "", domain.Invalid("there was no such guest when this connector was last read")
	}

	return guest, command.Confirmed(guest)
}

// ExecuteAction carries out a command on a guest that was there when the cluster was last read. The
// data of its result has the ID of the task that does it.
func (d *Driver) ExecuteAction(ctx context.Context, request domain.PluginActionRequest) (domain.PluginActionResult, error) {
	if request.Action != ActionPower {
		return domain.PluginActionResult{}, domain.Invalid("there is no such action")
	}

	command, err := commandOf(request.Params)
	if err != nil {
		return domain.PluginActionResult{}, err
	}

	if _, err := d.target(request.Snapshot, command); err != nil {
		return domain.PluginActionResult{}, err
	}

	upid, err := d.Power(ctx, request.Config, request.Secret, command)
	if err != nil {
		return domain.PluginActionResult{}, err
	}

	data, err := json.Marshal(map[string]string{"upid": upid})

	return domain.PluginActionResult{Data: data, Details: map[string]any{"upid": upid}, Pending: true}, err
}
