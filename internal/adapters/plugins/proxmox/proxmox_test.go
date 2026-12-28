package proxmox_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/proxmox"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/embedtest"
)

const (
	tokenID     = "ark@pve!dashboard"
	tokenSecret = "11111111-2222-3333-4444-hunter2"
	credentials = `{"token_id":"` + tokenID + `","token_secret":"` + tokenSecret + `"}`

	resources = `{"data":[
		{"type":"node","node":"pve2","status":"online","cpu":0.1,"maxcpu":4,"mem":4000,"maxmem":8000,"disk":10,"maxdisk":100,"uptime":50},
		{"type":"node","node":"pve1.lan","status":"online","cpu":0.5,"maxcpu":12,"mem":6000,"maxmem":8000,"disk":50,"maxdisk":100,"uptime":100},
		{"type":"qemu","vmid":101,"name":"db","node":"pve2","status":"stopped","maxcpu":2,"maxmem":2048},
		{"type":"qemu","vmid":"100","name":"web","node":"pve1.lan","status":"running","cpu":0.25,"maxcpu":"4","mem":512,"maxmem":1024,
			"disk":0,"maxdisk":4096,"netin":10,"netout":20,"diskread":30,"diskwrite":40,"uptime":99,"tags":"prod;edge","template":0},
		{"type":"qemu","vmid":900,"name":"golden","node":"pve1.lan","status":"stopped","template":1},
		{"type":"lxc","vmid":200,"node":"pve2","status":"running","cpu":0.01,"maxcpu":1,"mem":64,"maxmem":128},
		{"type":"storage","storage":"nas","node":"pve2","status":"available","disk":300,"maxdisk":1000,"shared":1,"plugintype":"nfs","content":"iso,backup"},
		{"type":"storage","storage":"nas","node":"pve1.lan","status":"available","disk":300,"maxdisk":1000,"shared":1,"plugintype":"nfs","content":"iso,backup"},
		{"type":"storage","storage":"local","node":"pve1.lan","status":"available","disk":100,"maxdisk":500,"shared":0,"plugintype":"dir","content":"rootdir"},
		{"type":"storage","storage":"local","node":"pve2","status":"available","disk":100,"maxdisk":500,"shared":0,"plugintype":"dir","content":"rootdir"},
		{"type":"storage","storage":"gone","node":"pve2","status":"unknown","shared":0},
		{"type":"sdn","sdn":"localnetwork","node":"pve2","status":"ok"}
	]}`
	nodeStatus = `{"data":{"cpuinfo":{"cpus":12,"cores":6,"sockets":1,"model":"Xeon"},"loadavg":["1.50","0.75","0.25"],
		"memory":{"used":5000,"total":8000,"free":3000},"swap":{"used":1,"total":10,"free":9},"rootfs":{"used":60,"total":100},
		"uptime":123,"pveversion":"pve-manager/8.2.4/faa83925c9641325","kversion":"Linux 6.8.8-2-pve #1 SMP",
		"current-kernel":{"release":"6.8.8-2-pve"}}}`
	mayPower = `{"data":{"/vms":{"VM.PowerMgmt":1,"VM.Audit":1}}}`
)

// cluster is a Proxmox VE that answers with what a test gives it, by method and path.
type cluster struct {
	url string

	mu       sync.Mutex
	answers  map[string]http.HandlerFunc
	requests []string
}

func newCluster(t *testing.T) *cluster {
	t.Helper()

	c := &cluster{answers: map[string]http.HandlerFunc{
		"GET /api2/json/version":               text(`{"data":{"version":"8.2.4","release":"8.2","repoid":"faa83925"}}`),
		"GET /api2/json/cluster/resources":     text(resources),
		"GET /api2/json/nodes/pve1.lan/status": text(nodeStatus),
		"GET /api2/json/nodes/pve2/status":     text(nodeStatus),
		"GET /api2/json/access/permissions":    text(mayPower),
	}}

	server := httptest.NewServer(c)
	t.Cleanup(server.Close)
	c.url = server.URL

	return c
}

