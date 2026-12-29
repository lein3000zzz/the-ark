package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestLinksAChatWithoutARestart(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	id := uuid.New()

	// The desk has the plugin listen again from within the handler.
	s.desk.linked = func(ctx context.Context, channel uuid.UUID, _ domain.AlertChat) {
		s.Listen(ctx, []domain.AlertChannelRuntime{runtimeOf(channel, tokenOne, modePolling, ada)}, s.desk)
	}

	s.listen(runtimeOf(id, tokenOne, modePolling, 0))
	eventually(t, func() bool { return len(s.api.made("getUpdates")) == 1 }, "polling")
	assert.JSONEq(t, `["message","callback_query"]`, s.api.made("getUpdates")[0].form.Get("allowed_updates"))

	s.api.push(tokenOne, says(ada, "/start"))
	s.api.push(tokenOne, says(ada, "/status"))
	s.api.push(tokenOne, says(ada, "/start good-code"))

	assert.Contains(t, s.waitForTexts(t, 1)[0], "is linked")
	assert.Equal(t, []domain.AlertChat{{ID: "4711", Name: "ada"}}, s.desk.chats())

	s.api.push(tokenOne, says(ada, "/help"))
	assert.Equal(t, helpText, s.waitForTexts(t, 2)[1])

	assert.Len(t, s.api.made("deleteWebhook"), 1, "it was started again")
	assert.Equal(t, []string{""}, s.desk.told(id))
}

func TestRefusesToLink(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	s.listen(runtimeOf(uuid.New(), tokenOne, modePolling, 0))

	s.api.push(tokenOne, strings.ReplaceAll(says(ada, "/start good-code"), `"type":"private"`, `"type":"group"`))
	s.api.push(tokenOne, strings.Replace(says(ada, "/start good-code"), `"chat":{"id":4711`, `"chat":{"id":-100`, 1))
	s.api.push(tokenOne, says(ada, "/start@another_bot good-code"))

	// As long as the name of the bot is not known, it takes what is meant for any.
	assert.Equal(t, linkedText, s.waitForTexts(t, 1)[0])
	require.NoError(t, s.clock.sleep(t.Context(), time.Second))
	s.api.push(tokenOne, says(eve, "/start bad-code"))
	assert.Equal(t, expiredText, s.waitForTexts(t, 2)[1])
	assert.Len(t, s.desk.chats(), 1)
}

func TestStrangersCannotTryManyCodes(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	l := &listener{owner: s.Channel, id: uuid.New(), approach: approach{token: tokenOne}, desk: s.desk}

	var update models.Update

	require.NoError(t, json.Unmarshal([]byte("{"+says(eve, "/start bad-code")+"}"), &update))

	for range 5 {
		l.handle(t.Context(), &update)
	}

	assert.Len(t, s.api.texts(), 1)
}

