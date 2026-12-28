package embeds_test

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/embeds"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/embedtest"
	"github.com/lein3000zzz/the-ark/internal/memstore"
	"github.com/lein3000zzz/the-ark/internal/plugintest"
)

// The kinds of connectors and embeds of the plugins that come with The Ark.
const (
	kindProxmox   domain.ConnectorKind = "proxmox"
	kindTailscale domain.ConnectorKind = "tailscale"
	kindGrafana   domain.ConnectorKind = "grafana"
	kindCLIProxy  domain.ConnectorKind = "cliproxy"

	embedProxmox   domain.EmbedKind = "proxmox_overview"
	embedTailscale domain.EmbedKind = "tailscale_overview"
	embedAlerts    domain.EmbedKind = "grafana_alerts"
	embedMetric    domain.EmbedKind = "grafana_metric"
	embedCLIProxy  domain.EmbedKind = "cliproxy_overview"
)

type health struct {
	mu sync.Mutex
	is domain.Health
}

func (h *health) Health(context.Context) domain.Health {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.is
}

func (h *health) fail() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.is.Status, h.is.Database.Status = domain.HealthDegraded, domain.ComponentDown
}

type fixture struct {
	*embeds.Service

	store  *memstore.Store
	hub    *events.Hub
	health *health
	// registry has the plugins that decide what strangers see of a connector.
	registry *ports.PluginRegistry
	actor    uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	f := &fixture{store: memstore.New(), hub: events.New(), registry: plugintest.Registry(t), actor: uuid.New(), health: &health{is: domain.Health{
		Status: domain.HealthOK, Database: domain.ComponentHealth{Status: domain.ComponentUp, Latency: 7 * time.Millisecond},
	}}}
	f.Service = embeds.New(embeds.Options{Store: f.store, Events: f.hub, Health: f.health, Registry: f.registry, Log: logging.Noop()})

	return f
}

func (f *fixture) add(t *testing.T, embed domain.Embed) domain.Embed {
	t.Helper()

	if embed.Title == "" {
		embed.Title = "Embed"
	}

	embed.Enabled = true

	saved, err := f.Create(t.Context(), domain.Client{IP: "203.0.113.9"}, f.actor, embed)
	require.NoError(t, err)

	return saved
}

func (f *fixture) connector(t *testing.T, kind domain.ConnectorKind, config string) uuid.UUID {
	t.Helper()

	connector, err := f.store.CreateConnector(t.Context(), domain.Connector{
		ID: uuid.New(), Kind: kind, Name: "Private name", Enabled: true, Config: json.RawMessage(config),
		LastError: "dial tcp 10.0.0.5:8006: refused",
	})
	require.NoError(t, err)

	return connector.ID
}

func (f *fixture) record(
	t *testing.T, source domain.SourceKind, id uuid.UUID, status domain.Status, payload string, metrics map[string]float64,
) {
	t.Helper()

	latency := 23

	var samples []domain.MetricSample
	for key, value := range metrics {
		samples = append(samples, domain.MetricSample{Key: key, Value: value})
	}

	snapshot := domain.Snapshot{
		SourceKind: source, SourceID: id, Status: status, Payload: json.RawMessage(payload), RecordedAt: time.Now(),
	}
	if status != domain.StatusError {
		snapshot.LatencyMS = &latency
	}

	saved, err := telemetry.Record(t.Context(), f.store, snapshot, samples)
	require.NoError(t, err)

	kind := domain.EventConnectorSnapshot
	if source == domain.SourceBookmark {
		kind = domain.EventBookmarkProbe
	}

	f.hub.Publish(domain.Event{Kind: kind, Snapshot: &saved, Reason: "dial tcp 10.0.0.5:8006: refused"})
}

func (f *fixture) bookmark(t *testing.T, title, group string) domain.Bookmark {
	t.Helper()

	bookmark, err := f.store.CreateBookmark(t.Context(), domain.Bookmark{
		ID: uuid.New(), Title: title, Group: group, URL: "https://films.lan:8443/?key=abc", Description: "In the basement",
		Icon: "https://icons.lan/a.png", Probe: domain.Probe{Type: domain.ProbeTCP, Target: "10.0.0.7:32400"},
		ProbeAssertions: domain.ProbeAssertions{
			ExpectedStatuses: []int{299}, BodyContains: "canary", JSONPath: "canary.ok", JSONOp: domain.JSONEq, JSONValue: "canary",
			HeaderName: "X-Canary", HeaderContains: "canary",
		},
	})
	require.NoError(t, err)

	return bookmark
}

// show returns the view, and everything a stranger gets of it: as JSON and as a badge.
func (f *fixture) show(t *testing.T, embed domain.Embed) (embedtest.View, string) {
	t.Helper()

	shown, err := f.View(t.Context(), embed.Token)
	require.NoError(t, err)

	view := embedtest.Wire(shown)

	raw, err := json.Marshal(view)
	require.NoError(t, err)

	badge, err := f.Badge(t.Context(), embed.Token, embeds.BadgeLook{})
	require.NoError(t, err)

	return view, string(raw) + "\n" + string(badge)
}

