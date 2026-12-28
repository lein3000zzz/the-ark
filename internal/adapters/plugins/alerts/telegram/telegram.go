// Package telegram sends alerts to a chat with a Telegram bot, and lets that chat look and mute.
package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	defaultAPIURL = "https://api.telegram.org"

	modePolling = "polling"
	modeWebhook = "webhook"

	// webhookPath is where Telegram calls, followed by the ID of the channel.
	webhookPath = "/api/v1/webhooks/telegram/"

	dialTimeout = 10 * time.Second
	idleTimeout = 90 * time.Second
	callTimeout = 15 * time.Second
	// pollTimeout is how long Telegram holds on to a question when there is nothing new. Trouble that is
	// over is noticed no later than that.
	pollTimeout = 30 * time.Second
	pollReserve = 10 * time.Second

	// perChat and overall are how often Telegram lets a bot write.
	perChat = time.Second
	overall = time.Second / 30

	firstRetry = 2 * time.Second
	lastRetry  = 5 * time.Minute

	maxChatName = 64
)

var (
	_ ports.AlertChannelPlugin   = (*Channel)(nil)
	_ ports.AlertChannelLinker   = (*Channel)(nil)
	_ ports.AlertChannelListener = (*Channel)(nil)
	_ ports.AlertWebhookReceiver = (*Channel)(nil)

	tokenPattern = regexp.MustCompile(`^\d+:[A-Za-z0-9_-]{30,}$`)
	// chatPattern leaves out groups, whose numbers are negative.
	chatPattern     = regexp.MustCompile(`^[1-9]\d{0,18}$`)
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	// codePattern is what Telegram passes on from a link.
	codePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Options is what a Channel needs.
type Options struct {
	// PublicURL is where The Ark is reachable. Only webhooks need it.
	PublicURL string
	Log       logging.Logger
	// APIURL is the address of the Bot API, without a slash at the end. Empty is that of Telegram.
	APIURL string

	// What follows is for tests, and has a default.
	now        func() time.Time
	sleep      func(ctx context.Context, length time.Duration) error
	perChat    time.Duration
	overall    time.Duration
	firstRetry time.Duration
}

// Channel sends alerts through Telegram bots, and answers those who write to them.
type Channel struct {
	opts Options
	log  logging.Logger
	// calls is for everything but polling, whose answers take their time.
	calls *caller
	polls *http.Client
	turns *limiter
	// tries is how often strangers can try a code.
	tries *limiter

	mu        sync.Mutex
	closed    bool
	closing   chan struct{}
	listeners map[uuid.UUID]*listener
	// ending are those that were told to stop, some of which may not have yet.
	ending  []*listener
	running sync.WaitGroup
}

// New returns a Channel. It listens to nobody before Listen is called.
func New(opts Options) *Channel {
	opts.PublicURL = strings.TrimRight(opts.PublicURL, "/")

	if opts.APIURL = strings.TrimRight(opts.APIURL, "/"); opts.APIURL == "" {
		opts.APIURL = defaultAPIURL
	}

	if opts.Log == nil {
		opts.Log = logging.Noop()
	}

	if opts.now == nil {
		opts.now = time.Now
	}

	if opts.sleep == nil {
		opts.sleep = sleep
	}

	if opts.perChat == 0 {
		opts.perChat = perChat
	}

	if opts.overall == 0 {
		opts.overall = overall
	}

	if opts.firstRetry == 0 {
		opts.firstRetry = firstRetry
	}

	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: dialTimeout}).DialContext,
		TLSHandshakeTimeout: dialTimeout,
		IdleConnTimeout:     idleTimeout,
		ForceAttemptHTTP2:   true,
	}

	return &Channel{
		opts:      opts,
		log:       opts.Log,
		calls:     &caller{http: newHTTPClient(transport, callTimeout)},
		polls:     newHTTPClient(transport, pollTimeout+pollReserve),
		turns:     newLimiter(opts, opts.perChat, opts.overall),
		tries:     newLimiter(opts, opts.perChat, opts.perChat/triesPerTurn),
		closing:   make(chan struct{}),
		listeners: map[uuid.UUID]*listener{},
	}
}

