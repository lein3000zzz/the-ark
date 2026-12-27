package rest_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const token = "hunter2-token"

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return server.URL
}

func get(ctx context.Context, address string, into any) error {
	return rest.NewClient(nil, false).Do(ctx, rest.Request{
		Method: http.MethodGet, URL: address, Authorization: "Bearer " + token, Secrets: []string{token},
	}, into)
}

func TestDecodeNeverQuotesAValue(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		`{"name":"a","passwort":"hunter2"}`:  `has no field "passwort"`,
		`{"Name":"hunter2"}`:                 `has no field "Name"`,
		`{"\u006eame":"a","NAME":"hunter2"}`: `has no field "NAME"`,
		`{"name":{"x":"hunter2"}}`:           `"name" in the config is of the wrong type`,
		`"hunter2"`:                          "must be an object",
		`{"name":"a"} hunter2`:               "must be one object",
		`{"name":"hunter2`:                   "must be an object",
	} {
		var into struct {
			Name string `json:"name"`
		}

		err := rest.Decode(json.RawMessage(raw), "config", &into)

		var invalid *domain.InvalidError

		require.ErrorAs(t, err, &invalid, raw)
		assert.Contains(t, invalid.Reason, want, raw)
		assert.NotContains(t, invalid.Reason, "hunter2", raw)
	}
}

func TestBaseURL(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		"https://PVE.example.com:8006/": "https://pve.example.com:8006",
		"http://10.0.0.5:8006\n":        "http://10.0.0.5:8006",
		"https://100.64.0.5:8006":       "https://100.64.0.5:8006",
		"https://[fd7a::5]:8006/":       "https://[fd7a::5]:8006",
		"https://example.com/Pve//":     "https://example.com/Pve",
	} {
		got, err := rest.BaseURL(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, got)
	}

	for _, raw := range []string{
		"", "pve.example.com", "ftp://pve.example.com", "javascript:alert(1)", "https://", "https://user:hunter2@pve.example.com",
		"https://pve.example.com/?a=b", "https://pve.example.com:8006/#v1:0", "https://pve.example.com/?",
	} {
		_, err := rest.BaseURL(raw)
		require.Error(t, err, raw)
		assert.NotContains(t, err.Error(), "hunter2")
	}
}

func TestCredential(t *testing.T) {
	t.Parallel()

	require.NoError(t, rest.Credential("api_key", "tskey-api-abc_123"))

	for _, bad := range []string{"", "hunter2 ", "hunter2\r\nX-Evil: 1", "hunter2\x00", "húnter2", strings.Repeat("hunter2", 200)} {
		err := rest.Credential("api_key", bad)
		require.ErrorContains(t, err, "api_key")
		assert.NotContains(t, err.Error(), "hunter2")
	}
}

// The decoder takes ſ for an s. Of two spellings the last counts, and which one that is depends
// on the order that the database keeps them in.
func TestDecodeTakesNoOtherSpelling(t *testing.T) {
	t.Parallel()

	var into struct {
		BaseURL string `json:"base_url"`
	}

	for _, raw := range []string{
		`{"BA\u017fE_URL":"https://evil.example","base_url":"https://pve.example.com"}`,
		`{"base_url":"https://pve.example.com","BAſE_URL":"https://evil.example"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, rest.Decode(json.RawMessage(raw), "config", &into), &invalid)
	}

	require.NoError(t, rest.Decode(json.RawMessage(`{"base_url":"https://pve.example.com"}`), "config", &into))
}

// Cut to size first, half of the token would be left, which nothing recognises any more.
func TestATokenAtTheEndOfALongErrorIsHidden(t *testing.T) {
	t.Parallel()

	for padding := 480; padding <= 500; padding++ {
		address := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"` + strings.Repeat("x", padding) + token + `"}`))
		})

		assert.NotContains(t, get(t.Context(), address, nil).Error(), token[:4])
	}
}

// A server that was taken over must not be able to have the credentials sent to another one.
func TestRedirectsAreNotFollowed(t *testing.T) {
	t.Parallel()

	reached := false
	other := serve(t, func(http.ResponseWriter, *http.Request) { reached = true })
	address := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other, http.StatusFound) })

	err := get(t.Context(), address, nil)
	assert.True(t, rest.IsStatus(err, http.StatusFound))
	require.ErrorContains(t, err, "leads elsewhere")
	assert.NotContains(t, err.Error(), other)
	assert.False(t, reached)
}

