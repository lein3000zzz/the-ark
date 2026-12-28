package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const (
	pingID     = "testping"
	pingSecret = "ping-hunter2"
	pingHost   = "10.20.30.40"
	pingName   = "cellar.lan"
)

// ping is a plugin that nothing in The Ark knows of. It watches hosts that are not there.
type ping struct {
	mu        sync.Mutex
	secrets   []string
	restarted []string
}

var (
	_ ports.ConnectorPlugin   = (*ping)(nil)
	_ ports.ConnectorEndpoint = (*ping)(nil)
	_ ports.SignalExtractor   = (*ping)(nil)
	_ ports.EmbedSanitizer    = (*ping)(nil)
	_ ports.BadgeRenderer     = (*ping)(nil)
	_ ports.ActionExecutor    = (*ping)(nil)
	_ ports.QueryExecutor     = (*ping)(nil)
	_ ports.UIProvider        = (*ping)(nil)
)

func (*ping) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: pingID, Name: "Test ping", Version: "0.1.0", Description: "Watches hosts that are not there.",
		Category: domain.PluginConnector, Source: domain.PluginExternal,
		Capabilities: domain.PluginCapabilities()[:8],
		NavItem:      &domain.PluginNavItem{Slug: pingID, Label: "Ping", Icon: "activity", Order: 90},
		ConfigSchema: []domain.PluginField{
			{Key: "address", Label: "Address", Type: domain.FieldURL, Required: true},
			{Key: "allow_restart", Label: "Allow restarts", Type: domain.FieldBoolean, Default: false},
		},
		SecretSchema: []domain.PluginField{{Key: "token", Label: "Token", Type: domain.FieldSecret, Required: true}},
		WidgetSpecs:  []domain.WidgetSpec{{Kind: "testping_hosts", Title: "Hosts", DefaultColSpan: 2, RequiresConnector: true}},
		EmbedSpecs: []domain.EmbedSpec{{
			Kind: "testping_status", Title: "Hosts", NeedsSource: true, DefaultBadgeLabel: "Ping",
			ConfigFields: []domain.PluginField{{Key: "show_note", Label: "Show the note", Type: domain.FieldBoolean}},
		}},
		ActionSpecs: []domain.ActionSpec{{
			Name: "restart", Label: "Restart", Dangerous: true, RequiresConfirm: true, ConfigGate: "allow_restart",
		}},
		QuerySpecs: []domain.QuerySpec{{Name: "trace", Label: "Trace"}},
	}
}

type pingConfig struct {
	Address      string `json:"address"`
	AllowRestart bool   `json:"allow_restart"`
}

type pingPayload struct {
	Up    int    `json:"up"`
	Total int    `json:"total"`
	Note  string `json:"note"`
	Hosts []struct {
		Name string  `json:"name"`
		IP   string  `json:"ip"`
		Up   bool    `json:"up"`
		MS   float64 `json:"ms"`
	} `json:"hosts"`
}

func strictly(raw json.RawMessage, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	return decoder.Decode(into)
}

func (*ping) ValidateConfig(raw json.RawMessage) error {
	var config pingConfig
	if err := strictly(raw, &config); err != nil {
		return err
	}

	_, err := domain.NormalizeLink(config.Address)

	return err
}

func (*ping) ValidateSecret(raw json.RawMessage) error {
	var secret struct {
		Token string `json:"token"`
	}

	if err := strictly(raw, &secret); err != nil {
		return err
	}

	if secret.Token == "" {
		return domain.Invalid("a token is needed")
	}

	return nil
}

func (*ping) Endpoint(raw json.RawMessage) string {
	var config pingConfig

	_ = json.Unmarshal(raw, &config)

	return config.Address
}

func (*ping) Test(context.Context, json.RawMessage, json.RawMessage) (ports.TestResult, error) {
	return ports.TestResult{Message: "Ping 0.1.0"}, nil
}