func newHTTPClient(transport http.RoundTripper, timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		// The token is in the address, and is for nobody else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// sleep waits, unless the context ends before that.
func sleep(ctx context.Context, length time.Duration) error {
	timer := time.NewTimer(length)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type config struct {
	Mode         string `json:"mode"`
	ChatID       string `json:"chat_id,omitempty"`
	ChatUsername string `json:"chat_username,omitempty"`
	BotUsername  string `json:"bot_username,omitempty"`
}

func (c config) encode() (json.RawMessage, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}

	return raw, nil
}

type secret struct {
	BotToken string `json:"bot_token"`
}

func parseConfig(raw json.RawMessage) (config, error) {
	var cfg config
	if err := rest.Decode(raw, "config", &cfg); err != nil {
		return config{}, err
	}

	switch cfg.Mode {
	case "":
		cfg.Mode = modePolling
	case modePolling, modeWebhook:
	default:
		return config{}, domain.Invalid("mode must be one of polling and webhook")
	}

	if cfg.ChatID != "" && !chatPattern.MatchString(cfg.ChatID) {
		return config{}, domain.Invalid("chat_id must be the number of a private chat")
	}

	if cfg.BotUsername != "" && !usernamePattern.MatchString(cfg.BotUsername) {
		return config{}, domain.Invalid("bot_username is not a name that a bot can have")
	}

	cfg.ChatUsername = clip(cfg.ChatUsername, maxChatName)

	return cfg, nil
}

func parseSecret(raw json.RawMessage) (secret, error) {
	var given secret
	if err := rest.Decode(raw, "secret", &given); err != nil {
		return secret{}, err
	}

	if err := rest.Credential("bot_token", given.BotToken); err != nil {
		return secret{}, err
	}

	if !tokenPattern.MatchString(given.BotToken) {
		return secret{}, domain.Invalid("bot_token must be as @BotFather gave it: a number, a colon, and at least 30 characters")
	}

	return given, nil
}

func open(rawConfig, rawSecret json.RawMessage) (config, secret, error) {
	cfg, err := parseConfig(rawConfig)
	if err != nil {
		return config{}, secret{}, err
	}

	given, err := parseSecret(rawSecret)
	if err != nil {
		return config{}, secret{}, err
	}

	return cfg, given, nil
}

// reachable says whether Telegram can call, if that is what the config asks for.
func (c *Channel) reachable(cfg config) error {
	if cfg.Mode == modeWebhook && !strings.HasPrefix(c.opts.PublicURL, "https://") {
		return domain.Invalid("a webhook needs the public address of The Ark to begin with https://, use polling instead")
	}

	return nil
}

// ValidateConfig wants a way to get answers that works here.
func (c *Channel) ValidateConfig(raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}

	return c.reachable(cfg)
}

// ValidateSecret wants something that looks like the token of a bot.
func (c *Channel) ValidateSecret(raw json.RawMessage) error {
	_, err := parseSecret(raw)

	return err
}

// LinkFields are the chat, and the bot that the link leads to.
func (c *Channel) LinkFields() []string { return []string{"chat_id", "chat_username", "bot_username"} }

// Invite returns a link that opens a chat with the bot, and has the code sent to it.
func (c *Channel) Invite(ctx context.Context, rawConfig, rawSecret json.RawMessage, code string) (string, json.RawMessage, error) {
	cfg, given, err := open(rawConfig, rawSecret)
	if err != nil {
		return "", nil, err
	}

	if !codePattern.MatchString(code) {
		return "", nil, domain.Invalid("the code does not fit into a link")
	}

	if cfg.BotUsername == "" {
		if cfg.BotUsername, err = c.username(ctx, given.BotToken); err != nil {
			return "", nil, err
		}
	}

	raw, err := cfg.encode()
	if err != nil {
		return "", nil, err
	}

	return "https://t.me/" + cfg.BotUsername + "?start=" + code, raw, nil
}

// Linked returns the config with a chat in it.
func (c *Channel) Linked(raw json.RawMessage, chat domain.AlertChat) (json.RawMessage, error) {
	cfg, err := parseConfig(raw)
	if err != nil {
		return nil, err
	}

	if !chatPattern.MatchString(chat.ID) {
		return nil, domain.Invalid("only a private chat can be linked")
	}

	cfg.ChatID, cfg.ChatUsername = chat.ID, clip(chat.Name, maxChatName)

	return cfg.encode()
}

// LinkedTo returns the chat that is in the config, and whether there is one.
func (c *Channel) LinkedTo(raw json.RawMessage) (domain.AlertChat, bool) {
	cfg, err := parseConfig(raw)
	if err != nil || cfg.ChatID == "" {
		return domain.AlertChat{}, false
	}

	return domain.AlertChat{ID: cfg.ChatID, Name: cfg.ChatUsername}, true
}

// Unlinked returns the config without the chat. The name of the bot goes too, as the next token may be
// that of another one.
func (c *Channel) Unlinked(raw json.RawMessage) (json.RawMessage, error) {
	cfg, err := parseConfig(raw)
	if err != nil {
		return nil, err
	}

	return config{Mode: cfg.Mode}.encode()
}

// Test asks for the name of the bot, and writes to the chat if there is one.
func (c *Channel) Test(ctx context.Context, rawConfig, rawSecret json.RawMessage) (ports.TestResult, error) {
	cfg, given, err := open(rawConfig, rawSecret)
	if err != nil {
		return ports.TestResult{}, err
	}

	start := time.Now()

	name, err := c.username(ctx, given.BotToken)
	if err != nil {
		return ports.TestResult{}, err
	}

	latency := rest.Milliseconds(start)

	if cfg.ChatID == "" {
		return ports.TestResult{Message: "The token of @" + name + " works. A chat has yet to be linked.", LatencyMS: latency}, nil
	}

	text := "🔔 <b>Test message from The Ark</b>\nAlerts will look for you here."
	if _, err := c.send(ctx, given.BotToken, outgoing{chat: cfg.ChatID, text: text}); err != nil {
		return ports.TestResult{}, err
	}

	to := "the linked chat"
	if cfg.ChatUsername != "" {
		to = cfg.ChatUsername
	}

	return ports.TestResult{Message: "@" + name + " sent a test message to " + to, LatencyMS: latency}, nil
}
