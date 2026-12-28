package httpapi_test

import (
	"fmt"
	"io"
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

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/cliproxy"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/proxmox"
)

const managementKey = "mgmt-hunter2"

// cpa is a CLIProxyAPI with one account, which can be told what to do.
type cpa struct {
	url string

	mu sync.Mutex
	// refuse is the message that it refuses with, if any.
	refuse string
	// silent says that it writes no log.
	silent bool
	sent   []string
	read   []string
}

func newCPA(t *testing.T) *cpa {
	t.Helper()

	p := &cpa{}
	server := httptest.NewServer(p)
	t.Cleanup(server.Close)
	p.url = server.URL

	return p
}

func (p *cpa) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()

	body, _ := io.ReadAll(r.Body)
	say := func(status int, text string) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(text))
	}

	if r.Header.Get("Authorization") != "Bearer "+managementKey {
		say(http.StatusUnauthorized, `{"error":"invalid management key"}`)

		return
	}

	if r.Method == http.MethodGet {
		p.read = append(p.read, r.URL.RequestURI())
	}

	switch {
	case r.URL.Path == "/v0/management/auth-files":
		say(http.StatusOK, `{"files":[{"auth_index":"a1","name":"ada.json","provider":"acme","label":"Ada","status":"active","supports_quota":true}]}`)
	case r.URL.Path == "/v0/management/quota/fetch":
		p.sent = append(p.sent, "fetch")
		say(http.StatusOK, `{"groups":[{"buckets":[{"window":"5h","remainingFraction":0.5}]}]}`)
	case r.Method != http.MethodGet && p.refuse != "":
		say(http.StatusBadGateway, fmt.Sprintf(`{"error":%q}`, p.refuse))
	case r.Method != http.MethodGet:
		p.sent = append(p.sent, strings.TrimSpace(r.Method+" "+r.URL.EscapedPath()+" "+string(body)))
		say(http.StatusOK, `{"status":"ok","verified":true}`)
	case r.URL.Path == "/v8/management/observability/logs" && p.silent:
		say(http.StatusBadRequest, `{"error":"logging to file disabled"}`)
	case r.URL.Path == "/v8/management/observability/logs":
		say(http.StatusOK, `{"lines":["started","Authorization: Bearer sk-hunter2hunter2"],"next-cursor":"abc"}`)
	case r.URL.Path == "/v8/management/observability/logs/errors":
		say(http.StatusOK, `{"files":[{"name":"error-one.log","size":7,"modified":1768478400}]}`)
	case r.URL.Path == "/v8/management/observability/logs/errors/error-one.log":
		say(http.StatusOK, "failed with token=hunter2hunter2\n")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (p *cpa) change(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()

	change()
}

// commands returns what changes something.
func (p *cpa) commands() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return slices.DeleteFunc(slices.Clone(p.sent), func(one string) bool { return one == "fetch" })
}

func (p *cpa) fetches() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.sent) - len(slices.DeleteFunc(slices.Clone(p.sent), func(one string) bool { return one == "fetch" }))
}

func (p *cpa) settings(config object) object {
	config["base_url"] = p.url

	return object{"kind": "cliproxy", "name": "Lab", "config": config, "secret": object{"management_key": managementKey}}
}

func withCLIProxy(t *testing.T) (*app, *browser) {
	t.Helper()

	a := newAppWith(t, observability.NoopUtility(), "http://localhost:3000", nil, cliproxy.New(nil), proxmox.New(nil))
	b := a.public()
	b.setUp(t)

	return a, b
}

func actionsAudit(t *testing.T, b *browser) []object {
	t.Helper()

	var found []object

	for _, entry := range b.must(t, http.StatusOK, http.MethodGet, "/audit", nil)["entries"].([]any) {
		if entry := entry.(object); strings.HasPrefix(entry["action"].(string), cliproxy.AuditAction) {
			found = append(found, entry)
		}
	}

	return found
}