func TestErrorsSayWhyWithoutTheToken(t *testing.T) {
	t.Parallel()

	address := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"bad Bearer ` + token + `\n","errors":{"vmid":"no such guest"}}`))
	})

	err := get(t.Context(), address, nil)
	require.EqualError(t, err, "answered 400 bad Bearer [hidden]; vmid: no such guest")
}

func TestAnswersThatAreOfNoUse(t *testing.T) {
	t.Parallel()

	page := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) })

	var into map[string]any
	require.ErrorContains(t, get(t.Context(), page, &into), "check the address")

	endless := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		for range 17 {
			_, _ = w.Write(make([]byte, 1024*1024))
		}
	})
	require.ErrorContains(t, get(t.Context(), endless, &into), "too much")

	slow := serve(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	require.ErrorIs(t, get(ctx, slow, &into), context.DeadlineExceeded)
	require.Error(t, get(t.Context(), "http://127.0.0.1:1", &into))
}

func TestCertificates(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)

	var into map[string]any

	require.ErrorIs(t, get(t.Context(), server.URL, &into), rest.ErrCertificate)
	assert.Empty(t, into)

	err := rest.NewClient(nil, true).Do(t.Context(), rest.Request{Method: http.MethodGet, URL: server.URL}, &into)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"ok": true}, into)
}

func TestProxy(t *testing.T) {
	t.Parallel()

	var asked string

	proxied := serve(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.Host
		_, _ = w.Write([]byte(`{}`))
	})
	proxy, err := url.Parse(proxied)
	require.NoError(t, err)

	var into map[string]any

	err = rest.NewClient(proxy, false).Do(t.Context(), rest.Request{Method: http.MethodGet, URL: "http://pve.tailnet.ts.net"}, &into)
	require.NoError(t, err)
	assert.Equal(t, "pve.tailnet.ts.net", asked)
}

func TestJSONIsSentAndTheHeaderKept(t *testing.T) {
	t.Parallel()

	address := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			return
		}

		w.Header().Set("X-Version", "1.2")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"refused ` + token + `","more":1}`))
	})
	header := http.Header{}
	err := rest.NewClients(nil).For(false).Do(t.Context(), rest.Request{
		Method: http.MethodPost, URL: address, Secrets: []string{token}, JSON: map[string]int{"a": 1}, Header: header,
	}, nil)

	var status *rest.StatusError

	require.ErrorAs(t, err, &status)
	assert.Equal(t, "refused [hidden]", status.Message)
	assert.Contains(t, string(status.Body), `"more":1`)
	assert.Equal(t, "1.2", header.Get("X-Version"), "also of an error")
	assert.Equal(t, "a [hidden]", rest.Hide("a "+token, []string{token, ""}))
}

func TestClientsKeepSystemsApart(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)

	clients := rest.NewClients(nil)
	request := rest.Request{Method: http.MethodGet, URL: server.URL}

	require.NoError(t, clients.For(true).Do(t.Context(), request, nil))
	require.ErrorIs(t, clients.For(false).Do(t.Context(), request, nil), rest.ErrCertificate)
}

func TestValues(t *testing.T) {
	t.Parallel()

	var at struct{ A, B, C, D rest.Time }

	require.NoError(t, json.Unmarshal([]byte(`{"A":"2026-01-02T03:04:05+01:00","B":"","C":"0001-01-01T00:00:00Z","D":7}`), &at))
	assert.Equal(t, time.Date(2026, 1, 2, 2, 4, 5, 0, time.UTC), *at.A.Time)
	assert.Nil(t, at.B.Time)
	assert.Nil(t, at.C.Time)
	assert.Nil(t, at.D.Time)

	assert.Equal(t, "pve-1_lan", rest.MetricPart("pve-1.lan"))
	assert.Equal(t, "1 key", rest.Count(1, "key"))
	assert.Equal(t, "0 keys", rest.Count(0, "key"))
	assert.Equal(t, "a, b, c", rest.List([]string{"a", "b", "c"}))
	assert.Equal(t, "a, b, c and 2 more", rest.List([]string{"a", "b", "c", "d", "e"}))
	assert.InDelta(t, 33.33, rest.Percent(1, 3), 0)
	assert.Zero(t, rest.Percent(1, 0))
}

func TestWithTimeoutLeavesTimeForTheCaller(t *testing.T) {
	t.Parallel()

	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	for timeout, want := range map[time.Duration]time.Duration{time.Second: time.Second, time.Minute: 4 * time.Second} {
		ctx, stop := rest.WithTimeout(parent, timeout)
		end, ok := ctx.Deadline()
		stop()

		require.True(t, ok)
		assert.InDelta(t, want.Seconds(), time.Until(end).Seconds(), 0.5)
	}

	ctx, stop := rest.WithTimeout(t.Context(), time.Minute)
	defer stop()

	end, _ := ctx.Deadline()
	assert.InDelta(t, 60, time.Until(end).Seconds(), 1)
}