const (
	proxmoxPayload = `{
		"summary":{"nodes_total":4,"nodes_online":3,"vms_total":9,"vms_running":7,"lxcs_total":5,"lxcs_running":4,
			"cpu_pct":34,"mem_used_bytes":1,"mem_total_bytes":2,"secret_summary":"canary"},
		"nodes":[
			{"name":"pve1","status":"online","cpu_pct":34.44,"cpu_cores":8,"cpu_model":"canary","mem_used":1,"mem_total":2,
				"disk_used":1,"disk_total":4,"pve_version":"canary","kernel":"canary"},
			{"name":"pve2","status":"offline","cpu_cores":8},
			{"name":"10.0.0.5","status":"online"},{"name":"https://pve.lan:8006","status":"online"}],
		"guests":[{"vmid":100,"name":"canary-vm","node":"pve1","tags":["canary"],"mem_used":7654321,"mem_host":7654321}],
		"storage":[{"storage":"canary-nas"}],"url":"https://canary.lan:8006"}`
	tailscalePayload = `{
		"summary":{"devices_total":14,"devices_online":12,"exit_nodes_online":2,"keys_expired":0,"keys_expiring_soon":1},
		"devices":[{"id":"canary","name":"canary.tail1234.ts.net","hostname":"canary","user":"canary@example.com",
			"addresses":["100.64.0.7","fd7a:115c:a1e0::7"]}]}`
	grafanaPayload = `{
		"summary":{"version":"canary","database":"canary","alerts_firing":2,"alerts_pending":1,"alerts_normal":30},
		"alerts":[
			{"name":"Disk full","state":"firing","reason":"canary","labels":{"instance":"canary"},"summary":"canary","folder":"canary",
				"rule_uid":"canary","rule_url":"https://canary.lan/alerting","silence_url":"https://canary.lan/silence"},
			{"name":"Disk full","state":"firing"},{"name":"10.0.0.5:9100 is down","state":"firing"},{"name":"Later","state":"pending"}],
		"rule_problems":[{"name":"canary","message":"canary","rule_url":"https://canary.lan"}],
		"queries":[
			{"id":"cpu","title":"CPU","unit":"%","datasource_uid":"canary","expr":"sum(canary)","legend":"canary","error":"","value":34.4,
				"series":[{"name":"canary","value":1}],"times":[60,120,180],"values":[1,null,34.4]},
			{"id":"bad","title":"Broken","unit":"","datasource_uid":"canary","error":"canary: https://canary.lan/api: 500","value":null,
				"times":[],"values":[]}],
		"dashboards":[{"uid":"canary","title":"canary","url":"https://canary.lan/d/x"}],
		"datasources":[{"uid":"canary","name":"canary"}],"notes":[{"part":"alerts","message":"canary"}]}`
	cliproxyPayload = `{
		"summary":{"version":"canary","in_flight":3,"accounts_total":5,"accounts_healthy":4,"lowest_quotas":[
			{"provider":"alpha","key":"quota.canary","account":"canary@example.com","window":"canary","remaining_pct":91.27,"resets_at":"2026-01-02T03:04:05Z"},
			{"provider":"beta","key":"quota.canary","account":"canary@example.com","window":"canary","remaining_pct":84,"resets_at":null}]},
		"accounts":[{"id":"canary","label":"canary@example.com","message":"canary"}],
		"quotas":[{"account":"canary@example.com","account_id":"canary"}],
		"usage":{"api_keys":[{"name":"sk-canary","host":"canary.lan"}],"models":[{"model":"canary"}]},
		"notes":[{"part":"accounts","message":"canary"}]}`
	grafanaConfig = `{"base_url":"https://canary.lan","queries":[{"id":"cpu","expr":"sum(canary)"},{"id":"bad","expr":"canary"}]}`
)

// bookmarkPayload is all that a probe can have in it, and more.
const bookmarkPayload = `{"status_code":200,"http_status":200,"tls_expires_at":"2031-02-03T04:05:06Z",
	"reason":"canary at 10.0.0.7:32400","tls_issuer":"canary","address":"10.0.0.7",
	"assertions_passed":false,"assertion_error":"body does not contain \"canary\""}`

// certificate is what is known of a service's certificate, and of its answer.
var certificate = []string{"tls", "2031", "status_code", "http_status", "uptime"}

// private is what no embed may ever give away, however it is set up.
var private = []string{
	"canary", "Private name", "10.0.0.", "100.64.", "fd7a", "ts.net", "@", "sk-", "sum(", ":8006", ".lan:8006",
	"dial tcp", "refused", "basement", "32400", "mem_host", "7654321", "assertion", "Canary",
}

func assertPrivate(t *testing.T, shown string, more ...string) {
	t.Helper()

	// This is no address, and in every picture.
	shown = strings.ReplaceAll(shown, "http://www.w3.org/2000/svg", "")
	shown = strings.ReplaceAll(shown, "@media", "")

	for _, text := range append(more, private...) {
		assert.NotContains(t, shown, text)
	}
}