func TestCLIProxyActions(t *testing.T) {
	t.Parallel()

	p := newCPA(t)
	a, b := withCLIProxy(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", p.settings(object{"allow_management_actions": true}))["id"].(string)
	path := "/connectors/" + id + "/cliproxy/action"

	for _, test := range []struct {
		body   object
		sent   string
		report object
	}{
		{
			object{"action": "reset_cooldown", "auth_index": "a1"},
			`POST /v8/management/routing/cooldown/reset {"auth_index":"a1"}`, object{"action": "reset_cooldown", "account": "Ada"},
		},
		{
			object{"action": "reset_quota", "auth_index": "a1", "plugin_id": "one"},
			`POST /v0/management/quota/reset {"auth_index":"a1","plugin_id":"one"}`, object{"action": "reset_quota", "account": "Ada"},
		},
		{
			object{"action": "set_credential_status", "auth_index": "a1", "disabled": true},
			`PATCH /v8/management/credentials/status {"auth_index":"a1","disabled":true,"name":"ada.json"}`,
			object{"action": "set_credential_status", "account": "Ada"},
		},
		{
			object{"action": "verify_credential", "name": "ada.json"},
			`POST /v8/management/credentials/verify {"auth_index":"a1","name":"ada.json"}`,
			object{"action": "verify_credential", "account": "Ada", "message": "A request went through this account."},
		},
		{
			object{"action": "refresh_credentials"}, `POST /v8/management/credentials/refresh {"all":true}`,
			object{"action": "refresh_credentials", "message": "There is no account whose token can be renewed."},
		},
		{object{"action": "refresh_models"}, `POST /v8/management/models/refresh`, object{"action": "refresh_models"}},
		{
			object{"action": "set_switch", "key": "debug", "value": true},
			`PUT /v0/management/debug {"value":true}`, object{"action": "set_switch"},
		},
	} {
		assert.Equal(t, test.report, b.must(t, http.StatusOK, http.MethodPost, path, test.body))

		sent := p.commands()
		assert.Equal(t, test.sent, sent[len(sent)-1])
	}

	p.change(func() { p.refuse = "no, says " + managementKey })
	failed := b.must(t, http.StatusFailedDependency, http.MethodPost, path, object{"action": "set_switch", "key": "debug", "value": false})
	assert.Contains(t, failed["detail"], "answered 502 no, says [hidden]", "Cloudflare would replace a 502")
	p.change(func() { p.refuse = "" })

	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path, object{"action": "verify_credential", "auth_index": "gone"})

	entries := actionsAudit(t, b)
	require.Len(t, entries, 9, "refusals and failures are recorded too")

	about := object{"connector_id": id, "connector_name": "Lab"}
	with := func(more object) object {
		for key, value := range about {
			more[key] = value
		}

		return more
	}

	assert.Equal(t, "cliproxy.action.verify_credential", entries[0]["action"])
	assert.Equal(t, with(object{"auth_index": "gone", "result": "refused", "reason": "the proxy has no such account"}), entries[0]["metadata"])
	assert.Equal(t, "cliproxy.action.set_switch", entries[1]["action"])
	assert.Equal(t, with(object{"key": "debug", "value": false, "result": "failed", "reason": "answered 502 no, says [hidden]"}), entries[1]["metadata"])
	assert.Equal(t, with(object{"key": "debug", "value": true, "result": "done"}), entries[2]["metadata"])
	assert.Equal(t, with(object{"auth_index": "a1", "account": "Ada", "disabled": true, "result": "done"}), entries[6]["metadata"])
	assert.Equal(t, with(object{"auth_index": "a1", "account": "Ada", "plugin_id": "one", "result": "done"}), entries[7]["metadata"])

	assert.Equal(t, testEmail, entries[2]["actor_email"])
	assert.Equal(t, publicIP, entries[2]["ip_address"])
	assert.Equal(t, true, entries[2]["via_cloudflare"])
	assert.Equal(t, false, entries[2]["via_tailnet"])
	assert.Equal(t, id, entries[2]["target_id"])

	device := a.tailnet()
	device.cookies = b.cookies
	device.must(t, http.StatusOK, http.MethodPost, path, object{"action": "refresh_quota"})

	entry := actionsAudit(t, b)[0]
	assert.Equal(t, "cliproxy.action.refresh_quota", entry["action"])
	assert.Equal(t, deviceIP, entry["ip_address"])
	assert.Equal(t, true, entry["via_tailnet"])
	assert.Equal(t, false, entry["via_cloudflare"])
}

