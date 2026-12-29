package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	keyOne = "AAhunter2-hunter2_hunter2-hunter2-one"
	keyTwo = "AAhunter2-hunter2_hunter2-hunter2-two"

	tokenOne = "1001:" + keyOne
	tokenTwo = "1002:" + keyTwo

	ada = 4711
	eve = 6666

	soon = 5 * time.Second
	tick = 2 * time.Millisecond
)

var now = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

// call is one question to the Bot API.
type call struct {
	token  string
	method string
	form   url.Values
}

// botAPI stands in for Telegram.
type botAPI struct {
	url string

	mu    sync.Mutex
	calls []call
	// refusals are what the next calls of a method get instead of an answer.
	refusals map[string][]string
	// hold pauses the next call of a method after recording it, until the channel is closed.
	hold     map[string]chan struct{}
	updates  map[string][]string
	updateID int
	messages int
}

func newBotAPI(t *testing.T) *botAPI {
	t.Helper()

	api := &botAPI{
		refusals: map[string][]string{},
		hold:     map[string]chan struct{}{},
		updates:  map[string][]string{},
		messages: 100,
	}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	api.url = server.URL

	return api
}

func (a *botAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, method, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bot"), "/")

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	// A question without fields has no body.
	_ = r.ParseMultipartForm(1 << 20) //nolint:gosec // G120: the body is limited above.

	if method == "getUpdates" {
		a.poll(w, r, token)

		return
	}

	a.mu.Lock()
	a.calls = append(a.calls, call{token: token, method: method, form: r.Form})
	gate := a.hold[method]
	delete(a.hold, method)
	a.mu.Unlock()

	if gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.refused(w, method) {
		return
	}

	var result any = true

	switch method {
	case "getMe":
		result = map[string]any{"id": number(strings.Split(token, ":")[0]), "is_bot": true, "first_name": "Ark", "username": "ark_test_bot"}
	case "sendMessage":
		a.messages++
		result = map[string]any{"message_id": a.messages, "date": 1}
	case "editMessageReplyMarkup":
		result = map[string]any{"message_id": number(r.Form.Get("message_id")), "date": 1}
	}

	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func number(text string) int {
	parsed, _ := strconv.Atoi(text)

	return parsed
}

// refused answers with the next refusal, if there is one. The caller has the lock.
func (a *botAPI) refused(w http.ResponseWriter, method string) bool {
	if len(a.refusals[method]) == 0 {
		return false
	}

	answer := a.refusals[method][0]
	a.refusals[method] = a.refusals[method][1:]

	var status struct {
		Code int `json:"error_code"`
	}
	if json.Unmarshal([]byte(answer), &status) == nil && status.Code != 0 {
		w.WriteHeader(status.Code)
	}

	_, _ = w.Write([]byte(answer))

	return true
}

func (a *botAPI) poll(w http.ResponseWriter, r *http.Request, token string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !slices.ContainsFunc(a.calls, func(c call) bool { return c.method == "getUpdates" && c.token == token }) {
		a.calls = append(a.calls, call{token: token, method: "getUpdates", form: r.Form})
	}

	if a.refused(w, "getUpdates") {
		return
	}

	if len(a.updates[token]) == 0 {
		a.mu.Unlock()
		time.Sleep(tick)
		a.mu.Lock()
	}

	// Each is given out once.
	_, _ = fmt.Fprintf(w, `{"ok":true,"result":[%s]}`, strings.Join(a.updates[token], ","))
	a.updates[token] = nil
}

// refuse has the next calls of a method answered in another way.
func (a *botAPI) refuse(method string, answers ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.refusals[method] = append(a.refusals[method], answers...)
}

// pause holds the next call of a method until the returned function is called.
func (a *botAPI) pause(method string) func() {
	gate := make(chan struct{})

	a.mu.Lock()
	a.hold[method] = gate
	a.mu.Unlock()

	var once sync.Once

	return func() { once.Do(func() { close(gate) }) }
}

func refusal(code int, description string) string {
	return fmt.Sprintf(`{"ok":false,"error_code":%d,"description":%q}`, code, description)
}

func tooMany(seconds int) string {
	return fmt.Sprintf(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":%d}}`, seconds)
}

// made lists the calls of a method.
func (a *botAPI) made(method string) []call {
	a.mu.Lock()
	defer a.mu.Unlock()

	var found []call

	for _, call := range a.calls {
		if call.method == method {
			found = append(found, call)
		}
	}

	return found
}

// texts are those of the messages that were sent.
func (a *botAPI) texts() []string {
	var found []string
	for _, call := range a.made("sendMessage") {
		found = append(found, call.form.Get("text"))
	}

	return found
}

// push has a bot find an update, whose fields are given without its number.
func (a *botAPI) push(token, fields string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.updateID++
	a.updates[token] = append(a.updates[token], fmt.Sprintf(`{"update_id":%d,%s}`, a.updateID, fields))
}

// says is what somebody writes to the bot in private.
func says(person int, text string) string {
	return fmt.Sprintf(`"message":{"message_id":1,"date":1,"text":%q,"from":{"id":%d,"first_name":"Ada <L>","username":"ada"},"chat":{"id":%d,"type":"private"}}`,
		text, person, person)
}

// presses is what somebody does with a button below message 55.
func presses(person int, data string) string {
	return fmt.Sprintf(`"callback_query":{"id":"q1","data":%q,"from":{"id":%d,"first_name":"Ada"},"message":{"message_id":55,"date":1,`+
		`"chat":{"id":%d,"type":"private"},"reply_markup":{"inline_keyboard":[[{"text":"Mute 1h","callback_data":%q}],`+
		`[{"text":"Open","url":"https://ark.example.com/alerts"}]]}}}`, data, person, person, data)
}

// desk notes what it is asked for.
type desk struct {
	mu       sync.Mutex
	links    []domain.AlertChat
	muted    []string
	unmuted  int
	troubles map[uuid.UUID][]string
	overview domain.AlertOverview
	firing   []domain.AlertIncident
	err      error
	// linked is called from within LinkChat.
	linked func(ctx context.Context, channel uuid.UUID, chat domain.AlertChat)
}

func (d *desk) LinkChat(ctx context.Context, channel uuid.UUID, code string, chat domain.AlertChat) error {
	if code != "good-code" {
		return domain.ErrNotFound
	}

	d.mu.Lock()
	d.links = append(d.links, chat)
	d.mu.Unlock()

	if d.linked != nil {
		d.linked(ctx, channel, chat)
	}

	return nil
}

func (d *desk) Overview(context.Context) (domain.AlertOverview, error) { return d.overview, d.err }

func (d *desk) Firing(context.Context) ([]domain.AlertIncident, error) { return d.firing, d.err }

func (d *desk) MuteAll(_ context.Context, length time.Duration) (time.Time, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.muted = append(d.muted, "all "+length.String())

	return now.Add(length), nil
}

func (d *desk) UnmuteAll(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.unmuted++

	return nil
}

func (d *desk) MuteIncident(_ context.Context, _, incident uuid.UUID, _ domain.AlertRefs, length time.Duration) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.muted = append(d.muted, incident.String()+" "+length.String())

	return 3, d.err
}

func (d *desk) Trouble(_ context.Context, channel uuid.UUID, reason string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.troubles == nil {
		d.troubles = map[uuid.UUID][]string{}
	}

	d.troubles[channel] = append(d.troubles[channel], reason)
}

func (d *desk) told(channel uuid.UUID) []string {
	d.mu.Lock()
	defer d.mu.Unlock()

	return slices.Clone(d.troubles[channel])
}

func (d *desk) mutes() []string {
	d.mu.Lock()
	defer d.mu.Unlock()

	return slices.Clone(d.muted)
}

func (d *desk) chats() []domain.AlertChat {
	d.mu.Lock()
	defer d.mu.Unlock()

	return slices.Clone(d.links)
}

// logs keeps every line that was logged.
type logs struct {
	mu    sync.Mutex
	lines []string
}

func (l *logs) Enabled(context.Context, logging.Level) bool { return true }

func (l *logs) Log(_ context.Context, _ logging.Level, message string, attrs ...logging.Attr) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.lines = append(l.lines, fmt.Sprintf("%s %+v", message, attrs))
}