func TestDefaultsGiveNothingAway(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	names := []string{"pve1", "pve2", "Disk full", "Later", "films.lan", "https://"}
	metrics := map[string]float64{
		"cpu_pct": 34.44, "mem_pct": 50, "disk_pct": 150, "node.canary.cpu_pct": 1, "devices_online": 12, "quota.canary.remaining_pct": 1,
	}

	proxmox := f.connector(t, kindProxmox, `{}`)
	f.record(t, domain.SourceConnector, proxmox, domain.StatusDegraded, proxmoxPayload, metrics)
	view, shown := f.show(t, f.add(t, domain.Embed{Kind: embedProxmox, SourceID: proxmox}))
	assertPrivate(t, shown, names...)
	assert.Contains(t, shown, "3/4 online · 34% CPU")
	assert.Equal(t, "degraded", view.Status)
	assert.InDelta(t, 34.4, *view.Proxmox.CPUPct, 0)
	assert.InDelta(t, 100, *view.Proxmox.DiskPct, 0)
	assert.Nil(t, view.Proxmox.Nodes)
	assert.Len(t, view.Proxmox.Times, 1)

	tailnet := f.connector(t, kindTailscale, `{"tailnet":"canary"}`)
	f.record(t, domain.SourceConnector, tailnet, domain.StatusDegraded, tailscalePayload, metrics)
	view, shown = f.show(t, f.add(t, domain.Embed{Kind: embedTailscale, SourceID: tailnet}))
	assertPrivate(t, shown, names...)
	assert.Contains(t, shown, "12/14 online · check keys")
	assert.Equal(t, "warning", view.Tailscale.KeyHealth)

	grafana := f.connector(t, kindGrafana, grafanaConfig)
	f.record(t, domain.SourceConnector, grafana, domain.StatusDegraded, grafanaPayload, metrics)
	view, shown = f.show(t, f.add(t, domain.Embed{Kind: embedAlerts, SourceID: grafana}))
	assertPrivate(t, shown, names...)
	assert.Contains(t, shown, "2 firing · 1 pending")
	assert.Nil(t, view.Alerts.Names)

	view, shown = f.show(t, f.add(t, domain.Embed{
		Kind: embedMetric, SourceID: grafana, Config: domain.EmbedConfig{QueryID: "cpu"},
	}))
	assertPrivate(t, shown, names...)
	assert.Contains(t, shown, ">34.4%<")
	assert.Equal(t, "ok", view.Status)
	assert.Equal(t, []int64{60, 120, 180}, view.Metric.Timestamps)
	assert.Nil(t, view.Metric.Values[1])

	view, shown = f.show(t, f.add(t, domain.Embed{
		Kind: embedMetric, SourceID: grafana, Config: domain.EmbedConfig{QueryID: "bad"},
	}))
	assertPrivate(t, shown, names...)
	assert.Equal(t, "error", view.Status)

	proxy := f.connector(t, kindCLIProxy, `{}`)
	f.record(t, domain.SourceConnector, proxy, domain.StatusOK, cliproxyPayload, metrics)
	view, shown = f.show(t, f.add(t, domain.Embed{Kind: embedCLIProxy, SourceID: proxy}))
	assertPrivate(t, shown, names...)
	assert.Contains(t, shown, "healthy · 84% quota")
	assert.Len(t, view.CLIProxy.Quotas, 2)
	assert.InDelta(t, 91.3, view.CLIProxy.Quotas[0].RemainingPct, 0)

	film, other := f.bookmark(t, "Films", "Media"), f.bookmark(t, "nas at 10.0.0.9", "Files")
	f.record(t, domain.SourceBookmark, film.ID, domain.StatusError, `{"reason":"dial tcp 10.0.0.7:32400: refused"}`, nil)
	f.record(t, domain.SourceBookmark, film.ID, domain.StatusOK, bookmarkPayload, nil)
	f.record(t, domain.SourceBookmark, other.ID, domain.StatusError, `{"reason":"dial tcp 10.0.0.7:32400: refused"}`, nil)

	view, shown = f.show(t, f.add(t, domain.Embed{Kind: domain.EmbedBookmarks}))
	assertPrivate(t, shown, append(names, certificate...)...)
	assert.Contains(t, shown, "1/2 up")
	assert.Equal(t, "degraded", view.Status)
	assert.Equal(t, "nas at •••", view.Bookmarks.Items[1].Title)

	view, shown = f.show(t, f.add(t, domain.Embed{Kind: domain.EmbedBookmarkStatus, SourceID: film.ID}))
	assertPrivate(t, shown, append(names, certificate...)...)
	assert.Contains(t, shown, "up · 23 ms")
	assert.InDelta(t, 50, *view.Bookmarks.Items[0].AvailabilityPct, 0)
	assert.Len(t, view.Bookmarks.Items[0].Times, 2)
	assert.Nil(t, view.Bookmarks.Items[0].Latencies[0])

	view, shown = f.show(t, f.add(t, domain.Embed{Kind: domain.EmbedSystemHealth}))
	assertPrivate(t, shown, names...)
	assert.Contains(t, shown, "operational")
	assert.Equal(t, &embeds.SystemHealthView{Database: "up"}, view.SystemHealth)
}

