package alerts_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
)

func contextWithStop(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()

	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)

	return ctx, stop
}

func TestLinkAChat(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	view, err := f.CreateChannel(t.Context(), domain.Client{}, f.actor(), "pager", alerts.ChannelInput{
		Name: "Mine", Enabled: true, Config: json.RawMessage(`{"note":"x","chat_id":"666","chat":"eve"}`),
		Secret: json.RawMessage(`{"bot_token":"` + botToken + `"}`),
	})
	require.NoError(t, err)
	assert.True(t, view.Linkable)
	assert.Nil(t, view.Chat, "nobody can enter a chat")
	assert.Equal(t, []string{"bot_token"}, view.SecretFields)

	link, err := f.LinkChannel(t.Context(), view.ID)
	require.NoError(t, err)

	code := f.pager.codes[0]
	assert.Contains(t, link.URL, code)
	assert.GreaterOrEqual(t, len(code), 32)
	assert.LessOrEqual(t, len(code), 64)
	assert.True(t, link.ExpiresAt.Equal(f.clock().Add(10*time.Minute)))

	ada := domain.AlertChat{ID: "4711", Name: "ada"}

	require.ErrorIs(t, f.LinkChat(t.Context(), view.ID, "made up", ada), domain.ErrNotFound)
	require.ErrorIs(t, f.LinkChat(t.Context(), uuid.New(), code, ada), domain.ErrNotFound)
	require.NoError(t, f.LinkChat(t.Context(), view.ID, code, ada))
	require.ErrorIs(t, f.LinkChat(t.Context(), view.ID, code, domain.AlertChat{ID: "666"}), domain.ErrNotFound, "it works once")

	channels, err := f.Channels(t.Context())
	require.NoError(t, err)
	assert.Equal(t, &ada, channels[0].Chat)

	// An address that is too old.
	_, err = f.LinkChannel(t.Context(), view.ID)
	require.NoError(t, err)
	f.wait(10 * time.Minute)
	require.ErrorIs(t, f.LinkChat(t.Context(), view.ID, f.pager.codes[1], ada), domain.ErrNotFound)

	edit := func(input alerts.ChannelInput) alerts.ChannelView {
		input.Name, input.Enabled = "Mine", true

		view, err := f.UpdateChannel(t.Context(), domain.Client{}, f.actor(), view.ID, input)
		require.NoError(t, err)

		return view
	}

	assert.Equal(t, &ada, edit(alerts.ChannelInput{Config: json.RawMessage(`{"chat_id":"666"}`)}).Chat, "nor change it")
	assert.Equal(t, &ada, edit(alerts.ChannelInput{Secret: json.RawMessage(`{"bot_token":""}`)}).Chat)
	assert.Nil(t, edit(alerts.ChannelInput{Secret: json.RawMessage(`{"bot_token":"another"}`)}).Chat, "another bot does not know the chat")

	require.NoError(t, f.link(view.ID, "4711", "ada"))

	unlinked, err := f.UnlinkChannel(t.Context(), domain.Client{}, f.actor(), view.ID)
	require.NoError(t, err)
	assert.Nil(t, unlinked.Chat)

	_, err = f.UpdateChannel(t.Context(), domain.Client{}, f.actor(), view.ID, alerts.ChannelInput{Name: "Mine"})
	require.NoError(t, err)
	_, err = f.LinkChannel(t.Context(), view.ID)
	require.Error(t, err, "a channel that is off does not listen")
}