func text(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
}

func forbid(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(body))
	}
}

func (c *cluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := r.Method + " " + r.URL.EscapedPath()

	c.mu.Lock()
	c.requests = append(c.requests, name)
	answer := c.answers[name]
	c.mu.Unlock()

	switch {
	case r.Header.Get("Authorization") != "PVEAPIToken="+tokenID+"="+tokenSecret:
		w.WriteHeader(http.StatusUnauthorized)
	case answer == nil:
		w.WriteHeader(http.StatusNotImplemented)
	default:
		answer(w, r)
	}
}

func (c *cluster) answer(name string, with http.HandlerFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.answers[name] = with
}

func (c *cluster) seen() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.requests)
}

func (c *cluster) config(more string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"base_url":%q%s}`, c.url+"/", more))
}

type object = map[string]any

func (c *cluster) poll(t *testing.T, more string) (ports.PollResult, object) {
	t.Helper()

	result, err := proxmox.New(nil).Poll(t.Context(), c.config(more), json.RawMessage(credentials))
	require.NoError(t, err)

	var payload object
	require.NoError(t, json.Unmarshal(result.Payload, &payload))

	return result, payload
}

func metrics(result ports.PollResult) map[string]float64 {
	all := map[string]float64{}
	for _, sample := range result.Samples {
		all[sample.Key] = sample.Value
	}

	return all
}

func TestSettings(t *testing.T) {
	t.Parallel()

	driver := proxmox.New(nil)

	for _, good := range []string{
		`{"base_url":"https://pve.example.com:8006"}`,
		`{"base_url":"http://100.64.0.5:8006/","tls_skip_verify":true,"allow_power_actions":true}`,
	} {
		require.NoError(t, driver.ValidateConfig(json.RawMessage(good)), good)
	}

	for _, bad := range []string{
		`{}`, `{"base_url":""}`, `{"base_url":"pve.example.com"}`, `{"base_url":"file:///etc/passwd"}`,
		`{"base_url":"https://pve.example.com","token_secret":"hunter2"}`, `{"base_url":"https://pve.example.com","x":1}`,
		`{"base_url":"https://pve.example.com","allow_power_actions":"yes"}`, `[]`, `{"base_url":"https://root:hunter2@pve"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, driver.ValidateConfig(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}

	require.NoError(t, driver.ValidateSecret(json.RawMessage(credentials)))

	for _, bad := range []string{
		`{}`, `{"token_id":"ark@pve!dash"}`, `{"token_secret":"hunter2"}`, `{"token_id":"ark@pve","token_secret":"hunter2"}`,
		`{"token_id":"ark!dash","token_secret":"hunter2"}`, `{"token_id":"ark@pve!dash","token_secret":"hunter2 "}`,
		`{"token_id":"ark@pve!dash=x","token_secret":"hunter2"}`, `{"token_id":"a\r\nb@pve!dash","token_secret":"hunter2"}`,
		`{"token_id":"ark@pve!dash","token_secret":"hunter2","password":"hunter2"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, driver.ValidateSecret(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}
}

func TestEndpoint(t *testing.T) {
	t.Parallel()

	driver := proxmox.New(nil)
	endpoint := func(raw string) string { return driver.Endpoint(json.RawMessage(raw)) }
	home := endpoint(`{"base_url":"https://pve.example.com:8006"}`)

	assert.Equal(t, home, endpoint(`{"base_url":"https://PVE.example.com:8006/","tls_skip_verify":false}`))
	assert.Equal(t, home, endpoint(`{"base_url":"https://pve.example.com:8006","allow_power_actions":true}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":"https://pve.example.com:8006","tls_skip_verify":true}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":"http://pve.example.com:8006"}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":"https://evil.example.com:8006"}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":`))
}

func TestTest(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	driver := proxmox.New(nil)

	result, err := driver.Test(t.Context(), c.config(""), json.RawMessage(credentials))
	require.NoError(t, err)
	assert.Equal(t, "Proxmox VE 8.2.4, release 8.2", result.Message)
	assert.Positive(t, *result.LatencyMS)

	_, err = driver.Test(t.Context(), c.config(""), json.RawMessage(`{"token_id":"x@pam!y","token_secret":"wrong"}`))
	require.ErrorContains(t, err, "401")

	c.answer("GET /api2/json/version", text(`{}`))
	_, err = driver.Test(t.Context(), c.config(""), json.RawMessage(credentials))
	require.ErrorContains(t, err, "not the API of Proxmox VE")
}

func TestSelfSignedCertificate(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(text(`{"data":{"version":"8.2.4","release":"8.2"}}`))
	t.Cleanup(server.Close)

	driver := proxmox.New(nil)

	_, err := driver.Test(t.Context(), json.RawMessage(`{"base_url":"`+server.URL+`"}`), json.RawMessage(credentials))
	require.ErrorContains(t, err, "accept any certificate")

	_, err = driver.Test(t.Context(), json.RawMessage(`{"base_url":"`+server.URL+`","tls_skip_verify":true}`),
		json.RawMessage(credentials))
	require.NoError(t, err)
}

func TestPoll(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	result, payload := c.poll(t, `,"allow_power_actions":true`)

	assert.Equal(t, domain.StatusOK, result.Status)
	assert.Empty(t, result.Reason)
	assert.Positive(t, *result.LatencyMS)

	assert.Equal(t, object{
		"nodes_total": 2.0, "nodes_online": 2.0,
		"vms_total": 2.0, "vms_running": 1.0, "lxcs_total": 1.0, "lxcs_running": 1.0,
		// 12 cores half busy, and 12 at a tenth: the node says that it has 12, not 4.
		"cpu_pct":        30.0,
		"mem_used_bytes": 10000.0, "mem_total_bytes": 16000.0, "mem_pct": 62.5,
		// The shared storage counts once, and what is not available not at all.
		"disk_used_bytes": 500.0, "disk_total_bytes": 2000.0, "disk_pct": 25.0,
	}, payload["summary"])

	nodes := payload["nodes"].([]any)
	require.Len(t, nodes, 2)
	assert.Equal(t, object{
		"name": "pve1.lan", "status": "online", "cpu_pct": 50.0, "cpu_cores": 12.0, "cpu_model": "Xeon",
		"load1": 1.5, "load5": 0.75, "load15": 0.25, "mem_used": 5000.0, "mem_total": 8000.0,
		"swap_used": 1.0, "swap_total": 10.0, "disk_used": 60.0, "disk_total": 100.0, "uptime_sec": 123.0,
		"pve_version": "8.2.4", "kernel": "6.8.8-2-pve",
	}, nodes[0])

	guests := payload["guests"].([]any)
	require.Len(t, guests, 4)
	assert.Equal(t, object{
		"vmid": 100.0, "name": "web", "node": "pve1.lan", "type": "qemu", "status": "running", "cpu_pct": 25.0, "cpus": 4.0,
		"mem_used": 512.0, "mem_total": 1024.0, "disk_used": 0.0, "disk_total": 4096.0, "net_in": 10.0, "net_out": 20.0,
		"disk_read": 30.0, "disk_write": 40.0, "uptime_sec": 99.0, "tags": []any{"prod", "edge"}, "template": false,
	}, guests[0])
	assert.Equal(t, "lxc/200", guests[2].(object)["name"], "one without a name can still be told apart")
	assert.Equal(t, []any{}, guests[2].(object)["tags"])
	assert.Equal(t, true, guests[3].(object)["template"])

	storage := payload["storage"].([]any)
	require.Len(t, storage, 5)
	assert.Equal(t, object{
		"storage": "nas", "node": "pve1.lan", "type": "nfs", "status": "available", "used_bytes": 300.0, "total_bytes": 1000.0,
		"shared": true, "content": []any{"iso", "backup"},
	}, storage[3])

	assert.Equal(t, object{"allow_power_actions": true, "can_power_manage": true}, payload["capabilities"])
	assert.Equal(t, map[string]float64{
		"cpu_pct": 30, "mem_pct": 62.5, "disk_pct": 25, "guests_running": 2, "nodes_online": 2,
		"node.pve1_lan.cpu_pct": 50, "node.pve1_lan.mem_pct": 62.5, "node.pve1_lan.load1": 1.5,
		"node.pve2.cpu_pct": 10, "node.pve2.mem_pct": 62.5, "node.pve2.load1": 1.5,
	}, metrics(result))
}

// What a virtual machine takes up on its node is known since Proxmox VE 9.
func TestMemoryOnTheHost(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	c.answer("GET /api2/json/cluster/resources", text(`{"data":[
		{"type":"node","node":"pve1.lan","status":"online","cpu":0.1,"maxcpu":4,"mem":1,"maxmem":4},
		{"type":"qemu","vmid":1,"name":"balloon","node":"pve1.lan","status":"running","mem":1024,"memhost":4096,"maxmem":8192},
		{"type":"qemu","vmid":2,"name":"text","node":"pve1.lan","status":"running","mem":"4096","memhost":"4096","maxmem":4096},
		{"type":"qemu","vmid":3,"name":"older","node":"pve1.lan","status":"running","mem":1024,"maxmem":4096},
		{"type":"qemu","vmid":4,"name":"odd","node":"pve1.lan","status":"stopped","mem":0,"memhost":null,"maxmem":4096},
		{"type":"lxc","vmid":5,"name":"lxc","node":"pve1.lan","status":"running","mem":64,"memhost":0,"maxmem":128}
	]}`))

	result, payload := c.poll(t, "")

	guests := payload["guests"].([]any)
	require.Len(t, guests, 5)

	for i, want := range []any{4096.0, 4096.0, nil, nil, nil} {
		assert.Equal(t, want, guests[i].(object)["mem_host"], guests[i].(object)["name"])
	}

	assert.InDelta(t, 1024, guests[0].(object)["mem_used"], 0, "what the guest itself says stays apart")

	for _, config := range []domain.EmbedConfig{{}, {ShowNames: true}} {
		_, raw := embedtest.Show(t, proxmox.New(nil), "proxmox_overview", config, c.config(""), result)
		assert.NotContains(t, raw, "mem_host")
		assert.NotContains(t, raw, "4096")
		assert.NotContains(t, raw, "balloon")
	}
}

func TestPollWithANodeOffline(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	c.answer("GET /api2/json/cluster/resources", text(`{"data":[
		{"type":"node","node":"pve1","status":"offline"},{"type":"node","node":"pve3"},
		{"type":"node","node":"pve2","status":"online","cpu":0.1,"maxcpu":4,"mem":1,"maxmem":4,"disk":1,"maxdisk":10}
	]}`))
	c.answer("GET /api2/json/nodes/pve2/status", forbid(""))

	result, payload := c.poll(t, "")

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Equal(t, "not online: pve1, pve3", result.Reason)
	assert.NotContains(t, c.seen(), "GET /api2/json/nodes/pve1/status")
	assert.Equal(t, []any{}, payload["guests"])
	assert.Equal(t, []any{}, payload["storage"])
	assert.InDelta(t, 10, payload["summary"].(object)["disk_pct"], 0, "without storage it is the nodes' own disks")
	assert.Equal(t, map[string]float64{
		"cpu_pct": 10, "mem_pct": 25, "disk_pct": 10, "guests_running": 0, "nodes_online": 1,
		"node.pve2.cpu_pct": 10, "node.pve2.mem_pct": 25,
	}, metrics(result), "no load, as the node did not say")
}

func TestPollWithoutRights(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	c.answer("GET /api2/json/nodes/pve1/status", forbid(""))

	// Every token gets the names of the nodes, and nothing else without a right to it.
	for _, rows := range []string{`{"type":"node","node":"pve1","status":"online"}`, ``} {
		c.answer("GET /api2/json/cluster/resources", text(`{"data":[`+rows+`]}`))

		result, _ := c.poll(t, "")
		assert.Equal(t, domain.StatusDegraded, result.Status)
		assert.Contains(t, result.Reason, "PVEAuditor")
		assert.NotContains(t, metrics(result), "cpu_pct", "unknown is not the same as idle")
		assert.NotContains(t, metrics(result), "node.pve1.cpu_pct")
	}

	c.answer("GET /api2/json/cluster/resources", forbid(`{"data":null,"message":"Permission check failed\n"}`))

	_, err := proxmox.New(nil).Poll(t.Context(), c.config(""), json.RawMessage(credentials))
	require.EqualError(t, err, "answered 403 Permission check failed")
}

func TestPermissions(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		answer http.HandlerFunc
		want   bool
	}{
		"on all guests":        {text(mayPower), true},
		"on everything":        {text(`{"data":{"/":{"VM.PowerMgmt":1}}}`), true},
		"passed on from above": {text(`{"data":{"/":{"VM.PowerMgmt":1},"/vms":{"VM.PowerMgmt":1}}}`), true},
		"replaced on guests":   {text(`{"data":{"/":{"VM.PowerMgmt":1},"/vms":{"VM.Audit":1}}}`), false},
		"not passed on":        {text(`{"data":{"/vms":{"VM.PowerMgmt":0}}}`), false},
		"another privilege":    {text(`{"data":{"/":{"VM.Audit":1},"/nodes":{"VM.PowerMgmt":1}}}`), false},
		"none":                 {text(`{"data":{}}`), false},
		"denied":               {forbid(""), false},
		"nonsense":             {text(`<html>`), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c := newCluster(t)
			c.answer("GET /api2/json/access/permissions", test.answer)

			result, payload := c.poll(t, "")
			assert.Equal(t, domain.StatusOK, result.Status)
			assert.Equal(t, object{"allow_power_actions": false, "can_power_manage": test.want}, payload["capabilities"])
		})
	}
}