func TestWhatAnEmbedMayShow(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	proxmox := f.connector(t, kindProxmox, `{}`)
	f.record(t, domain.SourceConnector, proxmox, domain.StatusDegraded, proxmoxPayload, nil)
	view, shown := f.show(t, f.add(t, domain.Embed{
		Kind: embedProxmox, SourceID: proxmox, Config: domain.EmbedConfig{ShowNames: true},
	}))
	assertPrivate(t, shown, "https://")
	require.Len(t, view.Proxmox.Nodes, 4)
	assert.Equal(t, "pve1", view.Proxmox.Nodes[0].Name)
	assert.InDelta(t, 34.4, *view.Proxmox.Nodes[0].CPUPct, 0)
	assert.InDelta(t, 25, *view.Proxmox.Nodes[0].DiskPct, 0)
	assert.False(t, view.Proxmox.Nodes[1].Online)
	assert.Nil(t, view.Proxmox.Nodes[1].CPUPct)
	assert.Equal(t, "•••", view.Proxmox.Nodes[2].Name, "a name can be an address")
	assert.Equal(t, "•••", view.Proxmox.Nodes[3].Name)

	grafana := f.connector(t, kindGrafana, grafanaConfig)
	f.record(t, domain.SourceConnector, grafana, domain.StatusDegraded, grafanaPayload, nil)
	view, shown = f.show(t, f.add(t, domain.Embed{
		Kind: embedAlerts, SourceID: grafana, Config: domain.EmbedConfig{ShowAlertNames: true},
	}))
	assertPrivate(t, shown, "https://")
	assert.Equal(t, []string{"Disk full", "••• is down"}, view.Alerts.Names)

	film := f.bookmark(t, "Films", "Media")
	f.bookmark(t, "Files", "Other")

	linked := f.add(t, domain.Embed{
		Kind: domain.EmbedBookmarks, Config: domain.EmbedConfig{ShowLinks: true, GroupName: "Media"},
	})
	view, shown = f.show(t, linked)
	assertPrivate(t, shown)
	require.Len(t, view.Bookmarks.Items, 1)
	assert.Equal(t, film.URL, view.Bookmarks.Items[0].URL)
	assert.Equal(t, "unknown", view.Status)

	f.record(t, domain.SourceBookmark, film.ID, domain.StatusOK, bookmarkPayload, nil)
	view, shown = f.show(t, linked)
	assertPrivate(t, shown, certificate...)
	assert.Equal(t, "ok", view.Status)

	// Something that got into the database in another way.
	film.URL = "javascript:alert(1)"
	_, err := f.store.UpdateBookmark(t.Context(), film)
	require.NoError(t, err)

	view, _ = f.show(t, f.add(t, domain.Embed{
		Kind: domain.EmbedBookmarkStatus, SourceID: film.ID, Config: domain.EmbedConfig{ShowLinks: true},
	}))
	assert.Empty(t, view.Bookmarks.Items[0].URL)
}

// What a probe expects, and what it found instead, is for those who are signed in.
func TestAssertionsAreNotForStrangers(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	film := f.bookmark(t, "Films", "Media")

	for _, embed := range []domain.Embed{
		{Kind: domain.EmbedBookmarks, Config: domain.EmbedConfig{ShowLinks: true, GroupName: "Media", BadgeLabel: "Links"}},
		{Kind: domain.EmbedBookmarkStatus, SourceID: film.ID, Config: domain.EmbedConfig{ShowLinks: true, BadgeLabel: "Film"}},
	} {
		saved := f.add(t, embed)

		updates, err := f.Watch(t.Context(), saved.Token)
		require.NoError(t, err)

		<-updates

		for _, status := range []domain.Status{domain.StatusDegraded, domain.StatusError, domain.StatusOK} {
			f.record(t, domain.SourceBookmark, film.ID, status, bookmarkPayload, nil)

			view, shown := f.show(t, saved)
			assertPrivate(t, shown, "status_code", "expected_statuses")
			assert.Equal(t, "https://films.lan:8443/?key=abc", view.Bookmarks.Items[0].URL, "the link was asked for")
			assert.Equal(t, string(status), view.Bookmarks.Items[0].Status)
		}

		raw, err := json.Marshal(embedtest.Wire((<-updates).View))
		require.NoError(t, err)
		assertPrivate(t, string(raw), "status_code", "expected_statuses")
	}
}