func TestChannelCredentials(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")

	saved, err := f.store.AlertChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	assert.NotContains(t, saved.SealedSecret, botToken)

	opened, err := f.vault.Open(saved.SealedSecret, "alert-channel/"+channel.ID.String()+"/secret")
	require.NoError(t, err)
	assert.JSONEq(t, `{"bot_token":"`+botToken+`"}`, opened)

	for name, input := range map[string]alerts.ChannelInput{
		"a credential in the config": {Name: "x", Config: json.RawMessage(`{"token":"x"}`), Secret: json.RawMessage(`{"bot_token":"x"}`)},
		"no credentials":             {Name: "x"},
		"no name":                    {Secret: json.RawMessage(`{"bot_token":"x"}`)},
		"a list for a secret":        {Name: "x", Secret: json.RawMessage(`[]`)},
	} {
		_, err := f.CreateChannel(t.Context(), domain.Client{}, f.actor(), "pager", input)

		var invalid *domain.InvalidError
		require.ErrorAs(t, err, &invalid, name)
	}

	_, err = f.CreateChannel(t.Context(), domain.Client{}, f.actor(), "proxmox", alerts.ChannelInput{Name: "x"})
	require.Error(t, err, "that is no channel")

	_, err = f.UpdateChannel(t.Context(), domain.Client{}, f.actor(), channel.ID, alerts.ChannelInput{
		Name: "Mine", Secret: json.RawMessage(`{"bot_token":null}`),
	})
	require.Error(t, err, "it is needed")

	entries, err := f.store.AuditPage(t.Context(), 0, 100)
	require.NoError(t, err)

	raw, err := json.Marshal(entries)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), botToken)
	assert.NotContains(t, string(raw), saved.SealedSecret)
	assert.Contains(t, string(raw), domain.AuditAlertChannelCreated)
	assert.Contains(t, string(raw), domain.AuditAlertChannelLinked)
}

func TestRules(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	films := f.bookmark("films")

	for name, rule := range map[string]domain.AlertRule{
		"no name":                 {Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Scope: domain.ScopeAllKind},
		"no such type":            {Name: "x", Type: "x", SourceKind: domain.SourceBookmark, Scope: domain.ScopeAllKind},
		"no such source":          {Name: "x", Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Scope: domain.ScopeSingle, SourceID: uuid.New()},
		"no source":               {Name: "x", Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Scope: domain.ScopeSingle},
		"no such kind":            {Name: "x", Type: domain.RuleStatus, SourceKind: domain.SourceConnector, Scope: domain.ScopeAllKind, ConnectorKind: "toaster"},
		"no such channel":         {Name: "x", Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Scope: domain.ScopeAllKind, ChannelIDs: []uuid.UUID{uuid.New()}},
		"a threshold of nothing":  {Name: "x", Type: domain.RuleThreshold, SourceKind: domain.SourceBookmark, Scope: domain.ScopeAllKind, SignalKey: "latency_ms"},
		"assertions of a cluster": {Name: "x", Type: domain.RuleAssertion, SourceKind: domain.SourceConnector, Scope: domain.ScopeAllKind},
		"no such event":           {Name: "x", Type: domain.RuleArkEvent, SourceKind: domain.SourceArk, SignalKey: "auth.password"},
		"a wrong clear value": {
			Name: "x", Type: domain.RuleThreshold, SourceKind: domain.SourceBookmark, Scope: domain.ScopeAllKind, SignalKey: "latency_ms",
			Config: domain.AlertRuleConfig{FireValue: pointer(90.0), ClearValue: pointer(95.0)},
		},
	} {
		_, err := f.CreateRule(t.Context(), domain.Client{}, f.actor(), rule)

		var invalid *domain.InvalidError
		require.ErrorAs(t, err, &invalid, name)
	}

	rule := f.downRule(domain.SeverityWarning)
	f.breakDown(films)
	f.settle()

	edit := rule.AlertRule
	edit.Name, edit.Severity, edit.StarterKey = "Renamed", domain.SeverityCritical, "bookmark_down"

	view, err := f.UpdateRule(t.Context(), domain.Client{}, f.actor(), edit)
	require.NoError(t, err)
	assert.Equal(t, 1, view.Firing, "another name does not end anything")
	assert.Empty(t, view.StarterKey, "nobody can claim to be one of the pack")

	edit.Config.HoldSeconds = pointer(600)
	view, err = f.UpdateRule(t.Context(), domain.Client{}, f.actor(), edit)
	require.NoError(t, err)
	assert.Zero(t, view.Firing)
	assert.Empty(t, f.firing())
	assert.Empty(t, f.settle())

	f.breakDown(films)
	assert.Equal(t, 1, mustRule(t, f, rule.ID).Pending)

	edit.Enabled = false
	view, err = f.UpdateRule(t.Context(), domain.Client{}, f.actor(), edit)
	require.NoError(t, err)
	assert.Zero(t, view.Pending)

	require.NoError(t, f.DeleteRule(t.Context(), domain.Client{}, f.actor(), rule.ID))
	require.ErrorIs(t, f.DeleteRule(t.Context(), domain.Client{}, f.actor(), rule.ID), domain.ErrNotFound)

	incidents, err := f.Incidents(t.Context(), "", time.Time{}, 10)
	require.NoError(t, err)
	require.Len(t, incidents, 1, "what happened stays")
	assert.Equal(t, uuid.Nil, incidents[0].RuleID)
}