// A name from the other side must not choose which path is asked.
func TestNodeNamesDoNotLeadElsewhere(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	c.answer("GET /api2/json/cluster/resources", text(`{"data":[
		{"type":"node","node":"../access","status":"online"},{"type":"node","node":"..","status":"online"},
		{"type":"node","node":"a?b","status":"online"}
	]}`))

	c.poll(t, "")
	assert.ElementsMatch(t, []string{"GET /api2/json/cluster/resources", "GET /api2/json/access/permissions"}, c.seen())
}

func TestNodesAreAskedAFewAtATime(t *testing.T) {
	t.Parallel()

	const nodes = 20

	var (
		mu           sync.Mutex
		now, highest int
		rows         []string
	)

	c := newCluster(t)

	for i := range nodes {
		rows = append(rows, fmt.Sprintf(`{"type":"node","node":"pve%d","status":"online"}`, i))

		c.answer(fmt.Sprintf("GET /api2/json/nodes/pve%d/status", i), func(w http.ResponseWriter, _ *http.Request) {
			mu.Lock()
			now++
			highest = max(highest, now)
			mu.Unlock()

			time.Sleep(5 * time.Millisecond)

			mu.Lock()
			now--
			mu.Unlock()

			_, _ = w.Write([]byte(nodeStatus))
		})
	}

	c.answer("GET /api2/json/cluster/resources", text(`{"data":[`+strings.Join(rows, ",")+`]}`))

	_, payload := c.poll(t, "")
	assert.Len(t, payload["nodes"], nodes)
	assert.LessOrEqual(t, highest, 4)
	assert.InDelta(t, 1.5, payload["nodes"].([]any)[nodes-1].(object)["load1"], 0)
}

