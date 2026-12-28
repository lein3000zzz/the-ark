package proxmox_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/proxmox"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// values has the signals by their key and entity.
func values(t *testing.T, signals []domain.Signal) map[string]float64 {
	t.Helper()

	all := map[string]float64{}

	for _, signal := range signals {
		name := signal.Key + " " + signal.Entity
		assert.NotContains(t, all, name, "each is there once")
		assert.True(t, signal.Valid(), name)
		assert.NotEmpty(t, signal.Label, name)

		all[name] = signal.Value
	}

	return all
}

func TestExtractSignals(t *testing.T) {
	t.Parallel()

	signals := proxmox.New(nil).ExtractSignals(json.RawMessage(`{
		"summary":{"nodes_total":3,"nodes_online":2,"cpu_pct":30,"mem_total_bytes":4,"mem_pct":62.5,"disk_total_bytes":4,"disk_pct":25},
		"nodes":[
			{"name":"pve1","status":"online","cpu_pct":50,"cpu_cores":8,"mem_used":1,"mem_total":4,"load1":1.5,"pve_version":"9.0"},
			{"name":"pve2","status":"online"},
			{"name":"pve3","status":"offline","cpu_cores":8,"mem_total":4,"load1":3}],
		"guests":[
			{"vmid":100,"name":"web","node":"pve1","type":"qemu","status":"running"},
			{"vmid":101,"name":"db","node":"pve1","type":"lxc","status":"stopped"},
			{"vmid":900,"name":"golden","node":"pve1","type":"qemu","status":"stopped","template":true}],
		"storage":[
			{"storage":"local","node":"pve1","status":"available","used_bytes":1,"total_bytes":4},
			{"storage":"local","node":"pve3","status":"unknown"},
			{"storage":"nas","node":"pve1","status":"unknown","shared":true},
			{"storage":"nas","node":"pve2","status":"available","shared":true,"used_bytes":2,"total_bytes":4}]}`), domain.Connector{})

	assert.Equal(t, map[string]float64{
		"nodes_online ": 2, "nodes_total ": 3, "cpu_pct ": 30, "mem_pct ": 62.5, "disk_pct ": 25,
		"node.online pve1": 1, "node.cpu_pct pve1": 50, "node.mem_pct pve1": 25, "node.load1 pve1": 1.5,
		// Nobody knows more of these two.
		"node.online pve2": 1, "node.online pve3": 0,
		"guest.running qemu/100": 1, "guest.running lxc/101": 0,
		"storage.available pve1/local": 1, "storage.used_pct pve1/local": 25, "storage.available pve3/local": 0,
		"storage.available nas": 1,
	}, values(t, signals))

	for _, signal := range signals {
		switch signal.Key {
		case "node.online", "guest.running", "storage.available":
			assert.Equal(t, domain.SignalState, signal.Kind)
		default:
			assert.Equal(t, domain.SignalNumeric, signal.Kind)
		}

		if signal.Entity == "qemu/100" {
			assert.Equal(t, "web", signal.EntityLabel)
		}
	}
}

func TestExtractSignalsOfWhatWasPolled(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	result, _ := c.poll(t, "")
	found := values(t, proxmox.New(nil).ExtractSignals(result.Payload, domain.Connector{}))

	assert.InDelta(t, 2, found["nodes_online "], 0)
	assert.InDelta(t, metrics(result)["cpu_pct"], found["cpu_pct "], 0)
	assert.InDelta(t, metrics(result)["node.pve1_lan.load1"], found["node.load1 pve1.lan"], 0)
}

func TestExtractSignalsOfNothing(t *testing.T) {
	t.Parallel()

	for _, odd := range []string{`{}`, `null`, `[]`, `{"nodes":7}`, ``} {
		assert.Empty(t, proxmox.New(nil).ExtractSignals(json.RawMessage(odd), domain.Connector{}), odd)
	}

	// Without any rights, a token still learns which nodes there are.
	blind := values(t, proxmox.New(nil).ExtractSignals(
		json.RawMessage(`{"summary":{"nodes_total":1,"nodes_online":1},"nodes":[{"name":"pve1","status":"online"}]}`), domain.Connector{}))
	assert.Equal(t, map[string]float64{"nodes_online ": 1, "nodes_total ": 1, "node.online pve1": 1}, blind)
}

func TestActions(t *testing.T) {
	t.Parallel()

	driver := proxmox.New(nil)
	request := domain.PluginActionRequest{
		Action: proxmox.ActionPower, Params: json.RawMessage(`{"node":"pve1","kind":"qemu","vmid":100,"action":"stop","confirm_name":"web"}`),
		Snapshot: &domain.Snapshot{Payload: json.RawMessage(`{"guests":[{"vmid":100,"name":"web","node":"pve1","type":"qemu"}]}`)},
	}

	about, err := driver.DescribeAction(request)
	require.NoError(t, err)
	assert.Equal(t, "proxmox.power.stop", about.AuditAction)
	assert.Equal(t, map[string]any{"node": "pve1", "kind": "qemu", "vmid": 100, "guest": "web"}, about.Details)
	assert.False(t, about.Harmless)

	for _, params := range []string{`{}`, `[]`, `{"node":"../x","kind":"qemu","vmid":100,"action":"stop"}`, `{"node":"pve1","kind":"qemu","vmid":100,"action":"stop","force":true}`} {
		var invalid *domain.InvalidError

		odd := request
		odd.Params = json.RawMessage(params)

		_, err := driver.DescribeAction(odd)
		require.ErrorAs(t, err, &invalid, params)
		_, err = driver.ExecuteAction(t.Context(), odd)
		require.ErrorAs(t, err, &invalid, params)
	}

	unread := request
	unread.Snapshot = nil
	_, err = driver.ExecuteAction(t.Context(), unread)
	require.ErrorIs(t, err, domain.ErrNotRead)

	other := request
	other.Action = "format"
	_, err = driver.ExecuteAction(t.Context(), other)
	require.ErrorContains(t, err, "no such action")

	allowing := json.RawMessage(`{"base_url":"https://pve.example.com","allow_power_actions":true}`)
	assert.True(t, driver.ActionAllowed(proxmox.ActionPower, allowing))
	assert.False(t, driver.ActionAllowed("format", allowing))
	assert.False(t, driver.ActionAllowed(proxmox.ActionPower, json.RawMessage(`{"base_url":"https://pve.example.com"}`)))
	assert.False(t, driver.ActionAllowed(proxmox.ActionPower, json.RawMessage(`{`)))
}
