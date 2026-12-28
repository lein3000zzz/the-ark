package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/alerts/telegram"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/alerts/webhook"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const (
	alertBotToken  = "12345:AAF-hunter2-hunter2-hunter2-hunter2"
	alertHookPath  = "/hooks/hunter2-hook"
	alertHookKey   = "signing-hunter2"
	alertHeartbeat = "/ping/hunter2-beat"
)

// outside is everyone that alerts are sent to: Telegram, a webhook and a watcher.
type outside struct {
	*httptest.Server

	mu    sync.Mutex
	calls []string
}

func newOutside(t *testing.T) *outside {
	t.Helper()

	o := &outside{}
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		o.mu.Lock()
		o.calls = append(o.calls, r.URL.Path+" "+string(body))
		o.mu.Unlock()

		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":12345,"is_bot":true,"first_name":"Ark","username":"ark_test_bot"}}`)
		case strings.HasPrefix(r.URL.Path, "/bot"):
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":7,"date":1,"chat":{"id":4711,"type":"private"}}}`)
		}
	}))
	t.Cleanup(o.Close)

	return o
}

func alertApp(t *testing.T, o *outside) (*app, *browser) {
	t.Helper()

	util := observability.NoopUtility()
	a := newAppWith(t, util, "https://ark.example.com", nil, memstore.NewDriver("proxmox"),
		telegram.New(telegram.Options{PublicURL: "https://ark.example.com", Log: logging.Noop(), APIURL: o.URL}), webhook.New(nil))
	b := a.tailnet()
	b.setUp(t)

	return a, b
}

func (b *browser) want(t *testing.T, status int, method, path string, body any) object {
	t.Helper()

	response := b.do(method, path, body)
	require.Equal(t, status, response.Code, "%s %s: %s", method, path, response.Body.String())

	if status == http.StatusNoContent {
		return nil
	}

	return decode(t, response)
}

// Whatever is asked for, none of what was entered as a credential comes back.
func TestAlertCredentialsStayHere(t *testing.T) {
	t.Parallel()

	o := newOutside(t)
	a, b := alertApp(t, o)

	bot := b.want(t, http.StatusCreated, http.MethodPost, "/alerts/channels", object{
		"kind": "telegram", "name": "Phone", "config": object{"chat_id": "666"}, "secret": object{"bot_token": alertBotToken},
	})
	assert.Equal(t, true, bot["linkable"])
	assert.NotContains(t, bot, "linked_to", "nobody can enter a chat")
	assert.Equal(t, []any{"bot_token"}, bot["secret_fields"])

	hook := b.want(t, http.StatusCreated, http.MethodPost, "/alerts/channels", object{
		"kind": "webhook", "name": "Hook", "secret": object{"url": o.URL + alertHookPath, "signing_secret": alertHookKey},
	})

	b.want(t, http.StatusOK, http.MethodPut, "/alerts/settings", object{
		"quiet_hours":       object{"enabled": true, "start": "23:00", "end": "08:00", "timezone": "Europe/Berlin"},
		"heartbeat_enabled": true, "heartbeat_interval_sec": 60, "heartbeat_url": o.URL + alertHeartbeat,
	})

	link := b.want(t, http.StatusOK, http.MethodPost, "/alerts/channels/"+bot["id"].(string)+"/telegram/link", nil)
	assert.Contains(t, link["url"], "https://t.me/ark_test_bot?start=")

	assert.Equal(t, true, b.want(t, http.StatusOK, http.MethodPost, "/alerts/channels/"+hook["id"].(string)+"/test", nil)["ok"])
	assert.Equal(t, true, b.want(t, http.StatusOK, http.MethodPost, "/alerts/heartbeat/test", nil)["ok"])

	// With an empty secret, the saved one stays.
	kept := b.want(t, http.StatusOK, http.MethodPut, "/alerts/channels/"+hook["id"].(string), object{
		"name": "Hook 2", "secret": object{"url": "", "signing_secret": ""},
	})
	assert.Equal(t, []any{"signing_secret", "url"}, kept["secret_fields"])

	// Nor does an answer that says what went wrong have any of them.
	o.Close()

	failed := b.want(t, http.StatusOK, http.MethodPost, "/alerts/channels/"+hook["id"].(string)+"/test", nil)
	assert.Equal(t, false, failed["ok"])
	assert.NotEmpty(t, failed["error"])
	assert.Equal(t, false, b.want(t, http.StatusOK, http.MethodPost, "/alerts/heartbeat/test", nil)["ok"])
	b.do(http.MethodPost, "/alerts/channels/"+bot["id"].(string)+"/test", nil)

	for _, path := range []string{
		"/alerts/channels", "/alerts/settings", "/alerts/rules", "/alerts/incidents", "/alerts/signals", "/alerts/mutes",
		"/alerts/starter-pack", "/settings/export", "/audit?limit=200", "/plugins",
	} {
		response := b.do(http.MethodGet, path, nil)
		require.Equal(t, http.StatusOK, response.Code, path)

		for _, secret := range []string{"hunter2", "v1:", "AAF-", "666"} {
			assert.NotContains(t, response.Body.String(), secret, path)
		}
	}

	exported := b.do(http.MethodGet, "/settings/export", nil).Body.String()
	assert.Contains(t, exported, "name: Hook 2")
	assert.Contains(t, exported, "timezone: Europe/Berlin")
	assert.NotContains(t, exported, "secret")

	// What the file has can be read again, and says what is missing.
	fresh, owner := alertApp(t, newOutside(t))
	report := owner.want(t, http.StatusOK, http.MethodPost, "/settings/import", object{"yaml": exported})
	assert.Contains(t, report["applied"], "alerts")
	assert.ElementsMatch(t, []any{"Phone", "Hook 2"}, report["incomplete_channels"])

	settings, err := fresh.alerts.Settings(t.Context())
	require.NoError(t, err)
	assert.False(t, settings.HeartbeatEnabled, "there is nothing to call here")

	saved, err := a.store.Setting(t.Context(), "alerts.settings")
	require.NoError(t, err)
	assert.NotContains(t, string(saved), "hunter2")
}

