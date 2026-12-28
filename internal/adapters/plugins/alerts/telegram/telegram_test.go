package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestManifest(t *testing.T) {
	t.Parallel()

	manifest, err := New(Options{}).Manifest().Normalize()
	require.NoError(t, err)

	assert.Equal(t, "telegram", manifest.ID)
	assert.Equal(t, domain.PluginAlertChannel, manifest.Category)
	assert.Equal(t, []domain.PluginCapability{domain.CapabilityAlertSend}, manifest.Capabilities)
	assert.Nil(t, manifest.NavItem)
	require.Len(t, manifest.SecretSchema, 1)
	assert.True(t, manifest.SecretSchema[0].Secret)
}

func TestSettings(t *testing.T) {
	t.Parallel()

	public, private := New(Options{PublicURL: "https://ark.example.com"}), New(Options{PublicURL: "http://192.0.2.7:8080"})

	for _, good := range []string{`{}`, `{"mode":"polling"}`, `{"mode":"webhook"}`, `{"chat_id":"4711","chat_username":"ada","bot_username":"ark_bot"}`} {
		require.NoError(t, public.ValidateConfig(json.RawMessage(good)), good)
	}

	for _, bad := range []string{
		`[]`, `{"mode":"push"}`, `{"Mode":"polling"}`, `{"bot_token":"hunter2"}`, `{"chat_id":4711}`, `{"chat_id":"-100123"}`, `{"chat_id":"@ada"}`,
		`{"bot_username":"a/b?c"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, public.ValidateConfig(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}

	require.NoError(t, private.ValidateConfig(json.RawMessage(`{"mode":"polling"}`)))
	require.ErrorContains(t, private.ValidateConfig(json.RawMessage(`{"mode":"webhook"}`)), "https://")

	require.NoError(t, public.ValidateSecret(secretOf(tokenOne)))

	for _, bad := range []string{
		`{}`, `{"bot_token":""}`, `{"bot_token":"1001:hunter2"}`, `{"bot_token":"` + keyOne + `"}`, `{"bot_token":"` + tokenOne + ` "}`,
		`{"bot_token":"` + tokenOne + `/x"}`, `{"bot_token":"` + tokenOne + `","hunter":"hunter2"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, public.ValidateSecret(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}
}

func TestLinkingFillsInTheConfig(t *testing.T) {
	t.Parallel()

	channel := New(Options{})

	_, linked := channel.LinkedTo(json.RawMessage(`{"mode":"polling"}`))
	assert.False(t, linked)

	raw, err := channel.Linked(json.RawMessage(`{"mode":"polling","bot_username":"ark_bot"}`), domain.AlertChat{ID: "4711", Name: "ada"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"mode":"polling","chat_id":"4711","chat_username":"ada","bot_username":"ark_bot"}`, string(raw))

	chat, linked := channel.LinkedTo(raw)
	assert.True(t, linked)
	assert.Equal(t, domain.AlertChat{ID: "4711", Name: "ada"}, chat)

	raw, err = channel.Unlinked(raw)
	require.NoError(t, err)
	assert.JSONEq(t, `{"mode":"polling"}`, string(raw))

	_, err = channel.Linked(raw, domain.AlertChat{ID: "-100", Name: "a group"})
	require.Error(t, err)

	assert.Equal(t, []string{"chat_id", "chat_username", "bot_username"}, channel.LinkFields())
}

func TestInviteAsksForTheNameOnce(t *testing.T) {
	t.Parallel()

	s := newSetup(t)

	link, config, err := s.Invite(t.Context(), configOf(modePolling, 0), secretOf(tokenOne), "good-code")
	require.NoError(t, err)
	assert.Equal(t, "https://t.me/ark_test_bot?start=good-code", link)
	assert.JSONEq(t, `{"mode":"polling","bot_username":"ark_test_bot"}`, string(config))

	_, _, err = s.Invite(t.Context(), config, secretOf(tokenOne), "good-code")
	require.NoError(t, err)
	assert.Len(t, s.api.made("getMe"), 1)

	_, _, err = s.Invite(t.Context(), config, secretOf(tokenOne), "bad&code")
	require.Error(t, err)
}

func TestTheTest(t *testing.T) {
	t.Parallel()

	s := newSetup(t)

	result, err := s.Test(t.Context(), configOf(modePolling, 0), secretOf(tokenOne))
	require.NoError(t, err)
	assert.Contains(t, result.Message, "yet to be linked")
	assert.NotNil(t, result.LatencyMS)
	assert.Empty(t, s.api.texts())

	result, err = s.Test(t.Context(), configOf(modePolling, ada), secretOf(tokenOne))
	require.NoError(t, err)
	assert.Equal(t, "@ark_test_bot sent a test message to ada", result.Message)
	assert.Len(t, s.api.texts(), 1)

	s.api.refuse("getMe", refusal(http.StatusUnauthorized, "Unauthorized"))

	_, err = s.Test(t.Context(), configOf(modePolling, ada), secretOf(tokenOne))
	require.ErrorIs(t, err, errToken)
}

// fired is an item about something that has gone on for two minutes.
func fired(title string) domain.AlertItem {
	return domain.AlertItem{
		IncidentID: uuid.New(), Event: domain.AlertFire, Severity: domain.SeverityCritical,
		Title: title, Place: "Proxmox · home cluster", StartedAt: now.Add(-2 * time.Minute),
	}
}

func ended(title string, refs domain.AlertRefs) domain.AlertItem {
	item, end := fired(title), now
	item.Event, item.StartedAt, item.ResolvedAt, item.Refs = domain.AlertResolve, now.Add(-14*time.Minute), &end, refs

	return item
}

func messageOf(event domain.AlertEvent, items ...domain.AlertItem) domain.AlertMessage {
	return domain.AlertMessage{Event: event, Severity: domain.SeverityCritical, Items: items, URL: "https://ark.example.com/alerts", At: now}
}

func TestFormat(t *testing.T) {
	t.Parallel()

	withDetail := fired("pve-2 is offline")
	withDetail.Detail, withDetail.Severity = "no answer\nfor <a> & b", domain.SeverityWarning

	event := domain.AlertItem{Event: domain.AlertFire, Severity: domain.SeverityWarning, Title: "New sign-in", Instant: true, StartedAt: now.Add(-time.Hour)}
	grave := event
	grave.Severity = domain.SeverityCritical

	elsewhere := fired("web is down")
	elsewhere.Place = "Bookmark"

	past := ended("nas is offline", nil)
	past.Event = domain.AlertFire

	for name, test := range map[string]struct {
		message domain.AlertMessage
		want    string
	}{
		"one that fires": {
			messageOf(domain.AlertFire, fired("pve-2 is offline")),
			"🔴 <b>pve-2 is offline</b>\nProxmox · home cluster · for 2 min",
		},
		"a warning with a detail": {
			messageOf(domain.AlertFire, withDetail),
			"🟠 <b>pve-2 is offline</b>\nProxmox · home cluster · for 2 min\nno answer for &lt;a&gt; &amp; b",
		},
		"a title with markup in it": {
			messageOf(domain.AlertFire, fired("<b>x</b>\n\"y\" is offline")),
			"🔴 <b>&lt;b&gt;x&lt;/b&gt; &#34;y&#34; is offline</b>\nProxmox · home cluster · for 2 min",
		},
		"one that goes on": {
			messageOf(domain.AlertRenotify, fired("pve-2 is offline")),
			"🔴 <b>pve-2 is offline</b>, still\nProxmox · home cluster · for 2 min",
		},
		"one that is over": {
			messageOf(domain.AlertResolve, ended("pve-2 is back", nil)),
			"🟢 <b>pve-2 is back</b>, after 14 min",
		},
		"something that happened":     {messageOf(domain.AlertFire, event), "🔔 <b>New sign-in</b>"},
		"something bad that happened": {messageOf(domain.AlertFire, grave), "🔴 <b>New sign-in</b>"},
		"several in one place": {
			messageOf(domain.AlertFire, fired("vm-1 is stopped"), fired("vm-2 is stopped")),
			"🔴 <b>2 alerts</b>\nProxmox · home cluster\n\n🔴 vm-1 is stopped · for 2 min\n🔴 vm-2 is stopped · for 2 min",
		},
		"several in different places": {
			messageOf(domain.AlertRenotify, fired("vm-1 is stopped"), elsewhere),
			"🔴 <b>2 alerts</b>, still\n\n🔴 vm-1 is stopped · Proxmox · home cluster · for 2 min\n🔴 web is down · Bookmark · for 2 min",
		},
		"several that are over": {
			messageOf(domain.AlertResolve, ended("a is back", nil), ended("b is back", nil)),
			"🟢 <b>2 alerts are over</b>\nProxmox · home cluster\n\n🟢 a is back, after 14 min\n🟢 b is back, after 14 min",
		},
		"what was held back": {
			messageOf(domain.AlertDigest, elsewhere, past, ended("pve-2 is back", nil)),
			"🌙 <b>While it was quiet</b>\n\n🔴 web is down · Bookmark · for 2 min\n" +
				"🟢 nas is offline · Proxmox · home cluster · over after 14 min\n🟢 pve-2 is back, after 14 min · Proxmox · home cluster",
		},
		"a test": {
			domain.AlertMessage{Event: domain.AlertTest, Title: "A <test>", Text: "one\n\ntwo & three"},
			"🔔 <b>A &lt;test&gt;</b>\none\ntwo &amp; three",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, format(test.message, now))
		})
	}
}

func TestLongMessagesEndBetweenLines(t *testing.T) {
	t.Parallel()

	items := make([]domain.AlertItem, 0, 60)
	for range cap(items) {
		items = append(items, fired(strings.Repeat("<&🔥", 200)))
	}

	text := format(messageOf(domain.AlertFire, items...), now)
	lines := strings.Split(text, "\n")

	assert.Less(t, utf8.RuneCountInString(text), 4000)
	assert.Regexp(t, `^and \d+ more$`, lines[len(lines)-1])

	for _, line := range lines[3 : len(lines)-1] {
		assert.True(t, strings.HasSuffix(line, "for 2 min"), line)
	}

	many := make([]domain.AlertItem, 0, 40)
	for i := range cap(many) {
		many = append(many, fired(fmt.Sprintf("vm-%d is stopped", i)))
	}

	assert.True(t, strings.HasSuffix(format(messageOf(domain.AlertFire, many...), now), "and 15 more"))
}

func TestLasting(t *testing.T) {
	t.Parallel()

	for length, want := range map[time.Duration]string{
		-time.Minute: "", 0: "", 40 * time.Second: "40 s", 119 * time.Second: "1 min", time.Hour: "1 h", 65 * time.Minute: "1 h 5 min",
		24 * time.Hour: "1 d", 51 * time.Hour: "2 d 3 h",
	} {
		assert.Equal(t, want, lasting(length))
	}
}

func TestSend(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	item := fired("pve-2 is offline")

	refs, err := s.Send(t.Context(), configOf(modePolling, ada), secretOf(tokenOne), messageOf(domain.AlertFire, item))
	require.NoError(t, err)
	assert.Equal(t, domain.AlertRefs{"chat_id": "4711", "message_id": "101"}, refs)

	sent := s.api.made("sendMessage")[0].form
	assert.Equal(t, "4711", sent.Get("chat_id"))
	assert.Equal(t, "HTML", sent.Get("parse_mode"))
	assert.JSONEq(t, `{"is_disabled":true}`, sent.Get("link_preview_options"))
	assert.Empty(t, sent.Get("reply_parameters"))
	assert.JSONEq(t, fmt.Sprintf(`{"inline_keyboard":[
		[{"text":"Mute 1h","callback_data":"mute:1h:%[1]s"},{"text":"Until recovered","callback_data":"mute:rec:%[1]s"}],
		[{"text":"Open","url":"https://ark.example.com/alerts"}]]}`, item.IncidentID), sent.Get("reply_markup"))

	refs, err = s.Send(t.Context(), configOf(modePolling, ada), secretOf(tokenOne), messageOf(domain.AlertResolve, ended("pve-2 is back", refs)))
	require.NoError(t, err)
	assert.Empty(t, refs)

	sent = s.api.made("sendMessage")[1].form
	assert.JSONEq(t, `{"message_id":101,"allow_sending_without_reply":true}`, sent.Get("reply_parameters"))
	assert.Empty(t, sent.Get("reply_markup"))
}

func TestSendNeedsAChat(t *testing.T) {
	t.Parallel()

	s := newSetup(t)

	_, err := s.Send(t.Context(), configOf(modePolling, 0), secretOf(tokenOne), messageOf(domain.AlertFire, fired("x")))

	var invalid *domain.InvalidError

	require.ErrorAs(t, err, &invalid)
	assert.Contains(t, invalid.Reason, "link a chat first")
}

func TestAnswersOnlyTheFirstMessageOfThisChat(t *testing.T) {
	t.Parallel()

	here := domain.AlertRefs{"chat_id": "4711", "message_id": "7"}

	for name, test := range map[string]struct {
		refs []domain.AlertRefs
		want int
	}{
		"nothing known":     {[]domain.AlertRefs{nil}, 0},
		"this chat":         {[]domain.AlertRefs{here}, 7},
		"another chat":      {[]domain.AlertRefs{{"chat_id": "1", "message_id": "7"}}, 0},
		"no number":         {[]domain.AlertRefs{{"chat_id": "4711", "message_id": "x"}}, 0},
		"the same message":  {[]domain.AlertRefs{here, here}, 7},
		"several messages":  {[]domain.AlertRefs{here, {"chat_id": "4711", "message_id": "8"}}, 0},
		"one of them is no": {[]domain.AlertRefs{here, nil}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			items := make([]domain.AlertItem, 0, len(test.refs))
			for _, refs := range test.refs {
				items = append(items, ended("x is back", refs))
			}

			assert.Equal(t, test.want, firstMessage(items, "4711"))
		})
	}
}

func TestButtons(t *testing.T) {
	t.Parallel()

	fire := messageOf(domain.AlertFire, fired("x"))
	require.Len(t, buttons(fire), 2)

	for _, address := range []string{"", "http://192.0.2.7:8080/alerts", "https://", "javascript:alert(1)"} {
		fire.URL = address
		assert.Len(t, buttons(fire), 1, address)
	}

	digest := buttons(messageOf(domain.AlertDigest, fired("x")))
	require.Len(t, digest, 1)
	assert.Equal(t, "Open", digest[0][0].Text)

	instant := fired("New sign-in")
	instant.Instant = true
	assert.Len(t, buttons(messageOf(domain.AlertFire, instant)), 1)

	for _, row := range buttons(messageOf(domain.AlertRenotify, instant, fired("x"))) {
		for _, key := range row {
			assert.LessOrEqual(t, len(key.CallbackData), 64)
		}
	}

	assert.Empty(t, buttons(messageOf(domain.AlertResolve, ended("x is back", nil))))
}

func TestWaitsWhenItWasTooMuch(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	send := func(ctx context.Context) error {
		_, err := s.Send(ctx, configOf(modePolling, ada), secretOf(tokenOne), messageOf(domain.AlertFire, fired("x")))

		return err
	}

	s.api.refuse("sendMessage", tooMany(3), tooMany(5))
	require.NoError(t, send(t.Context()))
	assert.Equal(t, []time.Duration{3 * time.Second, 5 * time.Second}, s.clock.sleeps())

	var limited *domain.RateLimitError

	// Three times in a row is enough.
	s.api.refuse("sendMessage", tooMany(2), tooMany(2), tooMany(2))
	require.ErrorAs(t, send(t.Context()), &limited)
	assert.Equal(t, 2*time.Second, limited.RetryAfter)
	assert.Len(t, s.api.made("sendMessage"), 6)

	require.NoError(t, send(t.Context()))
	s.api.refuse("sendMessage", tooMany(600))
	require.ErrorAs(t, send(t.Context()), &limited)
	assert.Equal(t, 10*time.Minute, limited.RetryAfter)
	assert.Len(t, s.api.made("sendMessage"), 8)

	// It is not asked again before that.
	require.ErrorAs(t, send(t.Context()), &limited)
	assert.Len(t, s.api.made("sendMessage"), 8)
}

func TestDoesNotWaitLongerThanTheCaller(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	s.api.refuse("sendMessage", tooMany(20))

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var limited *domain.RateLimitError

	_, err := s.Send(ctx, configOf(modePolling, ada), secretOf(tokenOne), messageOf(domain.AlertFire, fired("x")))
	require.ErrorAs(t, err, &limited)
	assert.Equal(t, 20*time.Second, limited.RetryAfter)
	assert.Empty(t, s.clock.sleeps())
}

func TestLimiter(t *testing.T) {
	t.Parallel()

	time0 := &clock{at: now}
	limiter := newLimiter(Options{now: time0.now, sleep: time0.sleep}, time.Second, 100*time.Millisecond)

	for _, chat := range []string{"a", "b", "a"} {
		require.NoError(t, limiter.wait(t.Context(), chat, time.Second))
	}

	assert.Equal(t, []time.Duration{100 * time.Millisecond, 900 * time.Millisecond}, time0.sleeps())

	assert.False(t, limiter.allow("a"))
	require.NoError(t, time0.sleep(t.Context(), time.Second))
	assert.True(t, limiter.allow("a"))
	assert.False(t, limiter.allow("a"))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, limiter.wait(ctx, "c", time.Second), context.Canceled)

	for i := range 2 * keptTurns {
		limiter.hold(fmt.Sprint(i), 0)
	}

	require.NoError(t, limiter.wait(t.Context(), "d", time.Second))
	assert.LessOrEqual(t, len(limiter.chats), 2)
}

func TestRefusals(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		answer  string
		says    string
		gone    bool
		invalid bool
	}{
		"blocked":            {answer: refusal(403, "Forbidden: bot was blocked by the user"), says: "blocked by the user", gone: true},
		"no such chat":       {answer: refusal(400, "Bad Request: chat not found"), says: "chat not found", gone: true},
		"a bad message":      {answer: refusal(400, "Bad Request: can't parse "+tokenOne), says: "can't parse [hidden]", invalid: true},
		"too large":          {answer: refusal(413, "Request Entity Too Large "+keyOne), says: "Too Large [hidden]", invalid: true},
		"a bad token":        {answer: refusal(401, "Unauthorized"), says: "does not accept the token"},
		"no such bot":        {answer: refusal(404, "Not Found"), says: "check the token", invalid: true},
		"somebody else":      {answer: refusal(409, "Conflict: terminated by other getUpdates request"), says: "another program"},
		"trouble over there": {answer: refusal(502, "Bad Gateway "+tokenOne), says: "502 Bad Gateway [hidden]"},
		"not JSON":           {answer: "<html>" + tokenOne + "</html>", says: "not answer with what was expected"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newSetup(t)
			s.api.refuse("sendMessage", test.answer)

			_, err := s.Send(t.Context(), configOf(modePolling, ada), secretOf(tokenOne), messageOf(domain.AlertFire, fired("x")))
			require.ErrorContains(t, err, test.says)
			assert.NotContains(t, err.Error(), "hunter2")
			assert.Equal(t, test.gone, errors.Is(err, domain.ErrChatGone))

			var invalid *domain.InvalidError

			assert.Equal(t, test.invalid, errors.As(err, &invalid))
		})
	}
}

func TestTokenStaysOutOfErrorsOfTheNetwork(t *testing.T) {
	t.Parallel()

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	leads := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example.com/", http.StatusFound)
	}))
	t.Cleanup(leads.Close)

	stuck := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// That the other side has gone is noticed only once all was read.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(stuck.Close)

	for _, address := range []string{gone.URL, leads.URL, stuck.URL, "http://a\x7fb", "nonsense://x"} {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)

		_, err := New(Options{APIURL: address}).Send(ctx, configOf(modePolling, ada), secretOf(tokenOne), messageOf(domain.AlertFire, fired("x")))
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "hunter2")

		for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
			assert.NotContains(t, cause.Error(), "hunter2")
		}

		cancel()
	}
}

// Telegram refuses a message with a button that leads to what it does not take for a host.
func TestTheOpenButtonNeverCostsAnAlert(t *testing.T) {
	t.Parallel()

	for address, want := range map[string]bool{
		"https://ark.example.com/alerts": true, "https://192.0.2.7/alerts": true, "https://[2001:db8::1]:8443/alerts": true,
		"https://ark/alerts": false, "https://localhost:8443/alerts": false, "http://ark.example.com/alerts": false, "": false,
	} {
		assert.Equal(t, want, opens(address), address)
	}

	s := newSetup(t)
	s.api.refuse("sendMessage", `{"ok":false,"error_code":400,"description":"Bad Request: inline keyboard button URL is invalid: Wrong HTTP URL"}`)

	_, err := s.Send(t.Context(), configOf(modePolling, ada), secretOf(tokenOne), messageOf(domain.AlertFire, fired("pve-2 is offline")))
	require.NoError(t, err)

	sent := s.api.made("sendMessage")
	require.Len(t, sent, 2)
	assert.NotContains(t, sent[1].form.Get("reply_markup"), "Open")
	assert.Contains(t, sent[1].form.Get("reply_markup"), "Mute 1h")
}