func TestCommandsOfTheLinkedChat(t *testing.T) {
	t.Parallel()

	until := now.Add(time.Hour)

	for name, test := range map[string]struct {
		text  string
		want  []string
		mutes []string
	}{
		"status":            {text: "/status", want: []string{"<b>2 alerts</b>", "muted until 15 Jan 13:00 UTC", "🔴 pve &lt;1&gt; · no &amp; answer\n🟢 grafana", "<b>Bookmarks</b>\n⚪ wiki"}},
		"with a name":       {text: "/Status@Ark_Test_Bot", want: []string{"<b>2 alerts</b>"}},
		"alerts":            {text: "/alerts", want: []string{"<b>2 alerts</b>", "🔴 pve is offline · for 2 h", "🟠 CPU is &gt; 90 · pve · for 5 min"}},
		"mute":              {text: "/mute", want: []string{"muted until <b>15 Jan 13:00 UTC</b>"}, mutes: []string{"all 1h0m0s"}},
		"mute for a while":  {text: "/mute  2d", want: []string{"17 Jan 12:00 UTC"}, mutes: []string{"all 48h0m0s"}},
		"mute for too long": {text: "/mute 31d", want: []string{"from 1 minute to 30 days"}},
		"mute for nothing":  {text: "/mute 0m", want: []string{"from 1 minute to 30 days"}},
		"mute nonsense":     {text: "/mute me", want: []string{"from 1 minute to 30 days"}},
		"unmute":            {text: "/unmute", want: []string{"Alerts come again"}},
		"help":              {text: "/help", want: []string{"/mute 1h"}},
		"start":             {text: "/start", want: []string{"/mute 1h"}},
		"unknown":           {text: "/reboot pve", want: []string{"/help"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newSetup(t)
			s.desk.overview = domain.AlertOverview{
				Connectors: []domain.SourceSummary{{Name: "grafana", Status: domain.StatusOK}, {Name: "pve <1>", Status: domain.StatusError, Reason: "no & answer"}},
				Bookmarks:  []domain.SourceSummary{{Name: "wiki", Status: domain.StatusUnknown}}, Firing: 2, MutedUntil: &until,
			}
			s.desk.firing = []domain.AlertIncident{
				{Summary: "pve is offline", SourceName: "pve", Severity: domain.SeverityCritical, StartedAt: now.Add(-2 * time.Hour)},
				{Summary: "CPU is > 90", SourceName: "pve", Severity: domain.SeverityWarning, StartedAt: now.Add(-5 * time.Minute)},
			}

			s.listen(runtimeOf(uuid.New(), tokenOne, modePolling, ada))
			s.api.push(tokenOne, says(ada, test.text))

			got := s.waitForTexts(t, 1)[0]
			for _, want := range test.want {
				assert.Contains(t, got, want)
			}

			assert.Equal(t, test.mutes, s.desk.mutes())
		})
	}
}

func TestIgnoresEveryoneElse(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	s.listen(runtimeOf(uuid.New(), tokenOne, modePolling, ada))

	incident := uuid.NewString()

	for _, update := range []string{
		says(eve, "/status"), says(eve, "/mute"), says(eve, "/unmute"), says(eve, "/start"), says(ada, "hello"), says(ada, "/status@another_bot"),
		presses(eve, "mute:1h:"+incident),
		// Somebody else in a chat of that number, and a group.
		strings.Replace(says(ada, "/mute"), `"from":{"id":4711`, `"from":{"id":6666`, 1),
		strings.Replace(presses(ada, "mute:1h:"+incident), `"from":{"id":4711`, `"from":{"id":6666`, 1),
		strings.ReplaceAll(says(ada, "/mute"), `"type":"private"`, `"type":"supergroup"`),
		`"message":{"message_id":1,"date":1,"text":"/mute","chat":{"id":4711,"type":"private"}}`,
		`"callback_query":{"id":"q1","data":"mute:1h:` + incident + `","from":{"id":4711}}`,
		says(ada, "/help"),
	} {
		s.api.push(tokenOne, update)
	}

	s.waitForTexts(t, 1)
	s.Close()

	assert.Equal(t, []string{helpText}, s.api.texts())
	assert.Empty(t, s.api.made("answerCallbackQuery"))
	assert.Empty(t, s.desk.mutes())
	assert.Zero(t, s.desk.unmuted)
}