func TestStarterPack(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	pack, err := f.StarterPack(t.Context())
	require.NoError(t, err)
	require.Len(t, pack, 8)

	var keys []string

	for _, starter := range pack {
		keys = append(keys, starter.Key)
		assert.False(t, starter.Created)
		assert.NotEmpty(t, starter.Description)

		// Twice is as good as once.
		require.NoError(t, f.SetStarter(t.Context(), domain.Client{}, f.actor(), starter.Key, true), starter.Key)
		require.NoError(t, f.SetStarter(t.Context(), domain.Client{}, f.actor(), starter.Key, true))
	}

	assert.Equal(t, []string{
		"bookmark_down", "connector_down", "proxmox_node_offline", "proxmox_node_mem_high", "proxmox_cluster_disk_high",
		"tls_cert_expiring", "tailscale_key_expiring", "cliproxy_quota_low",
	}, keys)

	rules, err := f.Rules(t.Context())
	require.NoError(t, err)
	require.Len(t, rules, 8)

	at := slices.IndexFunc(rules, func(rule alerts.RuleView) bool { return rule.StarterKey == "bookmark_down" })
	require.GreaterOrEqual(t, at, 0)

	changed := rules[at].AlertRule
	changed.Name = "My own name"
	_, err = f.UpdateRule(t.Context(), domain.Client{}, f.actor(), changed)
	require.NoError(t, err)

	require.NoError(t, f.SetStarter(t.Context(), domain.Client{}, f.actor(), "bookmark_down", false))

	pack, err = f.StarterPack(t.Context())
	require.NoError(t, err)
	assert.False(t, pack[0].Rule.Enabled)
	assert.Equal(t, "My own name", pack[0].Rule.Name)

	require.NoError(t, f.SetStarter(t.Context(), domain.Client{}, f.actor(), "bookmark_down", true))
	rules, err = f.Rules(t.Context())
	require.NoError(t, err)
	assert.Len(t, rules, 8)

	require.Error(t, f.SetStarter(t.Context(), domain.Client{}, f.actor(), "made_up", true))
}

func TestPreview(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	home, away := f.connector("Home"), f.connector("Away")

	// Two hours of high memory a day, for ten days, of which the last seven count.
	for range 10 * 24 {
		used := 50.0
		if hour := f.clock().Hour(); hour == 3 || hour == 4 {
			used = 95
		}

		f.poll(home, domain.StatusOK, memory("pve-2", used), memory("pve-1", 10))
		f.poll(away, domain.StatusOK, memory("pve-9", 20))
		f.wait(time.Hour)
	}

	rule := domain.AlertRule{
		Name: "Memory", Type: domain.RuleThreshold, SourceKind: domain.SourceConnector, Scope: domain.ScopeAllKind, SignalKey: "node.mem_pct",
		Config: domain.AlertRuleConfig{FireValue: pointer(90.0)},
	}

	preview, err := f.PreviewRule(t.Context(), rule)
	require.NoError(t, err)
	assert.Equal(t, 7, preview.FireCount)
	assert.Equal(t, 2*7*24, preview.Snapshots)
	assert.Equal(t, 2, preview.Sources)
	assert.False(t, preview.Truncated)
	require.Len(t, preview.Events, 14)
	assert.Equal(t, domain.AlertResolve, preview.Events[0].Event, "the newest first")
	assert.Equal(t, "pve-2: Memory at 95 %", preview.Events[1].Title)
	assert.Equal(t, "Home", preview.Events[1].Source)

	rule.Config.FireValue = pointer(99.0)
	preview, err = f.PreviewRule(t.Context(), rule)
	require.NoError(t, err)
	assert.Zero(t, preview.FireCount)
	assert.NotNil(t, preview.Events)

	rules, err := f.Rules(t.Context())
	require.NoError(t, err)
	assert.Empty(t, rules, "nothing is stored")
	assert.Empty(t, f.firing())
	assert.Empty(t, f.settle())

	_, err = f.PreviewRule(t.Context(), domain.AlertRule{Name: "x"})
	require.Error(t, err)

	event, err := f.PreviewRule(t.Context(), domain.AlertRule{Name: "x", Type: domain.RuleArkEvent, SourceKind: domain.SourceArk, SignalKey: domain.ArkNewDevice})
	require.NoError(t, err)
	assert.Zero(t, event.Snapshots)
}

