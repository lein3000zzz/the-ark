package proxmox

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const percent = "%"

// ExtractSignals lists the state of the cluster, and of every node, guest and pool in it.
func (d *Driver) ExtractSignals(snapshot json.RawMessage, _ domain.Connector) []domain.Signal {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil || known.Nodes == nil {
		return nil
	}

	signals := []domain.Signal{
		{Key: "nodes_online", Label: "Nodes online", Kind: domain.SignalNumeric, Value: float64(known.Summary.NodesOnline)},
		{Key: "nodes_total", Label: "Nodes", Kind: domain.SignalNumeric, Value: float64(known.Summary.NodesTotal)},
	}
	add := func(is bool, signal domain.Signal) {
		// Nothing is not the same as zero.
		if is {
			signals = append(signals, signal)
		}
	}

	sum := known.Summary
	add(slices.ContainsFunc(known.Nodes, node.measured),
		domain.Signal{Key: "cpu_pct", Label: "Processors", Unit: percent, Kind: domain.SignalNumeric, Value: sum.CPUPct})
	add(sum.MemTotalBytes > 0,
		domain.Signal{Key: "mem_pct", Label: "Memory", Unit: percent, Kind: domain.SignalNumeric, Value: sum.MemPct})
	add(sum.DiskTotalBytes > 0,
		domain.Signal{Key: "disk_pct", Label: "Storage", Unit: percent, Kind: domain.SignalNumeric, Value: sum.DiskPct})

	for _, node := range known.Nodes {
		about := func(key, label, unit string, kind domain.SignalKind, value float64) domain.Signal {
			return domain.Signal{
				Key: "node." + key, Entity: node.Name, EntityLabel: node.Name, Label: label, Unit: unit, Kind: kind, Value: value,
			}
		}

		add(true, about("online", "Node is online", "", domain.SignalState, domain.SignalOf(node.online())))
		add(node.measured(), about("cpu_pct", "Processors of the node", percent, domain.SignalNumeric, node.CPUPct))
		add(node.online() && node.MemTotal > 0, about("mem_pct", "Memory of the node", percent, domain.SignalNumeric,
			rest.Percent(float64(node.MemUsed), float64(node.MemTotal))))
		// A node that did not answer by itself has neither a version nor a load.
		add(node.online() && (node.PVEVersion != "" || node.Load1 > 0), about("load1", "Load of the node", "", domain.SignalNumeric, node.Load1))
	}

	for _, guest := range known.Guests {
		// A template never runs, and would look like something that is down.
		add(!guest.Template, domain.Signal{
			// Its number is that of the guest wherever it is moved to.
			Key: "guest.running", Entity: guest.Type + "/" + strconv.Itoa(guest.VMID), EntityLabel: guest.Name, Label: "Guest is running",
			Kind: domain.SignalState, Value: domain.SignalOf(guest.Status == statusRunning),
		})
	}

	return append(signals, storageSignals(known.Storage)...)
}

func storageSignals(pools []storagePool) []domain.Signal {
	var signals []domain.Signal

	shared := map[string]bool{}

	for _, pool := range pools {
		entity := pool.Node + "/" + pool.Storage

		if pool.Shared {
			// It is listed once for every node, and one of them may not reach it.
			entity = pool.Storage
			if shared[entity] {
				continue
			}

			shared[entity] = true
			pool.Status = bestStatus(pools, pool)
		}

		available := pool.Status == statusAvailable
		signals = append(signals, domain.Signal{
			Key: "storage.available", Entity: entity, EntityLabel: entity, Label: "Storage is available",
			Kind: domain.SignalState, Value: domain.SignalOf(available),
		})

		if available && pool.TotalBytes > 0 {
			signals = append(signals, domain.Signal{
				Key: "storage.used_pct", Entity: entity, EntityLabel: entity, Label: "Storage in use", Unit: percent,
				Kind: domain.SignalNumeric, Value: rest.Percent(float64(pool.UsedBytes), float64(pool.TotalBytes)),
			})
		}
	}

	return signals
}

// bestStatus is available if any node says that of a shared pool.
func bestStatus(pools []storagePool, wanted storagePool) string {
	for _, pool := range pools {
		if pool.Shared && pool.Storage == wanted.Storage && pool.Status == statusAvailable {
			return statusAvailable
		}
	}

	return wanted.Status
}
