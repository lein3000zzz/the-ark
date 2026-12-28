package httpapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/proxmox"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/tailscale"
)

const (
	pveSecret = "11111111-2222-3333-4444-hunter2"
	upid      = "UPID:pve1:0001:0002:66:qmstart:100:ark@pve!dash:"
)

// pve is a Proxmox VE with one node and one virtual machine, which can be told what to do.
type pve struct {
	url string

	mu sync.Mutex
	// name is what the machine is called.
	name string
	// refuse is the message that it refuses with, if any.
	refuse string
	// hang keeps a command waiting, if set.
	hang func()
	sent []string
}

func newPVE(t *testing.T) *pve {
	t.Helper()

	p := &pve{name: "web"}
	server := httptest.NewServer(p)
	t.Cleanup(server.Close)
	p.url = server.URL

	return p
}

func (p *pve) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	hang := p.hang
	p.mu.Unlock()

	if hang != nil && r.Method == http.MethodPost {
		hang()

		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	switch {
	case r.Header.Get("Authorization") != "PVEAPIToken=ark@pve!dash="+pveSecret:
		w.WriteHeader(http.StatusUnauthorized)
	case r.Method == http.MethodPost && p.refuse != "":
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprintf(w, `{"message":%q}`, p.refuse)
	case r.Method == http.MethodPost:
		p.sent = append(p.sent, r.URL.EscapedPath())
		_, _ = fmt.Fprintf(w, `{"data":%q}`, upid)
	case r.URL.Path == "/api2/json/cluster/resources":
		_, _ = fmt.Fprintf(w, `{"data":[{"type":"node","node":"pve1","status":"online","maxcpu":4},
			{"type":"qemu","vmid":100,"name":%q,"node":"pve1","status":"running"}]}`, p.name)
	default:
		_, _ = w.Write([]byte(`{"data":{}}`))
	}
}

func (p *pve) change(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()

	change()
}

func (p *pve) commands() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return slices.Clone(p.sent)
}

func (p *pve) settings(config object) object {
	config["base_url"] = p.url

	return object{
		"kind": "proxmox", "name": "Home", "config": config,
		"secret": object{"token_id": "ark@pve!dash", "token_secret": pveSecret},
	}
}

func connected(t *testing.T) (*app, *browser) {
	t.Helper()

	a := newAppWith(t, observability.NoopUtility(), "http://localhost:3000", nil, proxmox.New(nil), tailscale.New(nil))
	b := a.public()
	b.setUp(t)

	return a, b
}

func command(action, confirm string) object {
	return object{"node": "pve1", "kind": "qemu", "vmid": 100, "action": action, "confirm_name": confirm}
}

// powerAudit returns the entries about power actions, the newest first.
func powerAudit(t *testing.T, b *browser) []object {
	t.Helper()

	var found []object

	for _, entry := range b.must(t, http.StatusOK, http.MethodGet, "/audit", nil)["entries"].([]any) {
		if entry := entry.(object); strings.HasPrefix(entry["action"].(string), proxmox.AuditPower) {
			found = append(found, entry)
		}
	}

	return found
}