func TestPreviewDoesWhatTheRuleWouldHaveDone(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")

	rules := map[string]domain.AlertRule{
		"down":     {Name: "Down", Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Scope: domain.ScopeAllKind},
		"silence":  {Name: "Silent", Type: domain.RuleNoData, SourceKind: domain.SourceBookmark, Scope: domain.ScopeAllKind},
		"expiry":   {Name: "Expiry", Type: domain.RuleExpiry, SourceKind: domain.SourceConnector, Scope: domain.ScopeAllKind, SignalKey: "key_expiry"},
		"one part": {Name: "Part", Type: domain.RuleNoData, SourceKind: domain.SourceConnector, Scope: domain.ScopeAllKind, SignalKey: "key_expiry"},
		"offline":  {Name: "Offline", Type: domain.RuleStatus, SourceKind: domain.SourceConnector, Scope: domain.ScopeAllKind, SignalKey: "node.online"},
	}

	ids := map[string]uuid.UUID{}
	for name, rule := range rules {
		ids[name] = f.rule(rule).ID
	}

	films, home := f.bookmark("films"), f.connector("Home")
	ends := start.Add(9 * 24 * time.Hour)

	for minute := range 4 * 60 {
		switch {
		case minute > 60 && minute < 70:
			f.down(films)
		case minute > 100 && minute < 120:
		default:
			f.up(films)
		}

		signals := []domain.Signal{state("node.online", "pve-1", minute/20%4 != 1)}
		if minute < 150 || minute > 170 {
			signals = append(signals, ending(ends))
		}

		status := domain.StatusOK
		if minute > 200 && minute < 210 {
			status = domain.StatusError
		}

		f.poll(home, status, signals...)
		f.tick()
		f.wait(time.Minute)
	}

	incidents, err := f.Incidents(t.Context(), "", time.Time{}, 200)
	require.NoError(t, err)

	fired := map[uuid.UUID]int{}
	for _, incident := range incidents {
		fired[incident.RuleID]++
	}

	for name, rule := range rules {
		preview, err := f.PreviewRule(t.Context(), rule)
		require.NoError(t, err)
		assert.Equal(t, fired[ids[name]], preview.FireCount, name)
		assert.Positive(t, preview.FireCount, name)
	}
}

func TestTestARule(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	home := f.connector("Home")
	f.connector("Never read")
	f.poll(home, domain.StatusOK, memory("pve-1", 40), memory("pve-2", 95))

	rule := f.rule(domain.AlertRule{
		Type: domain.RuleThreshold, SourceKind: domain.SourceConnector, SignalKey: "node.mem_pct", Config: domain.AlertRuleConfig{FireValue: pointer(90.0)},
	})

	test, err := f.TestRule(t.Context(), rule.ID)
	require.NoError(t, err)
	assert.True(t, test.WouldFire)
	require.Len(t, test.Readings, 2)
	assert.False(t, test.Readings[0].Bad)
	assert.True(t, test.Readings[1].Bad)
	assert.InDelta(t, 95, *test.Readings[1].Value, 0)
	assert.Equal(t, "pve-2: Memory at 95 %", test.Readings[1].Text)

	assert.Empty(t, f.phase(rule.ID, "pve-2"), "nothing is changed")
	assert.Empty(t, f.settle())

	_, err = f.TestRule(t.Context(), uuid.New())
	require.ErrorIs(t, err, domain.ErrNotFound)

	silent := f.rule(domain.AlertRule{Type: domain.RuleNoData, SourceKind: domain.SourceConnector})
	f.wait(time.Hour)
	test, err = f.TestRule(t.Context(), silent.ID)
	require.NoError(t, err)
	assert.True(t, test.WouldFire)
}