func TestPollEndsWithItsContext(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	ctx, cancel := context.WithCancel(t.Context())

	c.answer("GET /api2/json/access/permissions", func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})

	_, err := proxmox.New(nil).Poll(ctx, c.config(""), json.RawMessage(credentials))
	require.ErrorIs(t, err, context.Canceled)
}

func TestPower(t *testing.T) {
	t.Parallel()

	const upid = "UPID:pve2:0001:0002:66:vzstart:200:ark@pve!dashboard:"

	c := newCluster(t)
	driver := proxmox.New(nil)
	command := proxmox.PowerCommand{Node: "pve2", Kind: proxmox.GuestLXC, VMID: 200, Action: proxmox.PowerStart}

	c.answer("POST /api2/json/nodes/pve2/lxc/200/status/start", text(`{"data":"`+upid+`"}`))
	c.answer("POST /api2/json/nodes/pve2/lxc/200/status/stop",
		forbid(`{"message":"Permission check failed (/vms/200, VM.PowerMgmt)\n"}`))

	got, err := driver.Power(t.Context(), c.config(`,"allow_power_actions":true`), json.RawMessage(credentials), command)
	require.NoError(t, err)
	assert.Equal(t, upid, got)

	for _, body := range []string{`{}`, `{"data":null}`, `{"data":"` + tokenSecret + `"}`, `{"data":"UPID: a\nb"}`} {
		c.answer("POST /api2/json/nodes/pve2/lxc/200/status/reboot", text(body))

		reboot := command
		reboot.Action = proxmox.PowerReboot

		_, err = driver.Power(t.Context(), c.config(`,"allow_power_actions":true`), json.RawMessage(credentials), reboot)
		require.ErrorContains(t, err, "did not say which task")
		assert.NotContains(t, err.Error(), tokenSecret)
	}

	command.Action = proxmox.PowerStop
	_, err = driver.Power(t.Context(), c.config(`,"allow_power_actions":true`), json.RawMessage(credentials), command)
	require.ErrorContains(t, err, "403 Permission check failed (/vms/200, VM.PowerMgmt)")

	sent := len(c.seen())

	_, err = driver.Power(t.Context(), c.config(""), json.RawMessage(credentials), command)
	require.ErrorContains(t, err, "power actions are turned off")

	for _, change := range []func(*proxmox.PowerCommand){
		func(c *proxmox.PowerCommand) { c.Node = "../../access" },
		func(c *proxmox.PowerCommand) { c.Node = ".." },
		func(c *proxmox.PowerCommand) { c.Node = "pve%2f.." },
		func(c *proxmox.PowerCommand) { c.Node = "pve2\n" },
		func(c *proxmox.PowerCommand) { c.Node = "" },
		func(c *proxmox.PowerCommand) { c.Kind = "qemu/../lxc" },
		func(c *proxmox.PowerCommand) { c.VMID = 0 },
		func(c *proxmox.PowerCommand) { c.VMID = -100 },
		func(c *proxmox.PowerCommand) { c.Action = "destroy" },
	} {
		bad := command
		change(&bad)

		var invalid *domain.InvalidError

		_, err := driver.Power(t.Context(), c.config(`,"allow_power_actions":true`), json.RawMessage(credentials), bad)
		require.ErrorAs(t, err, &invalid, "%+v", bad)
	}

	assert.Len(t, c.seen(), sent, "none of those was sent")
}