func (p *ping) Poll(_ context.Context, _, secret json.RawMessage) (ports.PollResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.secrets = append(p.secrets, string(secret))

	return ports.PollResult{
		Status: domain.StatusOK,
		Payload: json.RawMessage(`{"up":1,"total":2,"note":"In the ` + pingName + ` at ` + pingHost + `","hosts":[
			{"name":"` + pingName + `","ip":"` + pingHost + `","up":true,"ms":1.5},{"name":"attic.lan","ip":"10.20.30.41","up":false}]}`),
		Samples: []domain.MetricSample{{Key: "hosts_up", Value: 1}},
	}, nil
}

func read(snapshot json.RawMessage) (found pingPayload) {
	_ = json.Unmarshal(snapshot, &found)

	return found
}

func (*ping) SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem {
	var items []domain.SearchItem
	for _, host := range read(snapshot).Hosts {
		items = append(items, domain.SearchItem{
			Kind: "host", Title: host.Name, Subtitle: connector.Name, URL: "/plugins/testping?connector=" + connector.ID.String(),
		})
	}

	return items
}

func (*ping) ExtractSignals(snapshot json.RawMessage, _ domain.Connector) []domain.Signal {
	found := read(snapshot)
	signals := []domain.Signal{{Key: "hosts.up", Label: "Hosts up", Kind: domain.SignalNumeric, Value: float64(found.Up)}}

	for _, host := range found.Hosts {
		signals = append(signals, domain.Signal{
			Key: "host.up", Entity: host.IP, EntityLabel: host.Name, Kind: domain.SignalState, Value: domain.SignalOf(host.Up),
		})
	}

	// One that makes no sense, which nobody gets to see.
	return append(signals, domain.Signal{Key: "host.up", Kind: domain.SignalState, Value: 7})
}

func (*ping) ValidateEmbedConfig(domain.EmbedKind, json.RawMessage, domain.EmbedConfig) error {
	return nil
}

// SanitizeEmbed is careless with the note, to see that no address gets out all the same.
func (*ping) SanitizeEmbed(
	_ domain.EmbedKind, latest domain.Snapshot, _ []domain.Snapshot, _ json.RawMessage, config domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	found := read(latest.Payload)
	public := object{"up": found.Up, "total": found.Total}
	blocks := []domain.UIBlock{
		{Type: domain.BlockStatCards, Stats: []domain.UIStat{{Label: "Hosts", Value: "1 of 2"}}},
		{Type: domain.BlockActions, Actions: []domain.UIAction{{Action: "restart", Label: "Restart"}}},
	}

	if config.Fields["show_note"] == true {
		public["note"] = found.Note
		blocks = append(blocks, domain.UIBlock{Type: domain.BlockMarkdown, Markdown: found.Note})
	}

	raw, err := json.Marshal(public)

	return domain.EmbedPluginView{Status: domain.StatusDegraded, Data: raw, Blocks: blocks}, err
}

func (*ping) RenderBadge(
	_ domain.EmbedKind, latest domain.Snapshot, _ json.RawMessage, _ domain.EmbedConfig,
) (label, value, tone string, ok bool) {
	return "", "1 of 2 up, not " + read(latest.Payload).Hosts[1].Name, "degraded", true
}

func (*ping) ActionAllowed(_ string, raw json.RawMessage) bool {
	var config pingConfig

	return json.Unmarshal(raw, &config) == nil && config.AllowRestart
}