func TestCLIProxyActionsHaveToBeTurnedOn(t *testing.T) {
	t.Parallel()

	guarded := []object{
		{"action": "reset_cooldown", "auth_index": "a1"}, {"action": "reset_quota", "auth_index": "a1"},
		{"action": "set_credential_status", "auth_index": "a1", "disabled": true}, {"action": "verify_credential", "auth_index": "a1"},
		{"action": "refresh_credentials"}, {"action": "set_switch", "key": "debug", "value": true},
	}

	p := newCPA(t)
	_, b := withCLIProxy(t)

	for name, settings := range map[string]object{
		"not turned on": p.settings(object{}),
		"turned off":    p.settings(object{"allow_management_actions": false}),
		"paused":        p.settings(object{"allow_management_actions": true}),
	} {
		settings["enabled"] = name != "paused"
		path := "/connectors/" + b.must(t, http.StatusCreated, http.MethodPost, "/connectors", settings)["id"].(string) + "/cliproxy/action"

		for _, body := range guarded {
			b.must(t, http.StatusForbidden, http.MethodPost, path, body)
			assert.Equal(t, "refused", actionsAudit(t, b)[0]["metadata"].(object)["result"], name)
		}

		assert.Empty(t, p.commands(), name)

		// These change nothing.
		before := p.fetches()
		report := b.must(t, http.StatusOK, http.MethodPost, path, object{"action": "refresh_quota", "auth_index": "a1"})
		assert.Equal(t, "Asked about 1 account.", report["message"])
		assert.Greater(t, p.fetches(), before)
		b.must(t, http.StatusOK, http.MethodPost, path, object{"action": "refresh_models"})
		p.change(func() { p.sent = nil })
	}
}