func TestAFileWithACredentialIsRefused(t *testing.T) {
	t.Parallel()

	_, b := alertApp(t, newOutside(t))

	for name, file := range map[string]string{
		"a bot token":        "alerts:\n  channels:\n    - {kind: telegram, name: x, bot_token: y}\n",
		"in the config":      "alerts:\n  channels:\n    - {kind: telegram, name: x, config: {token: y}}\n",
		"a heartbeat url":    "alerts:\n  heartbeat: {enabled: true, url: 'https://example.com'}\n",
		"a kind of its own":  "alerts:\n  channels:\n    - {kind: pigeon, name: x}\n",
		"a rule for nothing": "alerts:\n  rules:\n    - {name: x, type: status, severity: warning, source_kind: bookmark, scope: single, source_id: 8a8b8c8d-0000-4000-8000-000000000000}\n",
	} {
		response := b.do(http.MethodPost, "/settings/import", object{"yaml": "version: 1\n" + file})
		assert.Equal(t, http.StatusUnprocessableEntity, response.Code, name)
	}
}

// A file changes what it has in it, and nothing else.
func TestAFileWithHalfTheSettings(t *testing.T) {
	t.Parallel()

	_, b := alertApp(t, newOutside(t))
	saved := object{
		"quiet_hours":       object{"enabled": true, "start": "22:00", "end": "07:00", "timezone": "Europe/Berlin"},
		"heartbeat_enabled": true, "heartbeat_interval_sec": 60, "heartbeat_url": "https://example.com/x",
	}
	b.want(t, http.StatusOK, http.MethodPut, "/alerts/settings", saved)

	b.want(t, http.StatusOK, http.MethodPost, "/settings/import", object{
		"yaml": "version: 1\nalerts:\n  quiet_hours: {enabled: true, start: '21:00', end: '07:00', timezone: Europe/Berlin}\n",
	})

	settings := b.want(t, http.StatusOK, http.MethodGet, "/alerts/settings", nil)
	assert.Equal(t, true, settings["heartbeat_enabled"])
	assert.InDelta(t, 60, settings["heartbeat_interval_sec"], 0)
	assert.Equal(t, "21:00", settings["quiet_hours"].(object)["start"])

	b.want(t, http.StatusOK, http.MethodPost, "/settings/import", object{"yaml": "version: 1\nalerts:\n  heartbeat: {enabled: false}\n"})

	settings = b.want(t, http.StatusOK, http.MethodGet, "/alerts/settings", nil)
	assert.Equal(t, false, settings["heartbeat_enabled"])
	assert.Equal(t, true, settings["quiet_hours"].(object)["enabled"])
}