func TestGuestName(t *testing.T) {
	t.Parallel()

	driver := proxmox.New(nil)
	result, _ := newCluster(t).poll(t, "")

	for name, test := range map[string]struct {
		command proxmox.PowerCommand
		want    string
	}{
		"a guest":        {proxmox.PowerCommand{Node: "pve1.lan", Kind: proxmox.GuestQEMU, VMID: 100}, "web"},
		"another node":   {proxmox.PowerCommand{Node: "pve2", Kind: proxmox.GuestQEMU, VMID: 100}, ""},
		"another kind":   {proxmox.PowerCommand{Node: "pve1.lan", Kind: proxmox.GuestLXC, VMID: 100}, ""},
		"another number": {proxmox.PowerCommand{Node: "pve1.lan", Kind: proxmox.GuestQEMU, VMID: 102}, ""},
		"a template":     {proxmox.PowerCommand{Node: "pve1.lan", Kind: proxmox.GuestQEMU, VMID: 900}, ""},
	} {
		got, known := driver.GuestName(result.Payload, test.command)
		assert.Equal(t, test.want, got, name)
		assert.Equal(t, test.want != "", known, name)
	}

	_, known := driver.GuestName(json.RawMessage("{}"), proxmox.PowerCommand{})
	assert.False(t, known)
}

