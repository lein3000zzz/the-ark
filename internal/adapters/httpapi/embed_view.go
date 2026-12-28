package httpapi

import (
	"encoding/json"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/embeds"
)

// EmbedView is an embed as a stranger sees it: only what the core lets out. Of the parts, at most the
// one for its kind is there; it is missing while nothing is known.
type EmbedView struct {
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Status string `json:"status" enum:"unknown,ok,degraded,error"`
	// UpdatedAt is nil while nothing is known.
	UpdatedAt      *time.Time `json:"updated_at" doc:"When this was measured. Null while nothing is known"`
	AllowedOrigins []string   `json:"allowed_origins" nullable:"false" doc:"The sites that may frame it. None means any"`

	SystemHealth *embeds.SystemHealthView `json:"system_health,omitempty"`
	Bookmarks    *embeds.BookmarksView    `json:"bookmarks,omitempty" doc:"For bookmarks and bookmark_status"`

	EmbedSections

	PluginData map[string]any   `json:"plugin_data,omitempty" doc:"For the kinds that a plugin brings, unless they have a field of their own here. What is in it depends on the kind"`
	Blocks     []domain.UIBlock `json:"blocks,omitempty" nullable:"false" doc:"What a plugin has for pages that do not know it"`
}

// EmbedSections are the kinds that this version of the API describes one by one, as they are older than
// plugins. A field that is not here does not get out, whatever the plugin says.
type EmbedSections struct {
	Proxmox   *ProxmoxView       `json:"proxmox,omitempty"`
	Tailscale *TailscaleView     `json:"tailscale,omitempty"`
	Alerts    *GrafanaAlertsView `json:"grafana_alerts,omitempty"`
	Metric    *GrafanaMetricView `json:"grafana_metric,omitempty"`
	CLIProxy  *CLIProxyView      `json:"cliproxy,omitempty"`
}

// ProxmoxView is a cluster in numbers. A nil is what is not known.
type ProxmoxView struct {
	NodesOnline int               `json:"nodes_online"`
	NodesTotal  int               `json:"nodes_total"`
	VMsRunning  int               `json:"vms_running"`
	VMsTotal    int               `json:"vms_total"`
	LXCsRunning int               `json:"lxcs_running"`
	LXCsTotal   int               `json:"lxcs_total"`
	CPUPct      *float64          `json:"cpu_pct"`
	MemPct      *float64          `json:"mem_pct"`
	DiskPct     *float64          `json:"disk_pct"`
	Times       []int64           `json:"times" nullable:"false" doc:"Seconds since 1970, of the last hour"`
	CPU         []*float64        `json:"cpu" nullable:"false" doc:"One percentage for each of the times"`
	Mem         []*float64        `json:"mem" nullable:"false" doc:"One percentage for each of the times"`
	Nodes       []ProxmoxNodeView `json:"nodes,omitempty" nullable:"false" doc:"Only if the embed is set up to show names"`
}

// ProxmoxNodeView is a node by name.
type ProxmoxNodeView struct {
	Name    string   `json:"name"`
	Online  bool     `json:"online"`
	CPUPct  *float64 `json:"cpu_pct"`
	MemPct  *float64 `json:"mem_pct"`
	DiskPct *float64 `json:"disk_pct"`
}

// TailscaleView is a tailnet in numbers, and never by name or address.
type TailscaleView struct {
	DevicesOnline   int        `json:"devices_online"`
	DevicesTotal    int        `json:"devices_total"`
	ExitNodesOnline int        `json:"exit_nodes_online"`
	KeyHealth       string     `json:"key_health" enum:"ok,warning" doc:"warning when a key has expired or is about to"`
	Times           []int64    `json:"times" nullable:"false" doc:"Seconds since 1970, of the last hour"`
	Online          []*float64 `json:"online" nullable:"false" doc:"The devices online at each of the times"`
}

// GrafanaAlertsView is the alert rules by their state. A nil is what is not known.
type GrafanaAlertsView struct {
	Firing  *int     `json:"firing"`
	Pending *int     `json:"pending"`
	OK      *int     `json:"ok"`
	Names   []string `json:"names,omitempty" nullable:"false" doc:"Those that fire. Only if the embed is set up to show their names"`
}

// GrafanaMetricView is one number, without the question it is the answer to.
type GrafanaMetricView struct {
	Title      string     `json:"title"`
	Unit       string     `json:"unit"`
	Value      *float64   `json:"value" doc:"Null when there is none that is recent"`
	Timestamps []int64    `json:"timestamps" nullable:"false" doc:"Seconds since 1970, of the last hour"`
	Values     []*float64 `json:"values" nullable:"false"`
}

// CLIProxyView is the proxy in numbers. A nil is what its version does not say.
type CLIProxyView struct {
	InFlight          *int64              `json:"in_flight"`
	AccountsHealthy   *int                `json:"accounts_healthy"`
	AccountsTotal     *int                `json:"accounts_total"`
	QuotaRemainingPct *float64            `json:"quota_remaining_pct" doc:"What is left at the provider with the least"`
	Quotas            []CLIProxyQuotaView `json:"quotas" nullable:"false"`
}

// CLIProxyQuotaView is the quota of a provider that has the least left.
type CLIProxyQuotaView struct {
	Provider     string     `json:"provider"`
	RemainingPct float64    `json:"remaining_pct"`
	ResetsAt     *time.Time `json:"resets_at"`
}

// NewEmbedView is what goes over the wire of what the core lets out.
func NewEmbedView(view embeds.View) EmbedView {
	body := EmbedView{
		Kind: view.Kind, Title: view.Title, Status: view.Status, UpdatedAt: view.UpdatedAt, AllowedOrigins: view.AllowedOrigins,
		SystemHealth: view.SystemHealth, Bookmarks: view.Bookmarks, Blocks: view.Blocks,
	}

	if len(view.PluginData) == 0 {
		return body
	}

	// The section is the name of one of the fields, for the kinds that have one.
	if raw, err := json.Marshal(map[string]json.RawMessage{view.Section: view.PluginData}); err == nil {
		if json.Unmarshal(raw, &body.EmbedSections) == nil && body.EmbedSections != (EmbedSections{}) {
			return body
		}
	}

	body.EmbedSections, body.PluginData = EmbedSections{}, objectBody(view.PluginData)

	return body
}