func TestSignals(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	home, films := f.connector("Home"), f.bookmark("films")
	f.bookmark("new")
	f.poll(home, domain.StatusOK, memory("pve-1", 40), memory("pve-1", 41), state("up", "", false))
	f.probe(films, domain.StatusOK, `{"tls_expires_at":"2026-04-01T00:00:00Z","assertions_passed":true}`)

	sources, err := f.Signals(t.Context())
	require.NoError(t, err)
	require.Len(t, sources, 3)

	keys := map[string][]string{}

	for _, source := range sources {
		for _, signal := range source.Signals {
			keys[source.Name] = append(keys[source.Name], signal.Key)
		}
	}

	assert.Equal(t, []string{"up", "node.mem_pct"}, keys["Home"], "each once")
	assert.ElementsMatch(t, []string{"up", "assertion.passed", "tls_expires_at"}, keys["films"])
	assert.Empty(t, keys["new"])
}

func TestSettings(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	settings, err := f.Settings(t.Context())
	require.NoError(t, err)
	assert.False(t, settings.QuietHours.Enabled)
	assert.Equal(t, 300, settings.HeartbeatIntervalSec)

	usual := alerts.Settings{QuietHours: domain.DefaultQuietHours(), HeartbeatIntervalSec: 60}
	with := func(change func(*alerts.SettingsInput)) alerts.SettingsInput {
		input := alerts.SettingsInput{Settings: usual}
		change(&input)

		return input
	}

	for name, input := range map[string]alerts.SettingsInput{
		"no such time":     with(func(in *alerts.SettingsInput) { in.QuietHours.Start = "25:00" }),
		"half a time":      with(func(in *alerts.SettingsInput) { in.QuietHours.End = "8:00" }),
		"no such zone":     with(func(in *alerts.SettingsInput) { in.QuietHours.Timezone = "Mars/Olympus" }),
		"the machine's":    with(func(in *alerts.SettingsInput) { in.QuietHours.Timezone = "Local" }),
		"no time at all":   with(func(in *alerts.SettingsInput) { in.QuietHours.Enabled, in.QuietHours.End = true, "23:00" }),
		"too often":        with(func(in *alerts.SettingsInput) { in.HeartbeatIntervalSec = 59 }),
		"too seldom":       with(func(in *alerts.SettingsInput) { in.HeartbeatIntervalSec = 3601 }),
		"nowhere to call":  with(func(in *alerts.SettingsInput) { in.HeartbeatEnabled = true }),
		"no address":       with(func(in *alerts.SettingsInput) { in.HeartbeatURL = "javascript:alert(1)" }),
		"a password in it": with(func(in *alerts.SettingsInput) { in.HeartbeatURL = "https://a:b@example.com" }),
	} {
		_, err := f.SaveSettings(t.Context(), domain.Client{}, f.actor(), input)

		var invalid *domain.InvalidError
		require.ErrorAs(t, err, &invalid, name)
	}
}

func TestHeartbeat(t *testing.T) {
	t.Parallel()

	var (
		pings atomic.Int32
		sick  atomic.Bool
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sick.Load() {
			w.WriteHeader(http.StatusTeapot)
		}

		if r.URL.Path == "/ping/hunter2" {
			pings.Add(1)
		}
	}))
	t.Cleanup(server.Close)

	f := newFixture(t)

	var alive atomic.Bool

	f.Attach(nil, alive.Load)

	_, err := f.TestHeartbeat(t.Context())
	require.Error(t, err, "there is no address yet")

	saved, err := f.SaveSettings(t.Context(), domain.Client{}, f.actor(), alerts.SettingsInput{
		Settings:     alerts.Settings{QuietHours: domain.DefaultQuietHours(), HeartbeatEnabled: true, HeartbeatIntervalSec: 60},
		HeartbeatURL: server.URL + "/ping/hunter2",
	})
	require.NoError(t, err)
	assert.True(t, saved.HasHeartbeatURL)

	raw, err := f.store.Setting(t.Context(), "alerts.settings")
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "hunter2")

	run := func() func() {
		ctx, stop := contextWithStop(t)
		ended := make(chan struct{})

		go func() {
			defer close(ended)

			f.Run(ctx)
		}()

		return func() {
			stop()
			<-ended
		}
	}
	lastError := func() string {
		settings, err := f.Settings(t.Context())
		require.NoError(t, err)

		return settings.LastPingError
	}

	stop := run()

	eventually(t, "it says why it is silent", func() bool { return strings.Contains(lastError(), "polled") })
	assert.Zero(t, pings.Load(), "nobody is told that all is well")
	stop()

	alive.Store(true)
	f.db.mu.Lock()
	f.db.err = errors.New("no database at db.internal")
	f.db.mu.Unlock()

	stop = run()

	eventually(t, "it says why it is silent", func() bool { return strings.Contains(lastError(), "database") })
	assert.NotContains(t, lastError(), "db.internal")
	assert.Zero(t, pings.Load())
	stop()

	f.db.mu.Lock()
	f.db.err = nil
	f.db.mu.Unlock()

	stop = run()

	eventually(t, "it is alive", func() bool { return pings.Load() == 1 && lastError() == "" })
	stop()

	settings, err := f.Settings(t.Context())
	require.NoError(t, err)
	assert.NotNil(t, settings.LastPingAt)

	sick.Store(true)

	failure, err := f.TestHeartbeat(t.Context())
	require.NoError(t, err)
	require.ErrorContains(t, failure, "418")

	server.Close()

	failure, err = f.TestHeartbeat(t.Context())
	require.NoError(t, err)
	require.Error(t, failure)
	assert.NotContains(t, failure.Error(), "hunter2")
	assert.NotContains(t, lastError(), "hunter2")

	entries, err := f.store.AuditPage(t.Context(), 0, 100)
	require.NoError(t, err)

	audit, err := json.Marshal(entries)
	require.NoError(t, err)
	assert.NotContains(t, string(audit), "hunter2")

	forgotten, err := f.SaveSettings(t.Context(), domain.Client{}, f.actor(), alerts.SettingsInput{
		Settings: alerts.Settings{QuietHours: domain.DefaultQuietHours(), HeartbeatIntervalSec: 60}, ForgetURL: true,
	})
	require.NoError(t, err)
	assert.False(t, forgotten.HasHeartbeatURL)
}