func (l *logs) With(...logging.Attr) logging.Core { return l }

func (l *logs) WithGroup(string) logging.Core { return l }

func (l *logs) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return strings.Join(l.lines, "\n")
}

// clock only moves when somebody sleeps.
type clock struct {
	mu    sync.Mutex
	at    time.Time
	slept []time.Duration
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.at
}

func (c *clock) sleep(ctx context.Context, length time.Duration) error {
	c.mu.Lock()
	c.at = c.at.Add(length)
	c.slept = append(c.slept, length)
	c.mu.Unlock()

	return sleep(ctx, tick)
}

func (c *clock) sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.slept)
}

// setup is a Channel with all that is around it.
type setup struct {
	*Channel

	api   *botAPI
	desk  *desk
	logs  *logs
	clock *clock
}

// newSetup returns a Channel whose log and troubles are searched for tokens at the end.
func newSetup(t *testing.T) *setup {
	t.Helper()

	s := &setup{api: newBotAPI(t), desk: &desk{}, logs: &logs{}, clock: &clock{at: now}}
	s.Channel = New(Options{
		PublicURL: "https://ark.example.com/", Log: logging.New(s.logs), APIURL: s.api.url, now: s.clock.now, sleep: s.clock.sleep,
	})

	t.Cleanup(func() {
		s.Close()

		assert.NotContains(t, s.logs.all(), "hunter2")

		for _, reasons := range s.desk.troubles {
			assert.NotContains(t, strings.Join(reasons, "\n"), "hunter2")
		}
	})

	return s
}

func secretOf(token string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"bot_token":%q}`, token))
}

func configOf(mode string, chat int) json.RawMessage {
	if chat == 0 {
		return json.RawMessage(fmt.Sprintf(`{"mode":%q}`, mode))
	}

	return json.RawMessage(fmt.Sprintf(`{"mode":%q,"chat_id":"%d","chat_username":"ada","bot_username":"ark_test_bot"}`, mode, chat))
}

func runtimeOf(id uuid.UUID, token, mode string, chat int) domain.AlertChannelRuntime {
	return domain.AlertChannelRuntime{ID: id, Config: configOf(mode, chat), Secret: secretOf(token)}
}

func (s *setup) listen(channels ...domain.AlertChannelRuntime) {
	// The context of a request ends right after it.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s.Listen(ctx, channels, s.desk)
}

func eventually(t *testing.T, holds func() bool, what string) {
	t.Helper()

	require.Eventually(t, holds, soon, tick, what)
}

// waitForTexts waits until so many messages were sent, and returns them.
func (s *setup) waitForTexts(t *testing.T, number int) []string {
	t.Helper()

	eventually(t, func() bool { return len(s.api.texts()) >= number }, "messages")

	return s.api.texts()
}