// A failure is a status and nothing else, and what is not known is not made up.
func TestNothingIsKnown(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	kinds := map[domain.EmbedKind]domain.EmbedConfig{
		embedProxmox: {ShowNames: true}, embedTailscale: {}, embedAlerts: {ShowAlertNames: true},
		embedMetric: {QueryID: "cpu"}, embedCLIProxy: {},
	}

	for kind, config := range kinds {
		owner, _ := f.registry.OwnerOfEmbed(kind)
		source := f.connector(t, domain.ConnectorKind(owner), grafanaConfig)
		embed := f.add(t, domain.Embed{Kind: kind, SourceID: source, Config: config, Title: "Mine"})
		nothing := embedtest.View{Kind: string(kind), Title: "Mine", Status: "unknown", AllowedOrigins: []string{}}

		view, shown := f.show(t, embed)
		assert.Equal(t, nothing, view, "before the first poll")
		assert.Contains(t, shown, "no data")

		for _, odd := range []string{`{}`, `{"summary":null}`, `{"summary":"x","queries":7}`} {
			f.record(t, domain.SourceConnector, source, domain.StatusOK, odd, nil)

			_, shown = f.show(t, embed)
			assertPrivate(t, shown)
		}

		f.record(t, domain.SourceConnector, source, domain.StatusError, `{"reason":"canary"}`, nil)

		view, shown = f.show(t, embed)
		assertPrivate(t, shown)
		assert.Equal(t, "error", view.Status)
		assert.Contains(t, shown, ">down<")

		view.Status, view.UpdatedAt = "unknown", nil
		assert.Equal(t, nothing, view)

		saved, err := f.store.Connector(t.Context(), source)
		require.NoError(t, err)

		saved.Enabled = false
		_, err = f.store.UpdateConnector(t.Context(), saved)
		require.NoError(t, err)

		view, _ = f.show(t, embed)
		assert.Equal(t, nothing, view, "what a paused connector said is not how things are")

		require.NoError(t, f.store.DeleteConnector(t.Context(), source))

		view, _ = f.show(t, embed)
		assert.Equal(t, nothing, view, "it is gone")
	}

	bookmark := f.bookmark(t, "Films", "Media")
	embed := f.add(t, domain.Embed{Kind: domain.EmbedBookmarkStatus, SourceID: bookmark.ID})
	require.NoError(t, f.store.DeleteBookmark(t.Context(), bookmark.ID))

	view, _ := f.show(t, embed)
	assert.Equal(t, "unknown", view.Status)
	assert.Nil(t, view.Bookmarks)

	f.health.fail()
	view, shown := f.show(t, f.add(t, domain.Embed{Kind: domain.EmbedSystemHealth}))
	assert.Equal(t, "degraded", view.Status)
	assert.Contains(t, shown, ">degraded<")
}

func TestSourcesHaveToFit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	proxmox, grafana := f.connector(t, kindProxmox, `{}`), f.connector(t, kindGrafana, grafanaConfig)
	bookmark := f.bookmark(t, "Films", "Media")

	for name, embed := range map[string]domain.Embed{
		"no such connector":   {Kind: embedProxmox, SourceID: uuid.New()},
		"another kind":        {Kind: embedProxmox, SourceID: grafana},
		"a bookmark":          {Kind: embedProxmox, SourceID: bookmark.ID},
		"no such bookmark":    {Kind: domain.EmbedBookmarkStatus, SourceID: uuid.New()},
		"a connector instead": {Kind: domain.EmbedBookmarkStatus, SourceID: proxmox},
		"no such metric":      {Kind: embedMetric, SourceID: grafana, Config: domain.EmbedConfig{QueryID: "x"}},
	} {
		var invalid *domain.InvalidError

		embed.Title = "x"
		_, err := f.Create(t.Context(), domain.Client{}, f.actor, embed)
		require.ErrorAs(t, err, &invalid, name)
	}

	embed := f.add(t, domain.Embed{Kind: embedProxmox, SourceID: proxmox})
	require.NoError(t, f.store.DeleteConnector(t.Context(), proxmox))

	embed.Enabled = false
	embed, err := f.Update(t.Context(), domain.Client{}, f.actor, embed)
	require.NoError(t, err, "it can be turned off without its connector")
	assert.False(t, embed.Enabled)

	embed.SourceID = grafana
	_, err = f.Update(t.Context(), domain.Client{}, f.actor, embed)
	require.ErrorContains(t, err, "needs a connector of the kind proxmox")
}

func TestTokens(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	embed, other := f.add(t, domain.Embed{Kind: domain.EmbedSystemHealth}), f.add(t, domain.Embed{Kind: domain.EmbedSystemHealth})
	assert.Regexp(t, `^[A-Za-z0-9_-]{32}$`, embed.Token)
	assert.NotEqual(t, embed.Token, other.Token)

	gone := func(token string) {
		t.Helper()

		_, err := f.View(t.Context(), token)
		require.ErrorIs(t, err, domain.ErrNotFound)
		_, err = f.Badge(t.Context(), token, embeds.BadgeLook{})
		require.ErrorIs(t, err, domain.ErrNotFound)
		_, err = f.Watch(t.Context(), token)
		require.ErrorIs(t, err, domain.ErrNotFound)
	}

	for _, wrong := range []string{"", "x", strings.Repeat("a", 32), embed.Token + "x", embed.Token[:31], embed.ID.String()} {
		gone(wrong)
	}

	rotated, err := f.RotateToken(t.Context(), domain.Client{}, f.actor, embed.ID)
	require.NoError(t, err)
	assert.NotEqual(t, embed.Token, rotated.Token)
	gone(embed.Token)
	f.show(t, rotated)

	rotated.Enabled = false
	_, err = f.Update(t.Context(), domain.Client{}, f.actor, rotated)
	require.NoError(t, err)
	gone(rotated.Token)

	rotated.Enabled = true
	_, err = f.Update(t.Context(), domain.Client{}, f.actor, rotated)
	require.NoError(t, err)
	f.show(t, rotated)

	require.NoError(t, f.Delete(t.Context(), domain.Client{}, f.actor, rotated.ID))
	gone(rotated.Token)
	require.ErrorIs(t, f.Delete(t.Context(), domain.Client{}, f.actor, rotated.ID), domain.ErrNotFound)

	_, err = f.RotateToken(t.Context(), domain.Client{}, f.actor, rotated.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)

	entries, err := f.store.AuditPage(t.Context(), 0, 50)
	require.NoError(t, err)

	var actions []string

	for _, entry := range entries {
		actions = append(actions, entry.Action)
		written := fmt.Sprintf("%+v", entry)

		for _, token := range []string{embed.Token, rotated.Token, other.Token} {
			assert.NotContains(t, written, token)
		}
	}

	assert.Equal(t, []string{"embed.delete", "embed.update", "embed.update", "embed.rotate", "embed.create", "embed.create"}, actions)
	assert.Equal(t, domain.TargetEmbed, entries[0].TargetType)
	assert.Zero(t, f.hub.Subscribers(), "nothing goes on after a refusal")
}