func TestButtonsMute(t *testing.T) {
	t.Parallel()

	incident := uuid.NewString()

	for name, test := range map[string]struct {
		data  string
		err   error
		mutes []string
		toast string
		key   string
	}{
		"for an hour":     {data: "mute:1h:" + incident, mutes: []string{incident + " 1h0m0s"}, toast: "Muted for 1 h: 3 alerts", key: "🔕 Muted for 1 h"},
		"until recovered": {data: "mute:rec:" + incident, mutes: []string{incident + " 0s"}, toast: "Muted until recovered: 3 alerts", key: "🔕 Muted until recovered"},
		"over already":    {data: "mute:1h:" + incident, err: domain.ErrNotFound, mutes: []string{incident + " 1h0m0s"}, toast: "over already", key: "🟢 Over already"},
		"failed":          {data: "mute:1h:" + incident, err: errors.New("broken " + tokenOne), mutes: []string{incident + " 1h0m0s"}, toast: failedText},
		"settled":         {data: settledData, toast: "nothing more to do"},
		"nonsense":        {data: "reboot:" + incident, toast: "does nothing"},
		"no incident":     {data: "mute:1h:x", toast: "does nothing"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newSetup(t)
			s.desk.err = test.err
			s.listen(runtimeOf(uuid.New(), tokenOne, modePolling, ada))
			s.api.push(tokenOne, presses(ada, test.data))

			eventually(t, func() bool { return len(s.api.made("answerCallbackQuery")) == 1 }, "an answer")
			answer := s.api.made("answerCallbackQuery")[0].form
			assert.Equal(t, "q1", answer.Get("callback_query_id"))
			assert.Contains(t, answer.Get("text"), test.toast)
			assert.Equal(t, test.mutes, s.desk.mutes())

			if test.key == "" {
				s.Close()
				assert.Empty(t, s.api.made("editMessageReplyMarkup"))

				return
			}

			eventually(t, func() bool { return len(s.api.made("editMessageReplyMarkup")) == 1 }, "other buttons")
			edit := s.api.made("editMessageReplyMarkup")[0].form
			assert.Equal(t, "55", edit.Get("message_id"))
			assert.JSONEq(t, fmt.Sprintf(`{"inline_keyboard":[[{"text":%q,"callback_data":"settled"}],[{"text":"Open","url":"https://ark.example.com/alerts"}]]}`,
				test.key), edit.Get("reply_markup"))
		})
	}
}

func TestReconciles(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	one, two := uuid.New(), uuid.New()

	s.listen(runtimeOf(one, tokenOne, modePolling, ada), runtimeOf(two, tokenTwo, modePolling, eve), domain.AlertChannelRuntime{ID: uuid.New(), Config: configOf(modePolling, 0)})
	eventually(t, func() bool { return len(s.api.made("getUpdates")) == 2 }, "polling")

	first := s.listeners[one]

	// Another chat is taken over in place.
	s.listen(runtimeOf(one, tokenOne, modePolling, eve))
	assert.Same(t, first, s.listeners[one])

	s.api.push(tokenOne, says(ada, "/help"))
	s.api.push(tokenOne, says(eve, "/help"))
	s.waitForTexts(t, 1)

	// The one that is not in the list any more has stopped.
	s.mu.Lock()
	require.Len(t, s.ending, 1)
	gone := s.ending[0]
	s.mu.Unlock()

	eventually(t, gone.over, "the end")
	s.api.push(tokenTwo, says(eve, "/help"))

	// Another way to listen starts it again.
	s.listen(runtimeOf(one, tokenOne, modeWebhook, eve))
	assert.NotSame(t, first, s.listeners[one])
	eventually(t, func() bool { return len(s.api.made("setWebhook")) == 1 }, "a webhook")
	assert.True(t, first.over())

	assert.Len(t, s.api.texts(), 1)
	assert.Equal(t, "6666", s.api.made("sendMessage")[0].form.Get("chat_id"))
}

func TestTwoChannelsWithOneBot(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	one, two := uuid.New(), uuid.New()

	s.listen(runtimeOf(one, tokenOne, modePolling, ada), runtimeOf(two, tokenOne, modePolling, eve))
	eventually(t, func() bool { return len(s.desk.told(one)) == 1 && len(s.desk.told(two)) == 1 }, "word")
	assert.Equal(t, []string{""}, s.desk.told(one))
	assert.Contains(t, s.desk.told(two)[0], "another channel has the same bot")

	// It is not said again for as long as that does not change.
	s.listen(runtimeOf(one, tokenOne, modePolling, ada), runtimeOf(two, tokenOne, modePolling, eve))

	// Once the first is gone, the other takes its place.
	first := s.listeners[one]

	s.listen(runtimeOf(two, tokenOne, modePolling, eve))
	eventually(t, func() bool { return len(s.desk.told(two)) == 2 }, "word")
	assert.True(t, first.over(), "both asked at the same time")
	assert.Empty(t, s.desk.told(two)[1])
}

