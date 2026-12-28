package proxmox

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// maxNodeRequests is how many nodes are asked at the same time.
	maxNodeRequests = 4
	// detailTimeout is for everything after the first answer. A node that hangs costs its own
	// details, not the poll.
	detailTimeout = 8 * time.Second

	statusOnline    = "online"
	statusRunning   = "running"
	statusAvailable = "available"

	powerPrivilege = "VM.PowerMgmt"
)

// resource is a row of /cluster/resources, which has nodes, guests and storage pools in it.
type resource struct {
	Type       string `json:"type"`
	Node       string `json:"node"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Storage    string `json:"storage"`
	PluginType string `json:"plugintype"`
	Content    string `json:"content"`
	Tags       string `json:"tags"`
	VMID       number `json:"vmid"`
	CPU        number `json:"cpu"`
	MaxCPU     number `json:"maxcpu"`
	Mem        number `json:"mem"`
	MaxMem     number `json:"maxmem"`
	// MemHost is what a virtual machine takes up on its node, since Proxmox VE 9. Mem is what is
	// in use inside of it, or the same as this if it does not say.
	MemHost   number `json:"memhost"`
	Disk      number `json:"disk"`
	MaxDisk   number `json:"maxdisk"`
	Uptime    number `json:"uptime"`
	NetIn     number `json:"netin"`
	NetOut    number `json:"netout"`
	DiskRead  number `json:"diskread"`
	DiskWrite number `json:"diskwrite"`
	Template  number `json:"template"`
	Shared    number `json:"shared"`
}

type usage struct {
	Used  number `json:"used"`
	Total number `json:"total"`
}

type nodeStatus struct {
	LoadAvg []number `json:"loadavg"`
	Memory  usage    `json:"memory"`
	Swap    usage    `json:"swap"`
	RootFS  usage    `json:"rootfs"`
	Uptime  number   `json:"uptime"`
	CPUInfo struct {
		CPUs  number `json:"cpus"`
		Model string `json:"model"`
	} `json:"cpuinfo"`
	PVEVersion string `json:"pveversion"`
	KVersion   string `json:"kversion"`
	Kernel     struct {
		Release string `json:"release"`
	} `json:"current-kernel"`
}

// Poll reads the cluster. What the token may not see is left out rather than an error.
func (d *Driver) Poll(ctx context.Context, cfg, secret json.RawMessage) (ports.PollResult, error) {
	s, err := d.open(cfg, secret)
	if err != nil {
		return ports.PollResult{}, err
	}

	start := time.Now()

	resources, err := ask[[]resource](ctx, s, http.MethodGet, "/cluster/resources")
	if err != nil {
		return ports.PollResult{}, err
	}

	latency := rest.Milliseconds(start)
	found := collect(resources)

	found.Capabilities.AllowPowerActions = s.config.AllowPowerActions
	found.Capabilities.CanPowerManage = s.details(ctx, found.Nodes)
	found.Summary = summarize(found)

	if err := ctx.Err(); err != nil {
		return ports.PollResult{}, err
	}

	raw, err := json.Marshal(found)
	if err != nil {
		return ports.PollResult{}, fmt.Errorf("encode snapshot: %w", err)
	}

	status, reason := assess(found.Nodes)

	return ports.PollResult{
		Status: status, Reason: reason, LatencyMS: latency, Payload: raw, Samples: samples(found),
	}, nil
}

// collect sorts the rows of the cluster into what they are.
func collect(resources []resource) payload {
	found := payload{Nodes: []node{}, Guests: []guest{}, Storage: []storagePool{}}

	for _, row := range resources {
		switch row.Type {
		case "node":
			found.Nodes = append(found.Nodes, node{
				Name:      row.Node,
				Status:    cmp.Or(row.Status, "unknown"),
				CPUPct:    rest.Percent(float64(row.CPU), 1),
				CPUCores:  row.MaxCPU.whole(),
				MemUsed:   row.Mem.whole(),
				MemTotal:  row.MaxMem.whole(),
				DiskUsed:  row.Disk.whole(),
				DiskTotal: row.MaxDisk.whole(),
				UptimeSec: row.Uptime.whole(),
			})
		case string(domain.GuestQEMU), string(domain.GuestLXC):
			found.Guests = append(found.Guests, guest{
				VMID: int(row.VMID.whole()),
				// The name is missing while the guest's node is offline.
				Name:         cmp.Or(row.Name, fmt.Sprintf("%s/%d", row.Type, row.VMID.whole())),
				Node:         row.Node,
				Type:         row.Type,
				Status:       cmp.Or(row.Status, "unknown"),
				CPUPct:       rest.Percent(float64(row.CPU), 1),
				CPUs:         float64(row.MaxCPU),
				MemUsed:      row.Mem.whole(),
				MemTotal:     row.MaxMem.whole(),
				MemHostBytes: row.MemHost.whole(),
				DiskUsed:     row.Disk.whole(),
				DiskTotal:    row.MaxDisk.whole(),
				NetIn:        row.NetIn.whole(),
				NetOut:       row.NetOut.whole(),
				DiskRead:     row.DiskRead.whole(),
				DiskWrite:    row.DiskWrite.whole(),
				UptimeSec:    row.Uptime.whole(),
				Tags:         split(row.Tags),
				Template:     row.Template != 0,
			})
		case "storage":
			found.Storage = append(found.Storage, storagePool{
				Storage:    row.Storage,
				Node:       row.Node,
				Type:       row.PluginType,
				Status:     cmp.Or(row.Status, "unknown"),
				UsedBytes:  row.Disk.whole(),
				TotalBytes: row.MaxDisk.whole(),
				Shared:     row.Shared != 0,
				Content:    split(row.Content),
			})
		}
	}

	slices.SortStableFunc(found.Nodes, func(a, b node) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortStableFunc(found.Guests, func(a, b guest) int { return cmp.Compare(a.VMID, b.VMID) })
	slices.SortStableFunc(found.Storage, func(a, b storagePool) int {
		return cmp.Or(cmp.Compare(a.Storage, b.Storage), cmp.Compare(a.Node, b.Node))
	})

	return found
}

func split(list string) []string {
	return append([]string{}, strings.FieldsFunc(list, func(r rune) bool { return strings.ContainsRune(";, ", r) })...)
}

// details adds to the nodes what only they themselves know, and says whether the token may start
// and stop guests. Each request may fail by itself.
func (s *session) details(ctx context.Context, nodes []node) (canPowerManage bool) {
	ctx, cancel := context.WithTimeout(ctx, detailTimeout)
	defer cancel()

	var group sync.WaitGroup

	group.Go(func() {
		permissions, err := ask[map[string]map[string]number](ctx, s, http.MethodGet, "/access/permissions")
		canPowerManage = err == nil && mayPowerManage(permissions)
	})

	free := make(chan struct{}, maxNodeRequests)

	for i := range nodes {
		// Names come from the other side, and go into a path.
		if !nodes[i].online() || !domain.ValidNodeName(nodes[i].Name) {
			continue
		}

		group.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()

			status, err := ask[nodeStatus](ctx, s, http.MethodGet, "/nodes/"+url.PathEscape(nodes[i].Name)+"/status")
			if err == nil {
				nodes[i].add(status)
			}
		})
	}

	group.Wait()

	return canPowerManage
}

// mayPowerManage looks for the privilege on all guests. Its value says whether it is passed on
// to what is below the path, without which it is of no use for a guest.
func mayPowerManage(permissions map[string]map[string]number) bool {
	// Roles on /vms replace those from above, and are listed there with what is inherited.
	if guests, ok := permissions["/vms"]; ok {
		return guests[powerPrivilege] != 0
	}

	return permissions["/"][powerPrivilege] != 0
}

func (n *node) add(status nodeStatus) {
	n.detailed = true
	n.CPUCores = cmp.Or(status.CPUInfo.CPUs.whole(), n.CPUCores)
	n.CPUModel = status.CPUInfo.Model
	n.SwapUsed, n.SwapTotal = status.Swap.Used.whole(), status.Swap.Total.whole()
	n.UptimeSec = cmp.Or(status.Uptime.whole(), n.UptimeSec)
	n.PVEVersion = shortVersion(status.PVEVersion)
	n.Kernel = cmp.Or(status.Kernel.Release, status.KVersion)

	if status.Memory.Total > 0 {
		n.MemUsed, n.MemTotal = status.Memory.Used.whole(), status.Memory.Total.whole()
	}

	if status.RootFS.Total > 0 {
		n.DiskUsed, n.DiskTotal = status.RootFS.Used.whole(), status.RootFS.Total.whole()
	}

	for i, load := range []*float64{&n.Load1, &n.Load5, &n.Load15} {
		if i < len(status.LoadAvg) {
			*load = float64(status.LoadAvg[i])
		}
	}
}

// shortVersion turns pve-manager/8.2.4/faa83925c9641325 into 8.2.4.
func shortVersion(full string) string {
	parts := strings.Split(full, "/")
	if len(parts) > 1 {
		return parts[1]
	}

	return full
}

func summarize(found payload) summary {
	var (
		sum              summary
		busy, cores      float64
		rootUsed, rootOf int64
	)

	for _, node := range found.Nodes {
		sum.NodesTotal++

		if !node.online() {
			continue
		}

		sum.NodesOnline++
		sum.MemUsedBytes += node.MemUsed
		sum.MemTotalBytes += node.MemTotal
		rootUsed += node.DiskUsed
		rootOf += node.DiskTotal
		// A big node counts for more than a small one.
		busy += node.CPUPct * float64(node.CPUCores)
		cores += float64(node.CPUCores)
	}

	for _, guest := range found.Guests {
		total, running := &sum.VMsTotal, &sum.VMsRunning
		if guest.Type == string(domain.GuestLXC) {
			total, running = &sum.LXCsTotal, &sum.LXCsRunning
		}

		// A template never runs, and would look like something that is down.
		if guest.Template {
			continue
		}

		*total++

		if guest.Status == statusRunning {
			*running++
		}
	}

	shared := map[string]bool{}

	for _, pool := range found.Storage {
		// Shared storage is listed once for every node.
		if pool.Status != statusAvailable || (pool.Shared && shared[pool.Storage]) {
			continue
		}

		shared[pool.Storage] = shared[pool.Storage] || pool.Shared
		sum.DiskUsedBytes += pool.UsedBytes
		sum.DiskTotalBytes += pool.TotalBytes
	}

	// A token that may not see the storage may still see the nodes' own disks.
	if sum.DiskTotalBytes == 0 {
		sum.DiskUsedBytes, sum.DiskTotalBytes = rootUsed, rootOf
	}

	if cores > 0 {
		sum.CPUPct = rest.Round(busy / cores)
	}

	sum.MemPct = rest.Percent(float64(sum.MemUsedBytes), float64(sum.MemTotalBytes))
	sum.DiskPct = rest.Percent(float64(sum.DiskUsedBytes), float64(sum.DiskTotalBytes))

	return sum
}

func assess(nodes []node) (domain.Status, string) {
	var (
		offline []string
		// blind stays set while no node says how it is doing. Proxmox names the nodes, and that
		// they are online, to a token without any rights too.
		blind = true
	)

	for _, node := range nodes {
		if !node.online() {
			offline = append(offline, node.Name)
		} else if node.measured() {
			blind = false
		}
	}

	switch {
	case len(offline) > 0:
		return domain.StatusDegraded, "not online: " + strings.Join(offline, ", ")
	case blind:
		return domain.StatusDegraded,
			"it does not say how its nodes are doing, which the token may not be allowed to see: give it the role PVEAuditor on /"
	default:
		return domain.StatusOK, ""
	}
}

func samples(found payload) []domain.MetricSample {
	sum := found.Summary
	all := []domain.MetricSample{
		{Key: "guests_running", Value: float64(sum.VMsRunning + sum.LXCsRunning)},
		{Key: "nodes_online", Value: float64(sum.NodesOnline)},
	}
	add := func(known bool, key string, value float64) {
		// Nothing is not the same as zero.
		if known {
			all = append(all, domain.MetricSample{Key: key, Value: value})
		}
	}

	add(slices.ContainsFunc(found.Nodes, node.measured), "cpu_pct", sum.CPUPct)
	add(sum.MemTotalBytes > 0, "mem_pct", sum.MemPct)
	add(sum.DiskTotalBytes > 0, "disk_pct", sum.DiskPct)

	for _, node := range found.Nodes {
		if !node.online() {
			continue
		}

		prefix := "node." + rest.MetricPart(node.Name) + "."

		add(node.measured(), prefix+"cpu_pct", node.CPUPct)
		add(node.MemTotal > 0, prefix+"mem_pct", rest.Percent(float64(node.MemUsed), float64(node.MemTotal)))
		add(node.detailed, prefix+"load1", node.Load1)
	}

	return all
}
