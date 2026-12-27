package embeds

import (
	"encoding/json"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Everything a stranger gets to see is made in this file. It copies what is listed here, field by
// field, and never passes on a snapshot, the reason of a failure or anything else that is not
// named: what a connector reads one day is not on a public page the next.
//
// The types that begin with "raw" are the parts of a snapshot that are read at all.

const (
	maxPublicNodes     = 32
	maxPublicAlerts    = 20
	maxPublicProviders = 12
	maxPublicPoints    = 120
	maxPublicBookmarks = 50

	// recentProbes is how many probes the availability is made of, and drawnProbes how many of
	// them are drawn.
	recentProbes = 60
	drawnProbes  = 30

	maxPublicName = 100
	maxPublicUnit = 32

	hidden = "•••"
)

// What a View says about the keys of a tailnet.
const (
	keysOK      = "ok"
	keysWarning = "warning"
)

// View is an embed as a stranger sees it. Of the parts, at most the one for its kind is there; it
// is missing while nothing is known.
type View struct {
	Kind   string `json:"kind" enum:"system_health,bookmarks,bookmark_status,proxmox_overview,tailscale_overview,grafana_alerts,grafana_metric,cliproxy_overview"`
	Title  string `json:"title"`
	Status string `json:"status" enum:"unknown,ok,degraded,error"`
	// UpdatedAt is nil while nothing is known.
	UpdatedAt      *time.Time `json:"updated_at" doc:"When this was measured. Null while nothing is known"`
	AllowedOrigins []string   `json:"allowed_origins" nullable:"false" doc:"The sites that may frame it. None means any"`

	SystemHealth *SystemHealthView  `json:"system_health,omitempty"`
	Bookmarks    *BookmarksView     `json:"bookmarks,omitempty" doc:"For bookmarks and bookmark_status"`
	Proxmox      *ProxmoxView       `json:"proxmox,omitempty"`
	Tailscale    *TailscaleView     `json:"tailscale,omitempty"`
	Alerts       *GrafanaAlertsView `json:"grafana_alerts,omitempty"`
	Metric       *GrafanaMetricView `json:"grafana_metric,omitempty"`
	CLIProxy     *CLIProxyView      `json:"cliproxy,omitempty"`
}

// SystemHealthView is The Ark itself.
type SystemHealthView struct {
	Database string `json:"database" enum:"up,down"`
}

// BookmarksView is one or several bookmarks.
type BookmarksView struct {
	Items []BookmarkView `json:"items" nullable:"false"`
	Total int            `json:"total" doc:"How many there are. The items may be fewer"`
	Up    int            `json:"up"`
	// Checked leaves out those that nobody looks after.
	Checked int `json:"checked" doc:"How many of them are checked at all"`
}

// BookmarkView is a bookmark and how its service is doing, without where that is.
type BookmarkView struct {
	Title           string   `json:"title"`
	Status          string   `json:"status" enum:"unknown,ok,degraded,error"`
	LatencyMS       *int     `json:"latency_ms"`
	AvailabilityPct *float64 `json:"availability_pct" doc:"The part of the last checks that were answered"`
	Times           []int64  `json:"times" nullable:"false" doc:"Seconds since 1970"`
	Latencies       []*int   `json:"latencies" nullable:"false" doc:"One for each of the times, null without an answer"`
	URL             string   `json:"url,omitempty" doc:"Only if the embed is set up to show links"`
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

type rawProxmox struct {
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

func proxmoxView(latest domain.Snapshot, hour []domain.Snapshot, config domain.EmbedConfig) *ProxmoxView {
	var raw rawProxmox
	if err := json.Unmarshal(latest.Payload, &raw); err != nil || raw.Summary == nil {
		return nil
	}

	times, lines := trend(hour, "cpu_pct", "mem_pct")
	view := &ProxmoxView{
		NodesOnline: raw.Summary.NodesOnline,
		NodesTotal:  raw.Summary.NodesTotal,
		VMsRunning:  raw.Summary.VMsRunning,
		VMsTotal:    raw.Summary.VMsTotal,
		LXCsRunning: raw.Summary.LXCsRunning,
		LXCsTotal:   raw.Summary.LXCsTotal,
		CPUPct:      percentOf(latest.Metrics, "cpu_pct"),
		MemPct:      percentOf(latest.Metrics, "mem_pct"),
		DiskPct:     percentOf(latest.Metrics, "disk_pct"),
		Times:       times,
		CPU:         lines[0],
		Mem:         lines[1],
	}

	if !config.ShowNames {
		return view
	}

	for _, node := range raw.Nodes[:min(len(raw.Nodes), maxPublicNodes)] {
		shown := ProxmoxNodeView{Name: publicText(node.Name, maxPublicName), Online: node.Status == "online"}

		if shown.Online {
			shown.MemPct = share(node.MemUsed, node.MemTotal)
			shown.DiskPct = share(node.DiskUsed, node.DiskTotal)

			// Without its cores, it did not say how busy it is.
			if node.CPUCores > 0 {
				shown.CPUPct = percent(node.CPUPct)
			}
		}

		view.Nodes = append(view.Nodes, shown)
	}

	return view
}

type rawTailscale struct {
	Summary *struct {
		DevicesOnline    int `json:"devices_online"`
		DevicesTotal     int `json:"devices_total"`
		ExitNodesOnline  int `json:"exit_nodes_online"`
		KeysExpired      int `json:"keys_expired"`
		KeysExpiringSoon int `json:"keys_expiring_soon"`
	} `json:"summary"`
}

func tailscaleView(latest domain.Snapshot, hour []domain.Snapshot) *TailscaleView {
	var raw rawTailscale
	if err := json.Unmarshal(latest.Payload, &raw); err != nil || raw.Summary == nil {
		return nil
	}

	keys := keysOK
	if raw.Summary.KeysExpired > 0 || raw.Summary.KeysExpiringSoon > 0 {
		keys = keysWarning
	}

	times, lines := trend(hour, "devices_online")

	return &TailscaleView{
		DevicesOnline:   raw.Summary.DevicesOnline,
		DevicesTotal:    raw.Summary.DevicesTotal,
		ExitNodesOnline: raw.Summary.ExitNodesOnline,
		KeyHealth:       keys,
		Times:           times,
		Online:          lines[0],
	}
}

type rawGrafanaAlerts struct {
	Summary *struct {
		Firing  *int `json:"alerts_firing"`
		Pending *int `json:"alerts_pending"`
		Normal  *int `json:"alerts_normal"`
	} `json:"summary"`
	Alerts []struct {
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"alerts"`
}

func alertsView(latest domain.Snapshot, config domain.EmbedConfig) *GrafanaAlertsView {
	var raw rawGrafanaAlerts
	if err := json.Unmarshal(latest.Payload, &raw); err != nil || raw.Summary == nil {
		return nil
	}

	view := &GrafanaAlertsView{Firing: raw.Summary.Firing, Pending: raw.Summary.Pending, OK: raw.Summary.Normal}

	if !config.ShowAlertNames {
		return view
	}

	for _, alert := range raw.Alerts {
		name := publicText(alert.Name, maxPublicName)

		// A rule that fires for ten machines is still one name.
		if alert.State == "firing" && !slices.Contains(view.Names, name) && len(view.Names) < maxPublicAlerts {
			view.Names = append(view.Names, name)
		}
	}

	return view
}

// alertsStatus is about the alerts alone. Grafana as a whole is also degraded when a metric fails.
func alertsStatus(view *GrafanaAlertsView) domain.Status {
	switch {
	case view == nil || view.Firing == nil:
		return domain.StatusUnknown
	case *view.Firing > 0:
		return domain.StatusDegraded
	default:
		return domain.StatusOK
	}
}

type rawGrafanaMetrics struct {
	Queries []struct {
		ID     string     `json:"id"`
		Title  string     `json:"title"`
		Unit   string     `json:"unit"`
		Error  string     `json:"error"`
		Value  *float64   `json:"value"`
		Times  []int64    `json:"times"`
		Values []*float64 `json:"values"`
	} `json:"queries"`
}

// metricView also says how the metric is doing. That it failed is all there is to know about why.
func metricView(latest domain.Snapshot, config domain.EmbedConfig) (*GrafanaMetricView, domain.Status) {
	var raw rawGrafanaMetrics
	if err := json.Unmarshal(latest.Payload, &raw); err != nil {
		return nil, domain.StatusUnknown
	}

	for _, query := range raw.Queries {
		if query.ID != config.QueryID {
			continue
		}

		points := min(len(query.Times), len(query.Values))
		first := max(0, points-maxPublicPoints)
		view := &GrafanaMetricView{
			Title:      publicText(query.Title, maxPublicName),
			Unit:       publicText(query.Unit, maxPublicUnit),
			Value:      query.Value,
			Timestamps: append([]int64{}, query.Times[first:points]...),
			Values:     append([]*float64{}, query.Values[first:points]...),
		}

		switch {
		case query.Error != "":
			return view, domain.StatusError
		case query.Value == nil:
			return view, domain.StatusUnknown
		default:
			return view, domain.StatusOK
		}
	}

	return nil, domain.StatusUnknown
}

type rawCLIProxy struct {
	Summary *struct {
		InFlight        *int64 `json:"in_flight"`
		AccountsHealthy *int   `json:"accounts_healthy"`
		AccountsTotal   *int   `json:"accounts_total"`
		LowestQuotas    []struct {
			Provider     string     `json:"provider"`
			RemainingPct float64    `json:"remaining_pct"`
			ResetsAt     *time.Time `json:"resets_at"`
		} `json:"lowest_quotas"`
	} `json:"summary"`
}

func cliproxyView(latest domain.Snapshot) *CLIProxyView {
	var raw rawCLIProxy
	if err := json.Unmarshal(latest.Payload, &raw); err != nil || raw.Summary == nil {
		return nil
	}

	view := &CLIProxyView{
		InFlight:        raw.Summary.InFlight,
		AccountsHealthy: raw.Summary.AccountsHealthy,
		AccountsTotal:   raw.Summary.AccountsTotal,
		Quotas:          []CLIProxyQuotaView{},
	}

	for _, quota := range raw.Summary.LowestQuotas {
		left := *percent(quota.RemainingPct)

		if view.QuotaRemainingPct == nil || left < *view.QuotaRemainingPct {
			view.QuotaRemainingPct = &left
		}

		if len(view.Quotas) < maxPublicProviders {
			view.Quotas = append(view.Quotas, CLIProxyQuotaView{
				Provider: publicText(quota.Provider, maxPublicName), RemainingPct: left, ResetsAt: quota.ResetsAt,
			})
		}
	}

	return view
}

// bookmarkView takes the latest probes of a bookmark, the oldest first.
func bookmarkView(bookmark domain.Bookmark, probes []domain.Snapshot, config domain.EmbedConfig) BookmarkView {
	view := BookmarkView{
		Title:     publicText(bookmark.Title, maxPublicName),
		Status:    string(domain.StatusUnknown),
		Times:     []int64{},
		Latencies: []*int{},
	}

	if config.ShowLinks {
		// It was checked when it was stored. A link on another site is worth a second look.
		if link, err := domain.NormalizeLink(bookmark.URL); err == nil {
			view.URL = link
		}
	}

	if len(probes) == 0 {
		return view
	}

	last, answered := probes[len(probes)-1], 0
	view.Status, view.LatencyMS = string(last.Status), last.LatencyMS

	for _, probe := range probes {
		if probe.Status != domain.StatusError {
			answered++
		}
	}

	// Not rounded up to 100, which would hide an outage.
	available := math.Floor(float64(answered)/float64(len(probes))*1000) / 10
	view.AvailabilityPct = &available

	for _, probe := range probes[max(0, len(probes)-drawnProbes):] {
		view.Times = append(view.Times, probe.RecordedAt.Unix())
		view.Latencies = append(view.Latencies, probe.LatencyMS)
	}

	return view
}

// bookmarksStatus is that of all of them together.
func bookmarksStatus(view *BookmarksView, statuses []domain.Status) domain.Status {
	down := 0

	for _, status := range statuses {
		if status == domain.StatusError {
			down++
		}
	}

	switch {
	case view.Checked == 0:
		return domain.StatusUnknown
	case down == view.Checked:
		return domain.StatusError
	case view.Up < view.Checked:
		return domain.StatusDegraded
	default:
		return domain.StatusOK
	}
}

// trend takes metrics out of snapshots, one value for each minute. Only those that are asked for
// by name are read, as others have the names of machines in their keys.
func trend(snapshots []domain.Snapshot, keys ...string) ([]int64, [][]*float64) {
	times, lines := []int64{}, make([][]*float64, len(keys))
	for i := range lines {
		lines[i] = []*float64{}
	}

	counts := make([]float64, len(keys))

	for _, snapshot := range snapshots {
		minute := snapshot.RecordedAt.UTC().Truncate(time.Minute).Unix()

		if len(times) == 0 || times[len(times)-1] != minute {
			times = append(times, minute)

			for i := range keys {
				lines[i], counts[i] = append(lines[i], nil), 0
			}
		}

		for i, key := range keys {
			value, ok := snapshot.Metrics[key]
			if !ok || math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}

			counts[i]++

			mean := value
			if before := lines[i][len(times)-1]; before != nil {
				mean = *before + (value-*before)/counts[i]
			}

			lines[i][len(times)-1] = &mean
		}
	}

	return times, lines
}

func percentOf(metrics map[string]float64, key string) *float64 {
	value, ok := metrics[key]
	if !ok {
		return nil
	}

	return percent(value)
}

func share(part, whole float64) *float64 {
	if whole <= 0 {
		return nil
	}

	return percent(part / whole * 100)
}

// percent keeps a percentage from 0 to 100, with one digit after the point.
func percent(value float64) *float64 {
	value = math.Round(min(max(value, 0), 100)*10) / 10

	return &value
}

// addresses finds what leads to a machine or a person within a text: a URL, a mail address, a
// name on a tailnet, and IPv4 with or without a port or the size of a network.
var addresses = regexp.MustCompile(
	`(?i)[a-z][a-z0-9+.-]*://\S+|[^\s@"'<>()]+@[^\s@"'<>()]+|[a-z0-9_.-]+\.ts\.net\b(:\d+)?|` +
		`\d{1,3}(\.\d{1,3}){3}(:\d+|/\d+)?`)

// maybeIPv6 finds what might be an IPv6 address, as a time of day looks much the same.
var maybeIPv6 = regexp.MustCompile(`(?i)[0-9a-f]*:[0-9a-f:.]*:[0-9a-f:.]*`)

// publicText makes a name fit for strangers. Names are shown only where the embed is set up for
// it or cannot do without them, and still must not have addresses in them.
func publicText(text string, longest int) string {
	text = addresses.ReplaceAllString(domain.CleanReason(text), hidden)
	text = maybeIPv6.ReplaceAllStringFunc(text, func(found string) string {
		if hasIPv6(found) {
			return hidden
		}

		return found
	})

	if letters := []rune(text); len(letters) > longest {
		text = string(letters[:longest]) + "…"
	}

	return text
}

// hasIPv6 also looks without the first and the last group, which may be the end of a word before
// the address and the port after it.
func hasIPv6(text string) bool {
	text = strings.TrimRight(text, ".")
	_, headless, _ := strings.Cut(text, ":")

	for _, part := range []string{text, headless} {
		tailless := part
		if at := strings.LastIndex(part, ":"); at >= 0 {
			tailless = part[:at]
		}

		for _, candidate := range []string{part, tailless} {
			if _, err := netip.ParseAddr(candidate); err == nil {
				return true
			}
		}
	}

	return false
}