// countingStore counts how often probes are read, and can fail to find embeds.
type countingStore struct {
	ports.Store

	reads atomic.Int64
	down  atomic.Bool
}

func (c *countingStore) RecentSnapshots(
	ctx context.Context, kind domain.SourceKind, ids []uuid.UUID, limit int,
) ([]domain.Snapshot, error) {
	c.reads.Add(1)

	return c.Store.RecentSnapshots(ctx, kind, ids, limit)
}

func (c *countingStore) EmbedByToken(ctx context.Context, token string) (domain.Embed, error) {
	if c.down.Load() {
		return domain.Embed{}, errors.New("dial tcp 10.0.0.5:5432: refused")
	}

	return c.Store.EmbedByToken(ctx, token)
}

// However many have an embed open, a probe is read from the database once for all of them.
func TestPagesShareTheWork(t *testing.T) {
	t.Parallel()

	const pages = 40

	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		store := &countingStore{Store: f.store}
		f.Service = embeds.New(embeds.Options{Store: store, Events: f.hub, Health: f.health, Registry: f.registry, Log: logging.Noop()})

		film := f.bookmark(t, "Films", "Media")
		embed := f.add(t, domain.Embed{Kind: domain.EmbedBookmarks})
		open := make([]<-chan embeds.Update, pages)

		for i := range open {
			updates, err := f.Watch(t.Context(), embed.Token)
			require.NoError(t, err)

			open[i] = updates
			<-updates
		}

		before := store.reads.Load()
		f.record(t, domain.SourceBookmark, film.ID, domain.StatusOK, `{}`, nil)

		for _, updates := range open {
			assert.Equal(t, 1, (<-updates).View.Bookmarks.Up)
		}

		assert.EqualValues(t, 1, store.reads.Load()-before)
	})
}

// It would be odd for the one that shows whether the database is up to say so while it is not.
func TestHealthIsShownWithoutTheDatabase(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		store := &countingStore{Store: f.store}
		f.Service = embeds.New(embeds.Options{Store: store, Events: f.hub, Health: f.health, Registry: f.registry, Log: logging.Noop()})
		embed := f.add(t, domain.Embed{Kind: domain.EmbedSystemHealth})

		updates, err := f.Watch(t.Context(), embed.Token)
		require.NoError(t, err)
		assert.Equal(t, "ok", (<-updates).View.Status)

		store.down.Store(true)
		f.health.fail()

		view := (<-updates).View
		assert.Equal(t, "degraded", view.Status)
		assert.Equal(t, "down", view.SystemHealth.Database)

		store.down.Store(false)
		require.NoError(t, f.Delete(t.Context(), domain.Client{}, f.actor, embed.ID))
		assert.Equal(t, embeds.Update{Gone: true}, <-updates)
	})
}

func TestTitlesHaveNoAddresses(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for title, want := range map[string]string{
		"nas at 10.0.0.9":                                           "nas at •••",
		"laptop.tail1234.ts.net":                                    "•••",
		"NAS 2001:db8:85a3:0:0:8a2e:370:7334":                       "NAS •••",
		"NAS 2001:db8:85a3:0:0:8a2e:370:7334:9100":                  "NAS •••",
		"node:2001:db8:85a3:0:0:8a2e:370:7334":                      "no•••",
		"[fd7a:115c:a1e0::7]:80":                                    "[•••]:80",
		"Backup at 12:30:45":                                        "Backup at 12:30:45",
		"Mail to ada@example.com, see https://ark.lan:8443/x?key=1": "Mail to ••• see •••",
	} {
		view, shown := f.show(t, f.add(t, domain.Embed{
			Kind: domain.EmbedBookmarkStatus, SourceID: f.bookmark(t, title, "x").ID, Title: title,
			Config: domain.EmbedConfig{BadgeLabel: title[:min(len(title), domain.MaxBadgeLabel)]},
		}))
		assert.Equal(t, want, view.Title)
		assert.Equal(t, want, view.Bookmarks.Items[0].Title)

		if want != title {
			assert.NotContains(t, shown, title)
		}
	}
}

func TestTooManyEmbeds(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	for range domain.MaxEmbeds {
		f.add(t, domain.Embed{Kind: domain.EmbedSystemHealth})
	}

	_, err := f.Create(t.Context(), domain.Client{}, f.actor, domain.Embed{Kind: domain.EmbedSystemHealth, Title: "x"})
	require.ErrorContains(t, err, "at most 100 embeds")
}

