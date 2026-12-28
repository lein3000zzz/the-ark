package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

const (
	token  = "hunter2-token"
	answer = `{"system":{"host":"cellar.lan","load":[42.5,1],"ok":false},"jobs":{"open":"7"},"big":12345678901,"none":null,"said":""}`
)

type object = map[string]any

func encode(t *testing.T, value any) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(value)
	require.NoError(t, err)

	return raw
}

func fields(paths ...string) []object {
	all := make([]object, len(paths))
	for i, path := range paths {
		all[i] = object{"key": string(rune('a' + i)), "label": "Label " + path, "json_path": path, "unit": "%"}
	}

	return all
}

func TestManifest(t *testing.T) {
	t.Parallel()

	require.NoError(t, pluginsdk.Check(newPlugin()))
}

func TestPoll(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/moved":
			http.Redirect(w, r, "/", http.StatusFound)
		case r.URL.Path == "/text":
			_, _ = io.WriteString(w, "<html>"+token)
		case r.URL.Path == "/slow":
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
		case r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Key") != "k" || r.Header.Get("X-Site") != "home" || r.Host != "app.example.com":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = io.WriteString(w, answer)
		}
	}))
	t.Cleanup(server.Close)

	config := object{
		"url": server.URL, "headers": object{"X-Site": "home", "Host": "app.example.com"},
		"fields": fields("system.load[0]", "$.jobs.open", "system.ok", "system.host", "big", "system.load.1", "nothing", "none", "system", "said"),
	}
	secret := encode(t, object{"bearer_token": token, "header_name": "X-Key", "header_value": "k"})
	plugin := newPlugin()

	result, err := plugin.Poll(t.Context(), encode(t, config), secret)
	require.NoError(t, err)
	assert.Equal(t, pluginsdk.StatusDegraded, result.Status)
	assert.Equal(t, "nothing was found for g, h, i", result.Reason)
	assert.Equal(t, []pluginsdk.Sample{{Key: "a", Value: 42.5}, {Key: "b", Value: 7}, {Key: "e", Value: 12345678901}, {Key: "f", Value: 1}}, result.Samples)
	assert.NotContains(t, string(result.Payload), server.URL)
	assert.NotContains(t, string(result.Payload), token)

	signals := plugin.ExtractSignals(result.Payload, pluginsdk.Connector{})
	require.Len(t, signals, 5)
	assert.Equal(t, pluginsdk.Signal{Key: "value.c", Label: "Label system.ok", Unit: "%", Kind: pluginsdk.SignalState}, signals[2])

	// Strangers get the numbers and the states, and no text.
	latest := pluginsdk.Snapshot{Status: result.Status, Payload: result.Payload}
	view, err := plugin.SanitizeEmbed(embedKind, latest, nil, encode(t, config), pluginsdk.EmbedConfig{})
	require.NoError(t, err)

	shown := string(encode(t, view))
	assert.Contains(t, shown, "42.5")
	assert.NotContains(t, shown, "cellar")
	assert.NotContains(t, shown, server.URL)

	view, err = plugin.SanitizeEmbed(embedKind, latest, nil, encode(t, config), pluginsdk.EmbedConfig{Fields: object{"only": "b"}})
	require.NoError(t, err)
	assert.Len(t, view.Blocks[0].Stats, 1)

	badge, ok := plugin.RenderBadge(embedKind, latest, nil, pluginsdk.EmbedConfig{Fields: object{"only": "d"}})
	assert.True(t, ok)
	assert.Equal(t, "up", badge.Value, "a text is not for strangers")

	for path, says := range map[string]string{"/moved": "302", "/text": "did not answer with JSON", "/slow": "no answer within 1s"} {
		_, err = plugin.Poll(t.Context(), encode(t, object{"url": server.URL + path, "fields": fields("a"), "timeout_sec": 1}), secret)
		require.ErrorContains(t, err, says)
		assert.NotContains(t, err.Error(), token)
	}

	_, err = plugin.Poll(t.Context(), encode(t, config), encode(t, object{}))
	require.EqualError(t, err, "it answered 401 Unauthorized")
}

func TestConfig(t *testing.T) {
	t.Parallel()

	plugin := newPlugin()
	valid := object{"url": "https://api.example.com/v1", "fields": fields("a")}
	require.NoError(t, plugin.ValidateConfig(encode(t, valid)))

	for name, change := range map[string]object{
		"an unknown field":       {"token": "x"},
		"no address":             {"url": ""},
		"another scheme":         {"url": "file:///etc/passwd"},
		"credentials":            {"url": "https://a:b@example.com"},
		"another method":         {"method": "DELETE"},
		"too long":               {"timeout_sec": 60},
		"a credential":           {"headers": object{"Authorization": "x"}},
		"a header that is none":  {"headers": object{"X Y": "x"}},
		"a header on two lines":  {"headers": object{"X": "a\r\nb"}},
		"no values":              {"fields": []object{}},
		"the same key twice":     {"fields": []object{{"key": "a", "json_path": "a"}, {"key": "a", "json_path": "b"}}},
		"a key that is taken":    {"fields": []object{{"key": "latency_ms", "json_path": "a"}}},
		"no path":                {"fields": []object{{"key": "a"}}},
		"a path that ends early": {"fields": []object{{"key": "a", "json_path": "a[1"}}},
		"a path with a gap":      {"fields": []object{{"key": "a", "json_path": "a..b"}}},
	} {
		config := object{}
		for key, value := range valid {
			config[key] = value
		}

		for key, value := range change {
			config[key] = value
		}

		var invalid *pluginsdk.InvalidError
		require.ErrorAs(t, plugin.ValidateConfig(encode(t, config)), &invalid, name)
	}

	require.NoError(t, plugin.ValidateSecret(encode(t, object{})))
	require.Error(t, plugin.ValidateSecret(encode(t, object{"header_name": "X"})))
	require.Error(t, plugin.ValidateSecret(encode(t, object{"bearer_token": "a\nb"})))

	endpoint := func(config object) string { return plugin.Endpoint(encode(t, config)) }
	assert.Equal(t, endpoint(valid), endpoint(object{"url": "https://API.example.com/v2", "fields": fields("b")}))
	assert.NotEqual(t, endpoint(valid), endpoint(object{"url": "http://api.example.com/v1", "fields": fields("a")}))
	assert.NotEqual(t, endpoint(valid), endpoint(object{"url": "https://api.example.com/v1", "fields": fields("a"), "allow_insecure_tls": true}))
}