func TestHeartbeatErrorsDoNotSayWhere(t *testing.T) {
	t.Parallel()

	_, b := alertApp(t, newOutside(t))

	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_, _ = io.WriteString(connection, "NO "+r.URL.Path+"\r\n\r\n")
			_ = connection.Close()
		}
	}))
	t.Cleanup(odd.Close)

	for _, address := range []string{"https://hunter2-host.invalid/x", odd.URL + "/ping/hunter2"} {
		b.want(t, http.StatusOK, http.MethodPut, "/alerts/settings", object{
			"quiet_hours":       object{"enabled": false, "start": "22:00", "end": "07:00", "timezone": "UTC"},
			"heartbeat_enabled": false, "heartbeat_url": address,
		})

		report := b.want(t, http.StatusOK, http.MethodPost, "/alerts/heartbeat/test", nil)
		assert.Equal(t, false, report["ok"])
		assert.NotEmpty(t, report["error"])
		assert.NotContains(t, report["error"], "hunter2")
		assert.NotContains(t, b.do(http.MethodGet, "/alerts/settings", nil).Body.String(), "hunter2")
	}
}

func TestTheTelegramWebhook(t *testing.T) {
	t.Parallel()

	o := newOutside(t)
	a, b := alertApp(t, o)

	bot := b.want(t, http.StatusCreated, http.MethodPost, "/alerts/channels", object{
		"kind": "telegram", "name": "Phone", "config": object{"mode": "webhook"}, "secret": object{"bot_token": alertBotToken},
	})

	call := func(id, token string) int {
		return a.public().do(http.MethodPost, "/webhooks/telegram/"+id, object{"update_id": 1}, func(r *http.Request) {
			if token != "" {
				r.Header.Set("X-Telegram-Bot-Api-Secret-Token", token)
			}
		}).Code
	}

	for _, id := range []string{bot["id"].(string), "8a8b8c8d-0000-4000-8000-000000000000"} {
		for _, token := range []string{"", "made up", alertBotToken} {
			assert.Equal(t, http.StatusNotFound, call(id, token), token)
		}
	}

	response := a.public().do(http.MethodPost, "/webhooks/telegram/"+bot["id"].(string), strings.Repeat("x", 300*1024))
	assert.Equal(t, http.StatusRequestEntityTooLarge, response.Code)
}

// secretToken is what Telegram was told to call with.
func (o *outside) secretToken() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	for _, call := range o.calls {
		if found := regexp.MustCompile(`name="secret_token"\s+([0-9a-f]{64})`).FindStringSubmatch(call); found != nil {
			return found[1]
		}
	}

	return ""
}

func TestLinkAChatThroughTheWebhook(t *testing.T) {
	t.Parallel()

	o := newOutside(t)
	a, b := alertApp(t, o)
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})

	go func() {
		defer close(ended)

		a.alerts.Run(ctx)
	}()

	t.Cleanup(func() {
		stop()
		<-ended
	})

	bot := b.want(t, http.StatusCreated, http.MethodPost, "/alerts/channels", object{
		"kind": "telegram", "name": "Phone", "config": object{"mode": "webhook"}, "secret": object{"bot_token": alertBotToken},
	})
	id := bot["id"].(string)

	require.Eventually(t, func() bool { return o.secretToken() != "" }, 10*time.Second, time.Millisecond)

	link := b.want(t, http.StatusOK, http.MethodPost, "/alerts/channels/"+id+"/telegram/link", nil)
	_, code, _ := strings.Cut(link["url"].(string), "?start=")

	say := func(token string) int {
		return a.public().do(http.MethodPost, "/webhooks/telegram/"+id, object{"update_id": 1, "message": object{
			"message_id": 1, "date": 1, "text": "/start " + code,
			"from": object{"id": 4711, "is_bot": false, "first_name": "Ada", "username": "ada"},
			"chat": object{"id": 4711, "type": "private", "username": "ada"},
		}}, func(r *http.Request) { r.Header.Set("X-Telegram-Bot-Api-Secret-Token", token) }).Code
	}
	linked := func() any {
		return b.want(t, http.StatusOK, http.MethodGet, "/alerts/channels", nil)["channels"].([]any)[0].(object)["linked_to"]
	}

	assert.Equal(t, http.StatusNotFound, say(strings.Repeat("0", 64)))
	assert.Nil(t, linked())
	assert.Equal(t, http.StatusNoContent, say(o.secretToken()))
	require.Eventually(t, func() bool { return linked() == "ada" || linked() == "@ada" }, 10*time.Second, time.Millisecond)

	assert.Nil(t, b.want(t, http.StatusOK, http.MethodPost, "/alerts/channels/"+id+"/telegram/unlink", nil)["linked_to"])
}

