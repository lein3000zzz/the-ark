package proxmox

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// payload is a snapshot of a cluster. Its fields are what the pages read.
type payload struct {
	Summary      summary       `json:"summary"`
	Nodes        []node        `json:"nodes"`
	Guests       []guest       `json:"guests"`
	Storage      []storagePool `json:"storage"`
	Capabilities capabilities  `json:"capabilities"`
}

type summary struct {
	NodesTotal     int     `json:"nodes_total"`
	NodesOnline    int     `json:"nodes_online"`
	VMsTotal       int     `json:"vms_total"`
	VMsRunning     int     `json:"vms_running"`
	LXCsTotal      int     `json:"lxcs_total"`
	LXCsRunning    int     `json:"lxcs_running"`
	CPUPct         float64 `json:"cpu_pct"`
	MemUsedBytes   int64   `json:"mem_used_bytes"`
	MemTotalBytes  int64   `json:"mem_total_bytes"`
	MemPct         float64 `json:"mem_pct"`
	DiskUsedBytes  int64   `json:"disk_used_bytes"`
	DiskTotalBytes int64   `json:"disk_total_bytes"`
	DiskPct        float64 `json:"disk_pct"`
}

type node struct {
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	CPUPct     float64 `json:"cpu_pct"`
	CPUCores   int64   `json:"cpu_cores"`
	CPUModel   string  `json:"cpu_model"`
	Load1      float64 `json:"load1"`
	Load5      float64 `json:"load5"`
	Load15     float64 `json:"load15"`
	MemUsed    int64   `json:"mem_used"`
	MemTotal   int64   `json:"mem_total"`
	SwapUsed   int64   `json:"swap_used"`
	SwapTotal  int64   `json:"swap_total"`
	DiskUsed   int64   `json:"disk_used"`
	DiskTotal  int64   `json:"disk_total"`
	UptimeSec  int64   `json:"uptime_sec"`
	PVEVersion string  `json:"pve_version"`
	Kernel     string  `json:"kernel"`

	// detailed says whether the node itself was asked, and answered.
	detailed bool
}

func (n node) online() bool { return n.Status == statusOnline }

// measured says whether it is known how busy the node is, and not merely that it is there.
func (n node) measured() bool { return n.online() && n.CPUCores > 0 }

type guest struct {
	VMID     int     `json:"vmid"`
	Name     string  `json:"name"`
	Node     string  `json:"node"`
	Type     string  `json:"type"`
	Status   string  `json:"status"`
	CPUPct   float64 `json:"cpu_pct"`
	CPUs     float64 `json:"cpus"`
	MemUsed  int64   `json:"mem_used"`
	MemTotal int64   `json:"mem_total"`
	// MemHostBytes is what the guest takes up on its node, or 0 when Proxmox does not say.
	MemHostBytes int64    `json:"mem_host,omitempty"`
	DiskUsed     int64    `json:"disk_used"`
	DiskTotal    int64    `json:"disk_total"`
	NetIn        int64    `json:"net_in"`
	NetOut       int64    `json:"net_out"`
	DiskRead     int64    `json:"disk_read"`
	DiskWrite    int64    `json:"disk_write"`
	UptimeSec    int64    `json:"uptime_sec"`
	Tags         []string `json:"tags"`
	Template     bool     `json:"template"`
}

type storagePool struct {
	Storage    string   `json:"storage"`
	Node       string   `json:"node"`
	Type       string   `json:"type"`
	Status     string   `json:"status"`
	UsedBytes  int64    `json:"used_bytes"`
	TotalBytes int64    `json:"total_bytes"`
	Shared     bool     `json:"shared"`
	Content    []string `json:"content"`
}

type capabilities struct {
	AllowPowerActions bool `json:"allow_power_actions"`
	CanPowerManage    bool `json:"can_power_manage"`
}

// GuestName finds a guest in a snapshot. A template is none that can be started.
func (d *Driver) GuestName(snapshot json.RawMessage, command domain.PowerCommand) (string, bool) {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil {
		return "", false
	}

	for _, guest := range known.Guests {
		if guest.VMID == command.VMID && guest.Node == command.Node && guest.Type == string(command.Kind) &&
			!guest.Template {
			return guest.Name, true
		}
	}

	return "", false
}

// SearchItems lists the nodes and the guests.
func (d *Driver) SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil {
		return nil
	}

	page := "/proxmox?connector=" + connector.ID.String()
	items := make([]domain.SearchItem, 0, len(known.Nodes)+len(known.Guests))

	for _, node := range known.Nodes {
		items = append(items, domain.SearchItem{
			Kind:     "node",
			Title:    node.Name,
			Subtitle: "Node, " + node.Status + " · " + connector.Name,
			URL:      page + "&node=" + url.QueryEscape(node.Name),
			Keywords: []string{"proxmox"},
		})
	}

	for _, guest := range known.Guests {
		kind, short := "virtual_machine", "VM"
		if guest.Type == string(domain.GuestLXC) {
			kind, short = "container", "LXC"
		}

		id := strconv.Itoa(guest.VMID)

		items = append(items, domain.SearchItem{
			Kind:     kind,
			Title:    guest.Name,
			Subtitle: fmt.Sprintf("%s %s on %s, %s · %s", short, id, guest.Node, guest.Status, connector.Name),
			URL:      page + "&guest=" + url.QueryEscape(guest.Node) + "/" + guest.Type + "/" + id,
			Keywords: append([]string{"proxmox", guest.Type, strings.ReplaceAll(kind, "_", " ")}, guest.Tags...),
		})
	}

	return items
}