func TestAWebhookNobodyListensTo(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")

	require.ErrorIs(t, f.ReceiveWebhook(t.Context(), "pager", channel.ID, "x", nil), domain.ErrNotFound)
	require.ErrorIs(t, f.ReceiveWebhook(t.Context(), "made-up", channel.ID, "x", nil), domain.ErrNotFound)
}

func TestExportAndMerge(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")
	home := f.connector("Home")
	f.quiet(true)
	require.NoError(t, f.SetStarter(t.Context(), domain.Client{}, f.actor(), "bookmark_down", true))
	f.rule(domain.AlertRule{
		Name: "One", Type: domain.RuleStatus, SourceKind: domain.SourceConnector, Scope: domain.ScopeSingle, SourceID: home.ID,
		ChannelIDs: []uuid.UUID{channel.ID},
	})

	file, err := f.Export(t.Context())
	require.NoError(t, err)

	raw, err := json.Marshal(file)
	require.NoError(t, err)

	for _, secret := range []string{botToken, "v1:", "4711", "ada"} {
		assert.NotContains(t, string(raw), secret)
	}

	merge := func(into *fixture, connectors map[uuid.UUID]uuid.UUID) []string {
		var incomplete []string

		require.NoError(t, into.store.InTx(t.Context(), func(tx ports.Store) error {
			var err error
			incomplete, err = into.Merge(t.Context(), tx, file, connectors)

			return err
		}))

		return incomplete
	}

	// Into where it came from: nothing is lost or there twice.
	assert.Empty(t, merge(f, nil))

	channels, err := f.Channels(t.Context())
	require.NoError(t, err)
	require.Len(t, channels, 1)
	assert.NotNil(t, channels[0].Chat, "the chat stays linked")
	assert.Equal(t, []string{"bot_token"}, channels[0].SecretFields)

	rules, err := f.Rules(t.Context())
	require.NoError(t, err)
	assert.Len(t, rules, 2)

	// Into another installation, where the connector has another ID.
	other := newFixture(t)
	there := other.connector("Home")
	require.NoError(t, other.SetStarter(t.Context(), domain.Client{}, other.actor(), "bookmark_down", false))
	assert.Equal(t, []string{"Mine"}, merge(other, map[uuid.UUID]uuid.UUID{home.ID: there.ID}))

	rules, err = other.Rules(t.Context())
	require.NoError(t, err)
	require.Len(t, rules, 2)

	settings, err := other.Settings(t.Context())
	require.NoError(t, err)
	assert.True(t, settings.QuietHours.Enabled)

	for _, rule := range rules {
		if rule.Name == "One" {
			assert.Equal(t, there.ID, rule.SourceID)
			assert.Equal(t, []uuid.UUID{channel.ID}, rule.ChannelIDs)
		}
	}
}