func TestWatch(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		source, other := f.connector(t, kindTailscale, `{}`), f.connector(t, kindTailscale, `{}`)
		embed := f.add(t, domain.Embed{Kind: embedTailscale, SourceID: source})

		updates, err := f.Watch(t.Context(), embed.Token)
		require.NoError(t, err)
		assert.Equal(t, "unknown", (<-updates).View.Status, "the first comes at once")

		quiet := func(why string) {
			t.Helper()
			time.Sleep(time.Second)
			synctest.Wait()

			select {
			case update := <-updates:
				t.Fatalf("%s: %+v", why, update)
			default:
			}
		}

		f.record(t, domain.SourceConnector, other, domain.StatusOK, tailscalePayload, nil)
		quiet("another connector")

		f.record(t, domain.SourceConnector, source, domain.StatusOK, tailscalePayload, nil)
		assert.Equal(t, 12, embedtest.Wire((<-updates).View).Tailscale.DevicesOnline)

		embed.Title = "Renamed"
		_, err = f.Update(t.Context(), domain.Client{}, f.actor, embed)
		require.NoError(t, err)
		assert.Equal(t, "Renamed", (<-updates).View.Title)

		// However much happens, it is no more than one update in a while.
		start := time.Now()

		for i := range 50 {
			f.record(t, domain.SourceConnector, source, domain.StatusOK,
				strings.Replace(tailscalePayload, `"devices_online":12`, fmt.Sprintf(`"devices_online":%d`, i), 1), nil)
		}

		assert.Equal(t, 49, embedtest.Wire((<-updates).View).Tailscale.DevicesOnline)
		assert.Equal(t, 2*time.Second, time.Since(start))
		quiet("one update for all of them")

		_, err = f.RotateToken(t.Context(), domain.Client{}, f.actor, embed.ID)
		require.NoError(t, err)
		assert.Equal(t, embeds.Update{Gone: true}, <-updates)

		_, open := <-updates
		assert.False(t, open)
		synctest.Wait()
		assert.Zero(t, f.hub.Subscribers())
	})
}

func TestWatchEndsWithTheEmbed(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(*testing.T, *fixture, domain.Embed) error{
		"deleted": func(t *testing.T, f *fixture, embed domain.Embed) error {
			t.Helper()

			return f.Delete(t.Context(), domain.Client{}, f.actor, embed.ID)
		},
		"turned off": func(t *testing.T, f *fixture, embed domain.Embed) error {
			t.Helper()

			embed.Enabled = false
			_, err := f.Update(t.Context(), domain.Client{}, f.actor, embed)

			return err
		},
		"turned off in the database, which no event tells of": func(t *testing.T, f *fixture, embed domain.Embed) error {
			t.Helper()

			embed.Enabled = false
			_, err := f.store.UpdateEmbed(t.Context(), embed)

			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t)
				embed := f.add(t, domain.Embed{Kind: domain.EmbedSystemHealth})

				updates, err := f.Watch(t.Context(), embed.Token)
				require.NoError(t, err)
				assert.Equal(t, "ok", (<-updates).View.Status)

				f.health.fail()
				assert.Equal(t, "degraded", (<-updates).View.Status, "no event tells of the health")

				require.NoError(t, end(t, f, embed))
				assert.Equal(t, embeds.Update{Gone: true}, <-updates)

				_, open := <-updates
				assert.False(t, open)
			})
		})
	}
}

func TestBadgeEscapesEverything(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	evil := `</text><script>alert("1")</script>&'` + "\x00\x1b\u202e"
	short := `<script>"&'`

	configured := f.add(t, domain.Embed{Kind: domain.EmbedSystemHealth, Config: domain.EmbedConfig{BadgeLabel: short}})
	titled := f.add(t, domain.Embed{Kind: domain.EmbedBookmarkStatus, Title: short, SourceID: f.bookmark(t, "x", "y").ID})
	grafana := f.connector(t, kindGrafana, `{"queries":[{"id":"a"}]}`)
	f.record(t, domain.SourceConnector, grafana, domain.StatusOK,
		`{"queries":[{"id":"a","title":"x","unit":"<script>\"&","value":7}]}`, nil)
	unit := f.add(t, domain.Embed{Kind: embedMetric, SourceID: grafana, Config: domain.EmbedConfig{QueryID: "a"}})

	looks := []embeds.BadgeLook{
		{}, {Label: evil}, {Style: "soft", Theme: "light"}, {Style: "soft", Theme: "auto"}, {Style: evil, Theme: evil},
		{Label: strings.Repeat("<&", 500)}, {Label: "日本語 🎬"}, {Label: "\xff\xfe\uffff"},
	}

	for _, embed := range []domain.Embed{configured, titled, unit} {
		for _, look := range looks {
			raw, err := f.Badge(t.Context(), embed.Token, look)
			require.NoError(t, err)

			picture := string(raw)
			assert.NotContains(t, picture, "<script")
			assert.NotContains(t, picture, `"&"`)
			assert.NotContains(t, picture, "\u202e")
			assert.Less(t, len(picture), 6000)

			// It is well-formed, with the elements it is meant to have and no others.
			decoder := xml.NewDecoder(strings.NewReader(picture))

			for {
				token, err := decoder.Token()
				if errors.Is(err, io.EOF) {
					break
				}

				require.NoError(t, err, picture)

				if element, ok := token.(xml.StartElement); ok {
					assert.Contains(t, []string{"svg", "title", "style", "clipPath", "rect", "g", "path", "circle", "text"}, element.Name.Local)

					for _, attribute := range element.Attr {
						assert.False(t, strings.HasPrefix(attribute.Name.Local, "on"), attribute.Name.Local)
					}
				}
			}
		}
	}

	raw, err := f.Badge(t.Context(), configured.Token, embeds.BadgeLook{})
	require.NoError(t, err)
	assert.Contains(t, string(raw), "&lt;script&gt;&#34;&amp;&#39;: operational")

	light, err := f.Badge(t.Context(), configured.Token, embeds.BadgeLook{Theme: "light"})
	require.NoError(t, err)
	assert.NotEqual(t, raw, light)
}