func (p *ping) ExecuteAction(_ context.Context, request domain.PluginActionRequest) (domain.PluginActionResult, error) {
	var params struct {
		Host string `json:"host"`
	}

	if err := strictly(request.Params, &params); err != nil || params.Host == "" {
		return domain.PluginActionResult{}, domain.Invalid("which host?")
	}

	if params.Host == "broken" {
		return domain.PluginActionResult{}, errors.New("no answer to " + pingSecret)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.restarted = append(p.restarted, params.Host)

	return domain.PluginActionResult{
		Message: "Restarting with " + pingSecret, Data: json.RawMessage(`{"job":"7","with":"` + pingSecret + `"}`),
		Details: map[string]any{"host": params.Host}, Pending: true,
	}, nil
}

func (*ping) ExecuteQuery(_ context.Context, request domain.PluginQueryRequest) (domain.PluginQueryResult, error) {
	return domain.PluginQueryResult{Data: json.RawMessage(`{"hops":3,"asked":` + string(request.Params) + `,"with":"` + pingSecret + `"}`)}, nil
}

func (*ping) RenderPage(snapshot json.RawMessage, _ domain.Connector) []domain.UIBlock {
	table := &domain.UITable{Columns: []domain.UIColumn{{Label: "Host"}, {Label: "Address"}}}
	for _, host := range read(snapshot).Hosts {
		table.Rows = append(table.Rows, []domain.UICell{{Text: host.Name, URL: "javascript:alert(1)"}, {Text: host.IP}})
	}

	return []domain.UIBlock{{Type: domain.BlockTable, Table: table}, {Type: "script", Markdown: "<script>alert(1)</script>"}}
}

func (*ping) RenderWidget(
	kind domain.WidgetKind, snapshot json.RawMessage, _ domain.Connector, config json.RawMessage,
) []domain.UIBlock {
	found := read(snapshot)

	return []domain.UIBlock{{Type: domain.BlockFacts, Facts: []domain.UIFact{
		{Label: "Kind", Value: string(kind)}, {Label: "Config", Value: string(config)}, {Label: "First", Value: found.Hosts[0].Name},
	}}}
}

// TestAPluginNobodyKnows adds a plugin while everything runs. Nothing else in the code has its name,
// so whatever works here works for any plugin.
func TestAPluginNobodyKnows(t *testing.T) {
	t.Parallel()

	t.Run("in memory", func(t *testing.T) {
		t.Parallel()
		pluginEndToEnd(t, database{store: memstore.New(), pinger: alwaysUp{}})
	})
	t.Run("on Postgres", func(t *testing.T) {
		t.Parallel()

		db := emptyDatabase(t)
		pluginEndToEnd(t, database{store: db.Store(), pinger: db})
	})
}

func pluginEndToEnd(t *testing.T, db database) {
	t.Helper()

	w := newWorld(t, db)
	owner := w.browser()
	setUpAccount(t, w, owner)
	signInWithCode(t, w, owner)

	settings := object{
		"kind": pingID, "name": "Basement", "config": object{"address": "https://ping.example.com", "allow_restart": true},
		"secret": object{"token": pingSecret},
	}

	owner.get(404, "/plugins/"+pingID)
	owner.send(422, http.MethodPost, "/connectors", settings)

	plugin := &ping{}
	require.NoError(t, w.plugins.Register(plugin))
	require.Error(t, w.plugins.Register(plugin), "there is one already")

	// It is there for the pages to see.
	manifest := owner.get(200, "/plugins/"+pingID)
	assert.Equal(t, "Test ping", manifest["name"])
	assert.Equal(t, "external", manifest["source"])

	var ids []string
	for _, one := range owner.get(200, "/plugins")["plugins"].([]any) {
		ids = append(ids, one.(object)["id"].(string))
	}

	assert.Equal(t, []string{"proxmox", "tailscale", "grafana", "cliproxy", "telegram", "email", "webhook", pingID}, ids)
	w.browser().get(401, "/plugins")

	id := connectPing(t, w, owner, plugin, settings)

	actOnPing(t, owner, plugin, id)
	showPing(t, owner, id)
	token := sharePing(t, w, owner, id)

	// Without it, what was made with it stays, and shows nothing.
	assert.True(t, w.plugins.Unregister(pingID))
	assert.False(t, w.plugins.Unregister(pingID))
	owner.get(404, "/plugins/"+pingID)
	assert.Equal(t, "Basement", owner.get(200, "/connectors/"+id)["connector"].(object)["name"])
	owner.send(404, http.MethodPost, "/connectors/"+id+"/actions/restart", object{"confirmed": true})

	view := w.browser().get(200, "/public/embeds/"+token)
	assert.Equal(t, "unknown", view["status"])
	assert.NotContains(t, view, "plugin_data")

	embed := owner.get(200, "/embeds")["embeds"].([]any)[0].(object)
	owner.send(422, http.MethodPut, "/embeds/"+embed["id"].(string),
		object{"title": "Hosts", "source_id": id, "config": object{"fields": object{"show_note": false}}})
	owner.send(200, http.MethodPut, "/embeds/"+embed["id"].(string),
		object{"title": "Hosts", "source_id": id, "config": embed["config"], "enabled": false})

	require.NoError(t, w.plugins.Register(plugin))
	owner.get(200, "/plugins/"+pingID)
}

func connectPing(t *testing.T, w *world, owner *browser, plugin *ping, settings object) (id string) {
	t.Helper()

	refused := owner.raw(422, http.MethodPost, "/connectors", object{
		"kind": pingID, "name": "x", "config": object{"address": "https://ping.example.com", "token": pingSecret}, "secret": settings["secret"],
	})
	assert.NotContains(t, refused, pingSecret)

	raw := owner.raw(201, http.MethodPost, "/connectors", settings)
	assert.NotContains(t, raw, pingSecret)

	var connector object
	require.NoError(t, json.Unmarshal([]byte(raw), &connector))
	assert.Equal(t, true, connector["has_secret"])
	id = connector["id"].(string)

	// The secret is sealed where it is stored.
	saved, err := w.db.store.Connectors(t.Context())
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.True(t, saved[0].HasSecret())
	assert.NotContains(t, saved[0].SealedSecret, pingSecret)

	// Nobody asks for this one: the scheduler hears of the connector by itself.
	w.eventually(t, "the plugin is polled", func() bool {
		return owner.get(200, "/connectors/"+id)["snapshot"] != nil
	})

	plugin.mu.Lock()
	assert.JSONEq(t, `{"token":"`+pingSecret+`"}`, plugin.secrets[0])
	plugin.mu.Unlock()

	assert.Contains(t, owner.raw(200, http.MethodGet, "/connectors/"+id+"/history?range=1h", nil), "hosts_up")

	hits := owner.get(200, "/search?q=cellar")["results"].([]any)
	require.Len(t, hits, 1)
	assert.Equal(t, "/plugins/testping?connector="+id, hits[0].(object)["url"])
	assert.Equal(t, "/plugins/testping", owner.get(200, "/search?q=basement")["results"].([]any)[0].(object)["url"])

	signals, err := w.connectors.Signals(t.Context(), saved[0].ID)
	require.NoError(t, err)
	require.Len(t, signals, 3)
	assert.Equal(t, domain.Signal{Key: "hosts.up", Label: "Hosts up", Kind: domain.SignalNumeric, Value: 1}, signals[0])
	assert.Equal(t, domain.Signal{Key: "host.up", Entity: pingHost, EntityLabel: pingName, Kind: domain.SignalState, Value: 1}, signals[1])
	assert.Zero(t, signals[2].Value)

	return id
}

func actOnPing(t *testing.T, owner *browser, plugin *ping, id string) {
	t.Helper()

	path := "/connectors/" + id + "/actions/"
	host := object{"host": "cellar"}

	owner.send(404, http.MethodPost, path+"explode", object{})
	owner.send(422, http.MethodPost, path+"restart", object{"params": host})
	owner.send(422, http.MethodPost, path+"restart", object{"params": object{}, "confirmed": true})

	report := owner.send(200, http.MethodPost, path+"restart", object{"params": host, "confirmed": true})
	assert.Equal(t, object{
		"action": "restart", "message": "Restarting with [hidden]", "pending": true, "data": object{"job": "7", "with": "[hidden]"},
	}, report)

	failed := owner.raw(424, http.MethodPost, path+"restart", object{"params": object{"host": "broken"}, "confirmed": true})
	assert.NotContains(t, failed, pingSecret)

	plugin.mu.Lock()
	assert.Equal(t, []string{"cellar"}, plugin.restarted)
	plugin.mu.Unlock()

	var results []any

	for _, entry := range owner.get(200, "/audit?limit=200")["entries"].([]any) {
		if entry := entry.(object); entry["action"] == "plugin.testping.action.restart" {
			results = append(results, entry["metadata"].(object)["result"])
			assert.Equal(t, id, entry["target_id"])
			assert.Equal(t, "Basement", entry["metadata"].(object)["connector_name"])
		}
	}

	assert.Equal(t, []any{"failed", "accepted", "refused", "refused"}, results, "the newest first")
	assert.NotContains(t, owner.raw(200, http.MethodGet, "/audit?limit=200", nil), pingSecret)

	answer := owner.send(200, http.MethodPost, "/connectors/"+id+"/queries/trace", object{"params": host})
	assert.Equal(t, object{"query": "trace", "data": object{"hops": 3.0, "asked": host, "with": "[hidden]"}}, answer)
	owner.send(404, http.MethodPost, "/connectors/"+id+"/queries/dump", object{})
}

func showPing(t *testing.T, owner *browser, id string) {
	t.Helper()

	page := owner.get(200, "/connectors/"+id+"/view")
	assert.Equal(t, pingID, page["plugin"])
	assert.Equal(t, true, page["supported"])
	assert.NotNil(t, page["updated_at"])

	blocks := page["blocks"].([]any)
	require.Len(t, blocks, 1, "nobody can draw a script")
	assert.Equal(t, object{"text": pingName}, blocks[0].(object)["table"].(object)["rows"].([]any)[0].([]any)[0], "without the odd link")

	owner.send(422, http.MethodPost, "/widgets", object{"kind": "testping_other", "title": "Hosts"})
	widget := owner.send(201, http.MethodPost, "/widgets",
		object{"kind": "testping_hosts", "title": "Hosts", "config": object{"connector_id": id}, "col_span": 2})

	shown := owner.get(200, "/connectors/"+id+"/view?widget_id="+widget["id"].(string))["blocks"].([]any)[0].(object)
	assert.Equal(t, "facts", shown["type"])
	assert.Equal(t, "testping_hosts", shown["facts"].([]any)[0].(object)["value"])
	assert.Contains(t, shown["facts"].([]any)[1].(object)["value"], id)

	health := owner.send(201, http.MethodPost, "/widgets", object{"kind": "system_health", "title": "Health"})
	owner.get(422, "/connectors/"+id+"/view?widget_id="+health["id"].(string))
}

func sharePing(t *testing.T, w *world, owner *browser, id string) (token string) {
	t.Helper()

	owner.send(422, http.MethodPost, "/embeds", object{"kind": "testping_status", "title": "Hosts"})
	owner.send(422, http.MethodPost, "/embeds",
		object{"kind": "testping_status", "title": "Hosts", "source_id": id, "config": object{"fields": object{"show_all": true}}})

	embed := owner.send(201, http.MethodPost, "/embeds",
		object{"kind": "testping_status", "title": "Hosts", "source_id": id, "config": object{"fields": object{"show_note": true}}})
	token = embed["token"].(string)

	stranger := w.browser()
	raw := stranger.raw(200, http.MethodGet, "/public/embeds/"+token, nil)
	badge, _ := stranger.badge(token)

	for _, private := range []string{pingHost, pingName, "attic", "10.20.30.41", pingSecret, "ping.example.com", "Basement", "restart"} {
		assert.NotContains(t, raw, private)
		assert.NotContains(t, badge, private)
	}

	var view object
	require.NoError(t, json.Unmarshal([]byte(raw), &view))
	assert.Equal(t, "degraded", view["status"])
	assert.Equal(t, object{"up": 1.0, "total": 2.0, "note": "In the ••• at •••"}, view["plugin_data"])
	assert.Len(t, view["blocks"], 2, "without the buttons")

	assert.Contains(t, badge, ">Ping<")
	assert.Contains(t, badge, ">1 of 2 up, not •••<")
	assert.Contains(t, badge, `class="degraded"`)

	return token
}
