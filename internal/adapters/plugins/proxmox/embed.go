package proxmox

import (
	"encoding/json"
	"fmt"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/public"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const maxPublicNodes = 32

// embedView is a cluster in numbers. A nil is what is not known.
type embedView struct {
	NodesOnline int         `json:"nodes_online"`
	NodesTotal  int         `json:"nodes_total"`
	VMsRunning  int         `json:"vms_running"`
	VMsTotal    int         `json:"vms_total"`
	LXCsRunning int         `json:"lxcs_running"`
	LXCsTotal   int         `json:"lxcs_total"`
	CPUPct      *float64    `json:"cpu_pct"`
	MemPct      *float64    `json:"mem_pct"`
	DiskPct     *float64    `json:"disk_pct"`
	Times       []int64     `json:"times"`
	CPU         []*float64  `json:"cpu"`
	Mem         []*float64  `json:"mem"`
	Nodes       []embedNode `json:"nodes,omitempty"`
}

// embedNode is a node by name.
type embedNode struct {
	Name    string   `json:"name"`
	Online  bool     `json:"online"`
	CPUPct  *float64 `json:"cpu_pct"`
	MemPct  *float64 `json:"mem_pct"`
	DiskPct *float64 `json:"disk_pct"`
}

// rawEmbed is the part of a snapshot that is read at all for an embed.
type rawEmbed struct {
	Summary *struct {
		NodesOnline int `json:"nodes_online"`
		NodesTotal  int `json:"nodes_total"`
		VMsRunning  int `json:"vms_running"`
		VMsTotal    int `json:"vms_total"`
		LXCsRunning int `json:"lxcs_running"`
		LXCsTotal   int `json:"lxcs_total"`
	} `json:"summary"`
	Nodes []struct {
		Name      string  `json:"name"`
		Status    string  `json:"status"`
		CPUPct    float64 `json:"cpu_pct"`
		CPUCores  int64   `json:"cpu_cores"`
		MemUsed   float64 `json:"mem_used"`
		MemTotal  float64 `json:"mem_total"`
		DiskUsed  float64 `json:"disk_used"`
		DiskTotal float64 `json:"disk_total"`
	} `json:"nodes"`
}

func clusterView(latest domain.Snapshot, hour []domain.Snapshot, config domain.EmbedConfig) *embedView {
	var raw rawEmbed
	if err := json.Unmarshal(latest.Payload, &raw); err != nil || raw.Summary == nil {
		return nil
	}

	times, lines := public.Trend(hour, "cpu_pct", "mem_pct")
	view := &embedView{
		NodesOnline: raw.Summary.NodesOnline,
		NodesTotal:  raw.Summary.NodesTotal,
		VMsRunning:  raw.Summary.VMsRunning,
		VMsTotal:    raw.Summary.VMsTotal,
		LXCsRunning: raw.Summary.LXCsRunning,
		LXCsTotal:   raw.Summary.LXCsTotal,
		CPUPct:      public.PercentOf(latest.Metrics, "cpu_pct"),
		MemPct:      public.PercentOf(latest.Metrics, "mem_pct"),
		DiskPct:     public.PercentOf(latest.Metrics, "disk_pct"),
		Times:       times,
		CPU:         lines[0],
		Mem:         lines[1],
	}

	if !config.ShowNames {
		return view
	}

	for _, node := range raw.Nodes[:min(len(raw.Nodes), maxPublicNodes)] {
		shown := embedNode{Name: public.Name(node.Name), Online: node.Status == "online"}

		if shown.Online {
			shown.MemPct = public.Share(node.MemUsed, node.MemTotal)
			shown.DiskPct = public.Share(node.DiskUsed, node.DiskTotal)

			// Without its cores, it did not say how busy it is.
			if node.CPUCores > 0 {
				shown.CPUPct = public.Percent(node.CPUPct)
			}
		}

		view.Nodes = append(view.Nodes, shown)
	}

	return view
}

// ValidateEmbedConfig has nothing to add: every cluster can be shown.
func (d *Driver) ValidateEmbedConfig(domain.EmbedKind, json.RawMessage, domain.EmbedConfig) error {
	return nil
}

// SanitizeEmbed shows a cluster in numbers and, if the embed is set up for it, its nodes by name.
func (d *Driver) SanitizeEmbed(
	_ domain.EmbedKind, latest domain.Snapshot, hour []domain.Snapshot, _ json.RawMessage, config domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	return public.View("", clusterView(latest, hour, config))
}

// RenderBadge counts the nodes that are online.
func (d *Driver) RenderBadge(
	_ domain.EmbedKind, latest domain.Snapshot, _ json.RawMessage, _ domain.EmbedConfig,
) (label, value, tone string, ok bool) {
	view := clusterView(latest, nil, domain.EmbedConfig{})
	if view == nil {
		return "", "", "", false
	}

	value = fmt.Sprintf("%d/%d online", view.NodesOnline, view.NodesTotal)
	if view.CPUPct != nil {
		value += public.Separator + public.WholePercent(*view.CPUPct) + " CPU"
	}

	return "", value, "", true
}