func TestAlertRulesOverTheAPI(t *testing.T) {
	t.Parallel()

	_, b := alertApp(t, newOutside(t))

	bookmark := b.want(t, http.StatusCreated, http.MethodPost, "/bookmarks", object{"title": "Films", "url": "https://films.example.com"})
	rule := object{
		"name": "Slow", "severity": "warning", "rule_type": "threshold", "target_scope": "single", "source_kind": "bookmark",
		"source_id": bookmark["id"], "signal_key": "latency_ms", "config": object{"op": "gt", "fire_value": 500, "clear_value": 400},
	}

	preview := b.want(t, http.StatusOK, http.MethodPost, "/alerts/rules/preview", rule)
	assert.InDelta(t, 0, preview["fire_count"], 0)
	assert.Equal(t, []any{}, preview["sample_events"])

	saved := b.want(t, http.StatusCreated, http.MethodPost, "/alerts/rules", rule)
	assert.Equal(t, bookmark["id"], saved["source_id"])
	assert.Equal(t, object{"op": "gt", "fire_value": 500.0, "clear_value": 400.0}, saved["config"])
	assert.Equal(t, []any{}, saved["channel_ids"])

	path := "/alerts/rules/" + saved["id"].(string)
	assert.Equal(t, false, b.want(t, http.StatusOK, http.MethodPost, path+"/test", nil)["would_fire"])

	b.want(t, http.StatusUnprocessableEntity, http.MethodPost, path+"/mute", object{})
	b.want(t, http.StatusUnprocessableEntity, http.MethodPost, path+"/mute", object{"minutes": 60, "until_recovered": true})
	assert.NotNil(t, b.want(t, http.StatusOK, http.MethodPost, path+"/mute", object{"minutes": 60})["muted_until"])
	assert.Nil(t, b.want(t, http.StatusOK, http.MethodDelete, path+"/mute", nil)["muted_until"])
	b.want(t, http.StatusNotFound, http.MethodPost, path+"/mute", object{"minutes": 60, "incident_id": bookmark["id"]})

	rule["signal_key"] = ""
	refused := b.want(t, http.StatusUnprocessableEntity, http.MethodPut, path, rule)
	assert.Contains(t, refused["detail"], "signal")

	mute := b.want(t, http.StatusCreated, http.MethodPost, "/alerts/mutes", object{"scope": "global", "minutes": 60})
	assert.Len(t, b.want(t, http.StatusOK, http.MethodGet, "/alerts/mutes", nil)["mutes"], 1)
	b.want(t, http.StatusNoContent, http.MethodDelete, "/alerts/mutes/"+mute["id"].(string), nil)
	b.want(t, http.StatusNotFound, http.MethodDelete, "/alerts/mutes/"+mute["id"].(string), nil)

	pack := b.want(t, http.StatusOK, http.MethodPost, "/alerts/starter-pack", object{"key": "bookmark_down", "enabled": true})
	require.Len(t, pack["rules"], 8)
	assert.Equal(t, true, pack["rules"].([]any)[0].(object)["enabled"])
	assert.NotNil(t, pack["rules"].([]any)[0].(object)["rule_id"])
	assert.Nil(t, pack["rules"].([]any)[1].(object)["rule_id"])

	b.want(t, http.StatusNoContent, http.MethodDelete, path, nil)
	assert.Len(t, b.want(t, http.StatusOK, http.MethodGet, "/alerts/rules", nil)["rules"], 1)

	signals := b.want(t, http.StatusOK, http.MethodGet, "/alerts/signals", nil)
	assert.Len(t, signals["ark_events"], len(domain.ArkEventKinds()))
	assert.Equal(t, []any{}, signals["sources"], "what is not checked cannot be watched")

	incidents := b.want(t, http.StatusOK, http.MethodGet, "/alerts/incidents?status=firing", nil)
	assert.Equal(t, object{"incidents": []any{}, "firing_count": 0.0}, incidents)
}

// The pages hear that something is new, and strangers nothing at all.
func TestAlertEventsSayNothing(t *testing.T) {
	t.Parallel()

	a, b := alertApp(t, newOutside(t))
	events := a.hub.Subscribe(t.Context())

	b.want(t, http.StatusOK, http.MethodPost, "/alerts/starter-pack", object{"key": "bookmark_down", "enabled": true})

	event := <-events
	assert.Equal(t, domain.EventAlertChanged, event.Kind)

	raw, err := json.Marshal(event.Change)
	require.NoError(t, err)
	assert.Equal(t, "null", string(raw))
	assert.Empty(t, fmt.Sprint(event.Reason))
}