func TestPowerActions(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	a, b := connected(t)
	created := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", p.settings(object{"allow_power_actions": true}))
	id := created["id"].(string)
	path := "/connectors/" + id + "/proxmox/power"

	// Nothing was read yet, so nobody knows what the guest is called.
	b.must(t, http.StatusConflict, http.MethodPost, path, command("stop", "web"))
	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)

	for _, action := range []string{"stop", "shutdown"} {
		for _, confirm := range []string{"", "Web", "web ", "db"} {
			body := b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path, command(action, confirm))
			assert.Contains(t, body["detail"], "name")
		}
	}

	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path, command("reboot", "db"))
	assert.Empty(t, p.commands(), "none of those got through")

	for _, want := range []object{command("start", ""), command("reboot", "web"), command("shutdown", "web"), command("stop", "web")} {
		report := b.must(t, http.StatusOK, http.MethodPost, path, want)
		assert.Equal(t, object{"upid": upid, "action": want["action"], "node": "pve1", "kind": "qemu", "vmid": 100.0}, report)
	}

	assert.Equal(t, []string{
		"/api2/json/nodes/pve1/qemu/100/status/start", "/api2/json/nodes/pve1/qemu/100/status/reboot",
		"/api2/json/nodes/pve1/qemu/100/status/shutdown", "/api2/json/nodes/pve1/qemu/100/status/stop",
	}, p.commands())

	p.change(func() { p.refuse = "VM 100 is locked, says " + pveSecret })
	failed := b.must(t, http.StatusFailedDependency, http.MethodPost, path, command("start", ""))
	assert.Contains(t, failed["detail"], "VM 100 is locked, says [hidden]")

	entries := powerAudit(t, b)
	require.Len(t, entries, 15, "refusals and failures are recorded too")

	details := object{
		"connector_id": id, "connector_name": "Home", "node": "pve1", "kind": "qemu", "vmid": 100.0, "guest": "web",
	}
	with := func(more object) object {
		all := object{}
		for _, part := range []object{details, more} {
			for key, value := range part {
				all[key] = value
			}
		}

		return all
	}

	assert.Equal(t, "proxmox.power.start", entries[0]["action"])
	assert.Equal(t, with(object{"result": "failed", "reason": "answered 500 VM 100 is locked, says [hidden]"}), entries[0]["metadata"])

	assert.Equal(t, "proxmox.power.stop", entries[1]["action"])
	assert.Equal(t, with(object{"result": "accepted", "upid": upid}), entries[1]["metadata"])
	assert.Equal(t, testEmail, entries[1]["actor_email"])
	assert.Equal(t, publicIP, entries[1]["ip_address"])
	assert.Equal(t, true, entries[1]["via_cloudflare"])
	assert.Equal(t, false, entries[1]["via_tailnet"])

	assert.Equal(t, "proxmox.power.reboot", entries[5]["action"])
	assert.Equal(t, with(object{"result": "refused", "reason": "the name does not match the guest's"}), entries[5]["metadata"])

	p.change(func() { p.refuse = "" })

	device := a.tailnet()
	device.cookies = b.cookies
	device.must(t, http.StatusOK, http.MethodPost, path, command("start", ""))

	entry := powerAudit(t, b)[0]
	assert.Equal(t, deviceIP, entry["ip_address"])
	assert.Equal(t, true, entry["via_tailnet"])
	assert.Equal(t, false, entry["via_cloudflare"])
}

func TestPowerActionsHaveToBeTurnedOn(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	_, b := connected(t)

	for name, change := range map[string]func(object){
		"not turned on": func(settings object) { delete(settings["config"].(object), "allow_power_actions") },
		"paused":        func(settings object) { settings["enabled"] = false },
	} {
		settings := p.settings(object{"allow_power_actions": true})
		change(settings)

		id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", settings)["id"].(string)
		b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)

		for _, action := range []string{"start", "stop", "shutdown", "reboot"} {
			b.must(t, http.StatusForbidden, http.MethodPost, "/connectors/"+id+"/proxmox/power", command(action, "web"))
		}

		assert.Equal(t, "refused", powerAudit(t, b)[0]["metadata"].(object)["result"], name)
	}

	assert.Empty(t, p.commands())
}

func TestPowerRequestsThatMakeNoSense(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	_, b := connected(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors",
		p.settings(object{"allow_power_actions": true}))["id"].(string)
	path := "/connectors/" + id + "/proxmox/power"

	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)

	for _, change := range []object{
		{"node": "../../access"}, {"node": ".."}, {"node": "."}, {"node": "pve1/qemu/101/status/stop?"}, {"node": "pve1%2f.."},
		{"node": "pve1\n"}, {"node": ""}, {"node": "pve 1"}, {"node": strings.Repeat("a", 64)}, {"node": nil},
		{"kind": "openvz"}, {"kind": "../qemu"}, {"vmid": 0}, {"vmid": -1}, {"vmid": 1.5}, {"vmid": "100"},
		{"action": "destroy"}, {"action": "../../config"}, {"action": ""}, {"force": true},
		{"vmid": 101}, {"node": "pve2"}, {"kind": "lxc"}, // Well-formed, but there is no such guest.
	} {
		body := command("start", "")
		for field, value := range change {
			body[field] = value
		}

		b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path, body)
	}

	assert.Empty(t, p.commands())
	assert.Len(t, powerAudit(t, b), 3, "those that make sense by themselves are recorded")

	b.must(t, http.StatusNotFound, http.MethodPost,
		"/connectors/8a8b8c8d-0000-4000-8000-000000000000/proxmox/power", command("start", ""))

	tailnet := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", object{
		"kind": "tailscale", "name": "Tailnet", "enabled": false,
		"config": object{"tailnet": "-", "auth_mode": "api_key"}, "secret": object{"api_key": "tskey-api-1"},
	})
	b.must(t, http.StatusUnprocessableEntity, http.MethodPost,
		"/connectors/"+tailnet["id"].(string)+"/proxmox/power", command("start", ""))

	entries := powerAudit(t, b)
	require.Len(t, entries, 5)
	assert.Equal(t, "Tailnet", entries[0]["metadata"].(object)["connector_name"])
	assert.Equal(t, "refused", entries[1]["metadata"].(object)["result"])
	assert.Equal(t, "8a8b8c8d-0000-4000-8000-000000000000", entries[1]["target_id"])
}

