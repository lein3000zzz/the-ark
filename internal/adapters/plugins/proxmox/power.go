package proxmox

import (
	"errors"
	"regexp"
	"slices"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Limits on what names a guest.
const (
	MaxNodeName = 63
	MaxVMID     = 999_999_999
)

// GuestKind is what runs on a hypervisor.
type GuestKind string

// What can run on one.
const (
	GuestQEMU GuestKind = "qemu"
	GuestLXC  GuestKind = "lxc"
)

// PowerAction is what can be done to a guest.
type PowerAction string

// What can be done.
const (
	PowerStart PowerAction = "start"
	// PowerStop pulls the plug.
	PowerStop PowerAction = "stop"
	// PowerShutdown asks the guest to turn itself off.
	PowerShutdown PowerAction = "shutdown"
	PowerReboot   PowerAction = "reboot"
)

// Destructive says whether the guest is off afterwards. Such an action has to be confirmed
// with the guest's name.
func (a PowerAction) Destructive() bool { return a == PowerStop || a == PowerShutdown }

// errPowerOff means that the config does not allow it. That is checked before a command gets here.
var errPowerOff = errors.New("power actions are turned off for this connector")

var (
	errNodeName       = domain.Invalid("the node's name may only have letters, digits, dashes and dots")
	nodeNameStructure = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?$`)
)

// ValidNodeName says whether a name can be a node's. It becomes part of a path, so it must not
// be able to lead anywhere else.
func ValidNodeName(name string) bool {
	return len(name) <= MaxNodeName && nodeNameStructure.MatchString(name)
}

// PowerCommand is one action on one guest.
type PowerCommand struct {
	Node   string      `json:"node"`
	Kind   GuestKind   `json:"kind"`
	VMID   int         `json:"vmid"`
	Action PowerAction `json:"action"`
	// ConfirmName is the guest's name as typed by whoever wants this. A destructive action
	// needs it.
	ConfirmName string `json:"confirm_name"`
}

// Validate says what is wrong with the command, whatever guests there are.
func (c PowerCommand) Validate() error {
	switch {
	case !ValidNodeName(c.Node):
		return errNodeName
	case c.Kind != GuestQEMU && c.Kind != GuestLXC:
		return domain.Invalid("the guest must be one of qemu and lxc")
	case c.VMID < 1 || c.VMID > MaxVMID:
		return domain.Invalid("the guest's ID must be from 1 to %d", MaxVMID)
	case !slices.Contains([]PowerAction{PowerStart, PowerStop, PowerShutdown, PowerReboot}, c.Action):
		return domain.Invalid("the action must be one of start, stop, shutdown and reboot")
	default:
		return nil
	}
}

// Confirmed says whether the name that was typed is enough for the guest's real one. Any name
// that was typed has to be right, also where none is needed.
func (c PowerCommand) Confirmed(name string) error {
	switch {
	case c.ConfirmName == name && name != "":
		return nil
	case c.ConfirmName != "":
		return domain.Invalid("the name does not match the guest's")
	case c.Action.Destructive():
		return domain.Invalid("type the guest's name to confirm this")
	default:
		return nil
	}
}