func TestSearchItems(t *testing.T) {
	t.Parallel()

	result, _ := newCluster(t).poll(t, "")
	connector := domain.Connector{ID: uuid.MustParse("8a8b8c8d-0000-4000-8000-000000000000"), Name: "Home"}
	items := proxmox.New(nil).SearchItems(result.Payload, connector)

	require.Len(t, items, 6)

	page := "/proxmox?connector=8a8b8c8d-0000-4000-8000-000000000000"
	assert.Equal(t, domain.SearchItem{
		Kind: "node", Title: "pve1.lan", Subtitle: "Node, online · Home", URL: page + "&node=pve1.lan",
		Keywords: []string{"proxmox"},
	}, items[0])
	assert.Equal(t, domain.SearchItem{
		Kind: "virtual_machine", Title: "web", Subtitle: "VM 100 on pve1.lan, running · Home",
		URL: page + "&guest=pve1.lan/qemu/100", Keywords: []string{"proxmox", "qemu", "virtual machine", "prod", "edge"},
	}, items[2])
	assert.Equal(t, "container", items[4].Kind)
	assert.Equal(t, page+"&guest=pve2/lxc/200", items[4].URL)

	assert.Empty(t, proxmox.New(nil).SearchItems(json.RawMessage("{}"), connector))
	assert.Empty(t, proxmox.New(nil).SearchItems(json.RawMessage("<"), connector))
}