func TestCLIProxyRequestsThatMakeNoSense(t *testing.T) {
	t.Parallel()

	p := newCPA(t)
	_, b := withCLIProxy(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", p.settings(object{"allow_management_actions": true}))["id"].(string)
	base := "/connectors/" + id + "/cliproxy"

	for _, body := range []object{
		{}, {"action": ""}, {"action": "delete_credential"}, {"action": "../config"},
		{"action": "reset_cooldown"}, {"action": "reset_cooldown", "auth_index": "../a1"}, {"action": "reset_cooldown", "auth_index": "a1/.."},
		{"action": "reset_cooldown", "auth_index": "a1", "force": true}, {"action": "reset_cooldown", "auth_index": 1},
		{"action": "reset_quota", "auth_index": "a1", "plugin_id": "../../config"}, {"action": "reset_quota", "auth_index": "a1", "plugin_id": "a..b"},
		{"action": "set_credential_status", "auth_index": "a1"}, {"action": "set_credential_status", "auth_index": "a1", "disabled": "yes"},
		{"action": "set_credential_status", "name": "../ada.json", "disabled": true},
		{"action": "verify_credential", "name": "/etc/passwd"}, {"action": "verify_credential", "name": `..\ada.json`},
		{"action": "set_switch", "key": "api-keys", "value": true}, {"action": "set_switch", "key": "debug"}, {"action": "set_switch", "value": true},
	} {
		b.must(t, http.StatusUnprocessableEntity, http.MethodPost, base+"/action", body)
	}

	for _, path := range []string{
		"/logs?limit=0", "/logs?limit=1001", "/logs?limit=x", "/logs?cursor=a%26b", "/logs?cursor=..%2F..",
		"/error-logs/main.log", "/error-logs/error-a.txt", "/error-logs/..%2F..%2Fconfig.yaml", "/error-logs/error-..%2F..%2Fconfig.log",
		"/error-logs/error-a..b.log", "/error-logs/error-a%5Cb.log", "/error-logs/error-a%00.log", "/error-logs/error-%252e%252e.log",
	} {
		b.must(t, http.StatusUnprocessableEntity, http.MethodGet, base+path, nil)
	}

	p.change(func() {
		assert.Empty(t, p.sent)
		assert.Empty(t, p.read, "the proxy was not even asked")
	})
	assert.Empty(t, actionsAudit(t, b))

	const nobody = "/connectors/8a8b8c8d-0000-4000-8000-000000000000/cliproxy"

	other := newPVE(t)
	pve := "/connectors/" + b.must(t, http.StatusCreated, http.MethodPost, "/connectors", other.settings(object{}))["id"].(string) + "/cliproxy"

	for base, want := range map[string]int{nobody: http.StatusNotFound, pve: http.StatusUnprocessableEntity} {
		b.must(t, want, http.MethodPost, base+"/action", object{"action": "refresh_quota"})
		b.must(t, want, http.MethodGet, base+"/logs", nil)
		b.must(t, want, http.MethodGet, base+"/error-logs", nil)
		b.must(t, want, http.MethodGet, base+"/error-logs/error-a.log", nil)
	}

	assert.Len(t, actionsAudit(t, b), 2)
}

func TestCLIProxyLogs(t *testing.T) {
	t.Parallel()

	p := newCPA(t)
	_, b := withCLIProxy(t)
	// They change nothing, so they need no permission.
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", p.settings(object{}))["id"].(string)
	base := "/connectors/" + id + "/cliproxy"

	assert.Equal(t, object{
		"logging_to_file": true, "lines": []any{"started", "Authorization: [hidden]"}, "next_cursor": "abc", "cursor_reset": false,
	}, b.must(t, http.StatusOK, http.MethodGet, base+"/logs?cursor=xyz&limit=50", nil))

	p.change(func() { assert.Contains(t, p.read, "/v8/management/observability/logs?cursor=xyz&limit=50") })

	assert.Equal(t, object{"files": []any{
		object{"name": "error-one.log", "size": 7.0, "modified_at": "2026-01-15T12:00:00Z"},
	}}, b.must(t, http.StatusOK, http.MethodGet, base+"/error-logs", nil))

	assert.Equal(t, object{"name": "error-one.log", "text": "failed with token=[hidden]\n", "truncated": false},
		b.must(t, http.StatusOK, http.MethodGet, base+"/error-logs/error-one.log", nil))

	b.must(t, http.StatusFailedDependency, http.MethodGet, base+"/error-logs/error-two.log", nil)

	p.change(func() { p.silent = true })
	assert.Equal(t, object{"logging_to_file": false, "lines": []any{}, "next_cursor": "", "cursor_reset": false},
		b.must(t, http.StatusOK, http.MethodGet, base+"/logs", nil))

	assert.Empty(t, actionsAudit(t, b))
}

func TestCLIProxyIsForTheDashboardAlone(t *testing.T) {
	t.Parallel()

	p := newCPA(t)
	a, b := withCLIProxy(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", p.settings(object{"allow_management_actions": true}))["id"].(string)
	base := "/connectors/" + id + "/cliproxy"
	body := object{"action": "refresh_credentials"}

	assert.Equal(t, http.StatusUnauthorized, a.public().do(http.MethodPost, base+"/action", body).Code)

	for _, path := range []string{"/logs", "/error-logs", "/error-logs/error-one.log"} {
		assert.Equal(t, http.StatusUnauthorized, a.public().do(http.MethodGet, base+path, nil).Code)
	}

	assert.Equal(t, http.StatusForbidden, b.do(http.MethodPost, base+"/action", body, func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Origin", "https://evil.example")
	}).Code)

	p.change(func() { assert.Empty(t, p.sent) })
}

func TestCLIProxyActionsShowUpLive(t *testing.T) {
	t.Parallel()

	p := newCPA(t)
	a, b := withCLIProxy(t)
	id := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", p.settings(object{"allow_management_actions": true}))["id"].(string)

	stream := open(t, a, b)
	require.Eventually(t, func() bool { return a.hub.Subscribers() == 1 }, 5*time.Second, time.Millisecond)

	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+id+"/cliproxy/action", object{"action": "reset_cooldown", "auth_index": "a1"})

	name, data := stream.next(t)
	assert.Equal(t, "connector.snapshot", name, "read again without being asked to")
	assert.Equal(t, id, data["connector_id"])
}