// careless is a plugin that fails in the way that a test wants.
type careless struct {
	*memstore.Driver

	sanitize func() (domain.EmbedPluginView, error)
}

func (c careless) SanitizeEmbed(
	domain.EmbedKind, domain.Snapshot, []domain.Snapshot, json.RawMessage, domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	return c.sanitize()
}

// Whatever goes wrong within a plugin, strangers see a status and nothing of why.
func TestPluginsThatFail(t *testing.T) {
	t.Parallel()

	for name, sanitize := range map[string]func() (domain.EmbedPluginView, error){
		"an error": func() (domain.EmbedPluginView, error) {
			return domain.EmbedPluginView{Data: json.RawMessage(`{"x":"canary"}`)}, errors.New("canary at 10.0.0.5")
		},
		"a panic":       func() (domain.EmbedPluginView, error) { panic("canary") },
		"no object":     func() (domain.EmbedPluginView, error) { return domain.EmbedPluginView{Data: []byte(`"canary"`)}, nil },
		"no JSON":       func() (domain.EmbedPluginView, error) { return domain.EmbedPluginView{Data: []byte(`canary`)}, nil },
		"an odd status": func() (domain.EmbedPluginView, error) { return domain.EmbedPluginView{Status: "canary"}, nil },
		"an unknown part": func() (domain.EmbedPluginView, error) {
			return domain.EmbedPluginView{Blocks: []domain.UIBlock{{Type: "canary"}}}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			require.NoError(t, f.registry.Register(careless{Driver: memstore.NewDriver("acme"), sanitize: sanitize}))

			source := f.connector(t, "acme", `{}`)
			f.record(t, domain.SourceConnector, source, domain.StatusOK, `{}`, nil)

			view, shown := f.show(t, f.add(t, domain.Embed{Kind: "acme_overview", SourceID: source}))
			assertPrivate(t, shown)
			assert.Equal(t, "ok", view.Status)
			assert.Nil(t, view.PluginData)
			assert.Empty(t, view.Blocks)
		})
	}
}

// An embed whose plugin is gone shows nothing, and can still be turned off.
func TestEmbedsWithoutTheirPlugin(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	source := f.connector(t, kindProxmox, `{}`)
	f.record(t, domain.SourceConnector, source, domain.StatusOK, proxmoxPayload, nil)

	embed := f.add(t, domain.Embed{Kind: embedProxmox, SourceID: source, Config: domain.EmbedConfig{ShowNames: true}})
	assert.True(t, f.registry.Unregister("proxmox"))

	view, shown := f.show(t, embed)
	assertPrivate(t, shown, "pve1")
	assert.Equal(t, "unknown", view.Status)

	changed := embed
	changed.Config.ShowNames = false
	_, err := f.Update(t.Context(), domain.Client{}, f.actor, changed)
	require.ErrorContains(t, err, "plugin")

	embed.Enabled = false
	embed, err = f.Update(t.Context(), domain.Client{}, f.actor, embed)
	require.NoError(t, err)
	assert.False(t, embed.Enabled)
	assert.True(t, embed.Config.ShowNames)
}

// demanding is a later version of a plugin, whose embeds need something that nobody was asked for.
type demanding struct{ *memstore.Driver }

func (d demanding) Manifest() domain.PluginManifest {
	manifest := d.Driver.Manifest()
	manifest.EmbedSpecs[0].ConfigFields = []domain.PluginField{{Key: "zone", Label: "Zone", Type: domain.FieldString, Required: true}}

	return manifest
}

func TestEmbedsOfAnotherVersionCanBeTurnedOff(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	require.NoError(t, f.registry.Register(memstore.NewDriver("acme")))

	embed := f.add(t, domain.Embed{
		Kind: "acme_overview", SourceID: f.connector(t, "acme", `{}`), Config: domain.EmbedConfig{ShowNames: true},
	})

	assert.True(t, f.registry.Unregister("acme"))
	require.NoError(t, f.registry.Register(demanding{memstore.NewDriver("acme")}))

	changed := embed
	changed.Config.BadgeLabel = "New"
	_, err := f.Update(t.Context(), domain.Client{}, f.actor, changed)
	require.Error(t, err)

	embed.Enabled = false
	embed, err = f.Update(t.Context(), domain.Client{}, f.actor, embed)
	require.NoError(t, err)
	assert.False(t, embed.Enabled)
}