func TestWhatStrangersSee(t *testing.T) {
	t.Parallel()

	c := newCluster(t)
	result, _ := c.poll(t, "")

	view, raw := embedtest.Show(t, proxmox.New(nil), "proxmox_overview", domain.EmbedConfig{}, c.config(""), result)
	require.NotNil(t, view.Proxmox)
	assert.Equal(t, "ok", view.Status)
	assert.Equal(t, 2, view.Proxmox.NodesOnline)
	assert.Equal(t, 2, view.Proxmox.NodesTotal)
	assert.Equal(t, 1, view.Proxmox.VMsRunning)
	assert.Equal(t, 2, view.Proxmox.VMsTotal)
	assert.Equal(t, 1, view.Proxmox.LXCsRunning)
	assert.Equal(t, 1, view.Proxmox.LXCsTotal)
	assert.InDelta(t, 30, *view.Proxmox.CPUPct, 0.1)
	assert.InDelta(t, 62.5, *view.Proxmox.MemPct, 0.1)
	assert.InDelta(t, 25, *view.Proxmox.DiskPct, 0.1)
	require.Len(t, view.Proxmox.CPU, 1)
	assert.InDelta(t, 30, *view.Proxmox.CPU[0], 0.1)

	for _, private := range []string{"pve1", "pve2", "web", "db", "golden", "nas", "prod", "Xeon", "8.2.4", "127.0.0.1", c.url} {
		assert.NotContains(t, raw, private)
	}

	view, raw = embedtest.Show(t, proxmox.New(nil), "proxmox_overview", domain.EmbedConfig{ShowNames: true}, c.config(""), result)
	require.Len(t, view.Proxmox.Nodes, 2)
	assert.Equal(t, "pve1.lan", view.Proxmox.Nodes[0].Name)
	assert.True(t, view.Proxmox.Nodes[0].Online)
	assert.InDelta(t, 50, *view.Proxmox.Nodes[0].CPUPct, 0.1)
	assert.InDelta(t, 62.5, *view.Proxmox.Nodes[0].MemPct, 0.1)
	assert.InDelta(t, 60, *view.Proxmox.Nodes[0].DiskPct, 0.1)

	for _, private := range []string{"web", "golden", "nas", "prod", "Xeon", "8.2.4", "127.0.0.1"} {
		assert.NotContains(t, raw, private, "only the nodes are named")
	}
}