func TestTellsOfTrouble(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	id := uuid.New()

	s.api.refuse("deleteWebhook", refusal(http.StatusBadGateway, "Bad Gateway"), refusal(http.StatusBadGateway, "Bad Gateway"))
	s.api.refuse("getUpdates", refusal(http.StatusConflict, "Conflict: terminated by other getUpdates request"),
		refusal(http.StatusConflict, "Conflict: terminated by other getUpdates request"))
	s.listen(runtimeOf(id, tokenOne, modePolling, ada))

	eventually(t, func() bool { return len(s.desk.told(id)) == 4 }, "word")

	told := s.desk.told(id)
	assert.Contains(t, told[0], "502 Bad Gateway")
	assert.Empty(t, told[1])
	assert.Equal(t, errConflict.Error(), told[2])
	assert.Empty(t, told[3])

	assert.Equal(t, []time.Duration{2 * time.Second, 4 * time.Second}, s.clock.sleeps()[:2])

	// A token that was revoked is not asked for again and again at the pace of the library.
	s.api.refuse("getUpdates", refusal(http.StatusUnauthorized, "Unauthorized"))
	s.api.refuse("deleteWebhook", refusal(http.StatusUnauthorized, "Unauthorized"))
	eventually(t, func() bool { return len(s.desk.told(id)) == 6 }, "word")
	assert.Equal(t, []string{errToken.Error(), ""}, s.desk.told(id)[4:])
}

func TestReceivesWebhooks(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	hook, polled := uuid.New(), uuid.New()

	s.listen(runtimeOf(hook, tokenOne, modeWebhook, ada), runtimeOf(polled, tokenTwo, modePolling, ada))
	eventually(t, func() bool { return len(s.api.made("setWebhook")) == 1 }, "a webhook")

	set := s.api.made("setWebhook")[0].form
	assert.Equal(t, "https://ark.example.com/api/v1/webhooks/telegram/"+hook.String(), set.Get("url"))
	assert.JSONEq(t, `["message","callback_query"]`, set.Get("allowed_updates"))

	token := set.Get("secret_token")
	assert.Regexp(t, `^[0-9a-f]{64}$`, token)

	body := []byte(`{"update_id":1,` + says(ada, "/help") + `}`)

	for _, wrong := range []string{"", token[:63], strings.ToUpper(token), webhookToken(tokenTwo, hook), webhookToken(tokenOne, polled)} {
		require.ErrorIs(t, s.ReceiveWebhook(t.Context(), hook, wrong, body), domain.ErrNotFound)
	}

	require.ErrorIs(t, s.ReceiveWebhook(t.Context(), polled, webhookToken(tokenTwo, polled), body), domain.ErrNotFound)
	require.ErrorIs(t, s.ReceiveWebhook(t.Context(), uuid.New(), token, body), domain.ErrNotFound)

	// The call is over before the answer in the chat is.
	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, s.ReceiveWebhook(ctx, hook, token, body))
	cancel()
	assert.Equal(t, []string{helpText}, s.waitForTexts(t, 1))

	require.NoError(t, s.ReceiveWebhook(t.Context(), hook, token, []byte(`{"update_id":"hunter2"}`)))

	// It is told not to call any more once the channel is gone.
	s.listen()
	eventually(t, func() bool {
		for _, call := range s.api.made("deleteWebhook") {
			if call.token == tokenOne {
				return true
			}
		}

		return false
	}, "the end of the webhook")
	require.ErrorIs(t, s.ReceiveWebhook(t.Context(), hook, token, body), domain.ErrNotFound)
}