// A command that is on its way when the server ends has to be in the audit log all the same.
func TestTheServerWaitsForTheAuditLog(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	a, b := connected(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors",
		p.settings(object{"allow_power_actions": true}))["id"].(string)
	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)

	arrived, release := make(chan struct{}), make(chan struct{})
	defer close(release)

	p.change(func() { p.hang = func() { close(arrived); <-release } })

	answered := make(chan int, 1)
	go func() {
		answered <- b.do(http.MethodPost, "/connectors/"+id+"/proxmox/power", command("start", "")).Code
	}()

	<-arrived
	a.connectors.Close()

	entries, err := a.store.AuditPage(t.Context(), 0, 1)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "proxmox.power.start", entries[0].Action)
	assert.Equal(t, "failed", entries[0].Metadata["result"])
	assert.Contains(t, entries[0].Metadata["reason"], "nobody knows whether it was done")
	assert.Equal(t, http.StatusFailedDependency, <-answered)
	assert.Equal(t, http.StatusFailedDependency, b.do(http.MethodPost, "/connectors/"+id+"/proxmox/power", command("start", "")).Code)
}

func TestPowerIsForTheDashboardAlone(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	a, b := connected(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors",
		p.settings(object{"allow_power_actions": true}))["id"].(string)
	path := "/connectors/" + id + "/proxmox/power"

	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)

	assert.Equal(t, http.StatusUnauthorized, a.public().do(http.MethodPost, path, command("start", "")).Code)
	assert.Equal(t, http.StatusForbidden, b.do(http.MethodPost, path, command("start", ""), func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Origin", "https://evil.example")
	}).Code)
	assert.Empty(t, p.commands())
}

// What was read from one cluster says nothing about the guests of another.
func TestPowerNeedsNamesThatAreNews(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	_, b := connected(t)
	settings := p.settings(object{"allow_power_actions": true})
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", settings)["id"].(string)

	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)

	other := newPVE(t)
	other.change(func() { other.name = "db" })

	moved := other.settings(object{"allow_power_actions": true})
	delete(moved, "kind")
	b.must(t, http.StatusOK, http.MethodPut, "/connectors/"+id, moved)

	b.must(t, http.StatusConflict, http.MethodPost, "/connectors/"+id+"/proxmox/power", command("stop", "web"))
	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)
	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, "/connectors/"+id+"/proxmox/power", command("stop", "web"))
	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/proxmox/power", command("stop", "db"))
	assert.Empty(t, p.commands())
	assert.Len(t, other.commands(), 1)
}

func TestPowerActionsShowUpLive(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	a, b := connected(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors",
		p.settings(object{"allow_power_actions": true}))["id"].(string)
	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)

	stream := open(t, a, b)
	require.Eventually(t, func() bool { return a.hub.Subscribers() == 1 }, 5*time.Second, time.Millisecond)

	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/proxmox/power", command("reboot", ""))

	name, data := stream.next(t)
	assert.Equal(t, "connector.snapshot", name, "read again without being asked to")
	assert.Equal(t, id, data["connector_id"])
}