// What the dashboard may do there says nothing about who gets the key.
func TestAllowingActionsKeepsTheManagementKey(t *testing.T) {
	t.Parallel()

	p := newCPA(t)
	_, b := withCLIProxy(t)
	path := "/connectors/" + b.must(t, http.StatusCreated, http.MethodPost, "/connectors", p.settings(object{}))["id"].(string)

	for _, allow := range []bool{true, false} {
		updated := b.must(t, http.StatusOK, http.MethodPut, path,
			object{"name": "Lab", "config": object{"base_url": p.url, "allow_management_actions": allow}})
		assert.Equal(t, true, updated["has_secret"])
	}

	b.must(t, http.StatusUnprocessableEntity, http.MethodPut, path,
		object{"name": "Lab", "config": object{"base_url": "https://evil.example", "allow_management_actions": true}})
	b.must(t, http.StatusUnprocessableEntity, http.MethodPut, path,
		object{"name": "Lab", "config": object{"base_url": p.url, "allow_management_actions": "yes"}})
}

// The way that every plugin has leads to the same, with the same rules and the same entries.
func TestCLIProxyThroughThePlugin(t *testing.T) {
	t.Parallel()

	p := newCPA(t)
	_, b := withCLIProxy(t)
	path := "/connectors/" + b.must(t, http.StatusCreated, http.MethodPost, "/connectors", p.settings(object{}))["id"].(string)

	refused := b.must(t, http.StatusForbidden, http.MethodPost, path+"/actions/manage",
		object{"params": object{"action": "reset_cooldown", "auth_index": "a1"}})
	assert.Equal(t, "Management actions are turned off for this connector.", refused["detail"])
	assert.Empty(t, p.commands())

	// This changes nothing.
	b.must(t, http.StatusOK, http.MethodPost, path+"/actions/manage", object{"params": object{"action": "refresh_quota"}})

	b.must(t, http.StatusOK, http.MethodPut, path,
		object{"name": "Lab", "config": object{"base_url": p.url, "allow_management_actions": true}})
	report := b.must(t, http.StatusOK, http.MethodPost, path+"/actions/manage",
		object{"params": object{"action": "reset_cooldown", "auth_index": "a1"}})
	assert.Equal(t, object{"action": "manage", "pending": false, "data": object{"account": "Ada"}}, report)

	entries := actionsAudit(t, b)
	require.Len(t, entries, 3)
	assert.Equal(t, "cliproxy.action.reset_cooldown", entries[0]["action"])
	assert.Equal(t, "refused", entries[2]["metadata"].(object)["result"])

	logs := b.must(t, http.StatusOK, http.MethodPost, path+"/queries/logs", object{"params": object{"limit": 50}})
	assert.Equal(t, []any{"started", "Authorization: [hidden]"}, logs["data"].(object)["lines"])

	file := b.must(t, http.StatusOK, http.MethodPost, path+"/queries/error_log", object{"params": object{"name": "error-one.log"}})
	assert.Equal(t, "failed with token=[hidden]\n", file["data"].(object)["text"])
	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path+"/queries/error_log", object{"params": object{"name": "../config"}})
	b.must(t, http.StatusOK, http.MethodPost, path+"/queries/error_logs", object{})
}