func TestWorksInOrder(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	hook, polled := uuid.New(), uuid.New()

	s.listen(runtimeOf(hook, tokenOne, modeWebhook, ada), runtimeOf(polled, tokenTwo, modePolling, eve))

	want := make([]string, 0, 6)

	for hours := 1; hours <= cap(want); hours++ {
		text := fmt.Sprintf("/mute %dh", hours)
		want = append(want, fmt.Sprintf("all %dh0m0s", hours))

		require.NoError(t, s.ReceiveWebhook(t.Context(), hook, webhookToken(tokenOne, hook), []byte(`{"update_id":1,`+says(ada, text)+`}`)))
	}

	eventually(t, func() bool { return len(s.desk.mutes()) == len(want) }, "mutes")
	assert.Equal(t, want, s.desk.mutes())

	for hours := 1; hours <= cap(want); hours++ {
		s.api.push(tokenTwo, says(eve, fmt.Sprintf("/mute %dh", hours)))
	}

	eventually(t, func() bool { return len(s.desk.mutes()) == 2*len(want) }, "mutes")
	assert.Equal(t, want, s.desk.mutes()[len(want):])
}

func TestWebhookNeedsAPublicAddress(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	s.opts.PublicURL = "http://192.0.2.7:8080"
	id := uuid.New()

	s.listen(runtimeOf(id, tokenOne, modeWebhook, ada))
	eventually(t, func() bool { return len(s.desk.told(id)) == 1 }, "word")
	assert.Contains(t, s.desk.told(id)[0], "https://")

	// Sending goes on.
	_, err := s.Send(t.Context(), configOf(modeWebhook, ada), secretOf(tokenOne), messageOf(domain.AlertFire, fired("x")))
	require.NoError(t, err)
}

func TestCloseLeavesTheWebhook(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	id := uuid.New()

	s.listen(runtimeOf(id, tokenOne, modeWebhook, ada))
	eventually(t, func() bool { return len(s.desk.told(id)) == 1 }, "word")

	s.Close()
	s.Close()
	assert.Empty(t, s.api.made("deleteWebhook"))

	// Nothing begins after the end.
	s.listen(runtimeOf(id, tokenOne, modeWebhook, ada))
	assert.Empty(t, s.listeners)
	require.ErrorIs(t, s.ReceiveWebhook(t.Context(), id, webhookToken(tokenOne, id), []byte(`{}`)), domain.ErrNotFound)
}

func TestRemovesWebhookWhenStoppedMidSetup(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	id := uuid.New()
	release := s.api.pause("setWebhook")
	defer release()

	s.listen(runtimeOf(id, tokenOne, modeWebhook, ada))
	eventually(t, func() bool { return len(s.api.made("setWebhook")) == 1 }, "in-flight setWebhook")

	// The channel is removed before setWebhook finishes answering. Telegram may already have
	// registered it, so the listener still sends deleteWebhook on exit.
	s.listen()
	release()

	eventually(t, func() bool {
		for _, call := range s.api.made("deleteWebhook") {
			if call.token == tokenOne {
				return true
			}
		}

		return false
	}, "deleteWebhook after mid-setup cancel")
}

func TestSkipsDeleteWebhookWhenSetupWasRefused(t *testing.T) {
	t.Parallel()

	s := newSetup(t)
	s.opts.sleep = func(ctx context.Context, _ time.Duration) error {
		<-ctx.Done()

		return ctx.Err()
	}

	id := uuid.New()
	s.api.refuse("setWebhook", refusal(http.StatusUnauthorized, "Unauthorized"))

	s.listen(runtimeOf(id, tokenOne, modeWebhook, ada))
	eventually(t, func() bool { return len(s.desk.told(id)) == 1 }, "unauthorized reported")

	s.listen()
	s.Close()
	assert.Empty(t, s.api.made("deleteWebhook"))
}