// The real drivers say where a config leads, and the credentials do not follow to another place.
func TestCredentialsStayWithTheirSystem(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	_, b := connected(t)

	tailnet := object{
		"kind": "tailscale", "name": "Tailnet", "config": object{"tailnet": "example.com"},
		"secret": object{"client_id": "client-1", "client_secret": "tskey-client-hunter2"},
	}

	for name, test := range map[string]struct {
		settings  object
		keep, not []object
	}{
		"proxmox": {
			p.settings(object{}),
			[]object{{"base_url": p.url + "/"}, {"base_url": p.url, "allow_power_actions": true}, {"base_url": p.url, "tls_skip_verify": false}},
			[]object{{"base_url": "https://evil.example"}, {"base_url": p.url, "tls_skip_verify": true}},
		},
		"tailscale": {
			tailnet,
			[]object{{"tailnet": "example.com", "expiry_warn_days": 30}, {"tailnet": "example.com", "base_url": "https://api.tailscale.com"}},
			[]object{
				{"tailnet": "example.org"}, {"tailnet": "example.com", "auth_mode": "api_key"},
				{"tailnet": "example.com", "base_url": "https://evil.example"},
			},
		},
	} {
		path := "/connectors/" + b.must(t, http.StatusCreated, http.MethodPost, "/connectors", test.settings)["id"].(string)

		for _, config := range test.keep {
			updated := b.must(t, http.StatusOK, http.MethodPut, path, object{"name": name, "config": config})
			assert.Equal(t, true, updated["has_secret"], "%v", config)
		}

		for _, config := range test.not {
			refused := b.must(t, http.StatusUnprocessableEntity, http.MethodPut, path, object{"name": name, "config": config})
			assert.Contains(t, refused["detail"], "enter its credentials again", "%v", config)
		}

		unknown := b.must(t, http.StatusUnprocessableEntity, http.MethodPut, path,
			object{"name": name, "config": object{"token_secret": pveSecret}})
		assert.NotContains(t, unknown["detail"], pveSecret)
	}
}

// The way that every plugin has leads to the same, with the same rules and the same entries.
func TestPowerAsAnActionOfThePlugin(t *testing.T) {
	t.Parallel()

	p := newPVE(t)
	_, b := connected(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors",
		p.settings(object{"allow_power_actions": true}))["id"].(string)
	path := "/connectors/" + id + "/actions/power"

	b.must(t, http.StatusConflict, http.MethodPost, path, object{"params": command("start", ""), "confirmed": true})
	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/poll", nil)

	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path, object{"params": command("start", "")})
	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path, object{"params": command("stop", ""), "confirmed": true})
	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path, object{"params": command("stop", "db"), "confirmed": true})
	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path, object{"params": object{"node": "../x"}, "confirmed": true})
	b.must(t, http.StatusNotFound, http.MethodPost, "/connectors/"+id+"/actions/destroy", object{"confirmed": true})
	b.must(t, http.StatusNotFound, http.MethodPost, "/connectors/"+id+"/queries/logs", object{})
	assert.Empty(t, p.commands())

	report := b.must(t, http.StatusOK, http.MethodPost, path, object{"params": command("stop", "web"), "confirmed": true})
	assert.Equal(t, object{"action": "power", "pending": true, "data": object{"upid": upid}}, report)
	assert.Len(t, p.commands(), 1)

	entries := powerAudit(t, b)
	require.Len(t, entries, 5)
	assert.Equal(t, "proxmox.power.stop", entries[0]["action"])
	assert.Equal(t, "accepted", entries[0]["metadata"].(object)["result"])
	assert.Equal(t, upid, entries[0]["metadata"].(object)["upid"])

	view := b.must(t, http.StatusOK, http.MethodGet, "/connectors/"+id+"/view", nil)
	assert.Equal(t, false, view["supported"], "it has pages of its own")
	assert.Empty(t, view["blocks"])
}

// What can be refused without the credentials is, also when there are none.
func TestPowerIsRefusedBeforeTheCredentialsAreOpened(t *testing.T) {
	t.Parallel()

	_, b := connected(t)
	b.must(t, http.StatusOK, http.MethodPost, "/settings/import", object{
		"yaml": "version: 1\nconnectors:\n  - {kind: proxmox, name: Home, config: {base_url: 'https://pve.example.com', allow_power_actions: true}}\n",
	})

	connector := b.must(t, http.StatusOK, http.MethodGet, "/connectors", nil)["connectors"].([]any)[0].(object)
	assert.Equal(t, false, connector["has_secret"])

	b.must(t, http.StatusConflict, http.MethodPost, "/connectors/"+connector["id"].(string)+"/proxmox/power", command("start", ""))
	assert.Equal(t, "refused", powerAudit(t, b)[0]["metadata"].(object)["result"])
}
