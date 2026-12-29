package telegram

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// handleTimeout is how long one update may take, waiting for the chat's turn included.
	handleTimeout = 30 * time.Second
	// farewellTimeout is for telling Telegram not to call any more.
	farewellTimeout = 5 * time.Second
	// maxWaiting is how many calls of one channel can wait to be worked on, and roomTimeout how long
	// another one is held up until there is room.
	maxWaiting  = 8
	roomTimeout = 2 * time.Second
	// busyRetry is when to call again if there was none.
	busyRetry = 5 * time.Second

	webhookPurpose = "the-ark/telegram-webhook/"
)

// updateKinds are what the bot wants to hear of.
var updateKinds = []string{"message", "callback_query"}

// approach is how a channel is listened on. A listener lives for as long as it stays the same.
type approach struct {
	token string
	mode  string
	// problem says why it cannot be listened on, or is empty.
	problem string
}

// listener listens on one channel.
type listener struct {
	owner *Channel
	id    uuid.UUID
	approach

	// ctx ends when it is told to stop.
	ctx  context.Context
	stop context.CancelFunc
	done chan struct{}
	// waiting has what Telegram called with, in that order.
	waiting chan *models.Update

	mu   sync.Mutex
	cfg  config
	desk ports.AlertDesk
	// trouble is what the desk was last told, or nil before that.
	trouble *string
	// replaced says that it was told to stop because of a change, and not because all of it ends.
	replaced bool
}

// webhookToken is what Telegram has to send along when it calls. It can be worked out again at any
// time, so that it need not be kept.
func webhookToken(token string, channel uuid.UUID) string {
	sum := hmac.New(sha256.New, []byte(token))
	sum.Write([]byte(webhookPurpose + channel.String()))

	return hex.EncodeToString(sum.Sum(nil))
}

// approachTo says how to listen on a channel. It is not ok without a token.
func (c *Channel) approachTo(channel domain.AlertChannelRuntime) (approach, config, bool) {
	if len(channel.Secret) == 0 {
		return approach{}, config{}, false
	}

	cfg, given, err := open(channel.Config, channel.Secret)
	if err == nil {
		err = c.reachable(cfg)
	}

	if err != nil {
		return approach{problem: domain.CleanReason(hide(err.Error(), given.BotToken))}, cfg, true
	}

	return approach{token: given.BotToken, mode: cfg.Mode}, cfg, true
}

// Listen begins to listen on these channels, goes on with those it listens on already, and ends the
// others. It may be called by what a listener does, so it never waits for one.
func (c *Channel) Listen(ctx context.Context, channels []domain.AlertChannelRuntime, desk ports.AlertDesk) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return
	}

	type wish struct {
		id  uuid.UUID
		way approach
		cfg config
	}

	var (
		wishes []wish
		wanted = map[uuid.UUID]approach{}
		tokens = map[string]bool{}
	)

	for _, channel := range channels {
		way, cfg, ok := c.approachTo(channel)
		if _, twice := wanted[channel.ID]; !ok || twice {
			continue
		}

		if way.token != "" && tokens[way.token] {
			way = approach{problem: "another channel has the same bot, and only one can listen to it: make a bot of its own for this one"}
		}

		tokens[way.token] = true
		wanted[channel.ID] = way
		wishes = append(wishes, wish{id: channel.ID, way: way, cfg: cfg})
	}

	c.ending = slices.DeleteFunc(c.ending, (*listener).over)

	for id, current := range c.listeners {
		if way, ok := wanted[id]; !ok || way != current.approach {
			current.replace()
			delete(c.listeners, id)
			c.ending = append(c.ending, current)
		}
	}

	for _, wish := range wishes {
		if current, ok := c.listeners[wish.id]; ok {
			current.update(wish.cfg, desk)

			continue
		}

		c.start(ctx, &listener{owner: c, id: wish.id, approach: wish.way, cfg: wish.cfg, desk: desk})
	}
}

// start runs a listener once those that would be in its way have ended. The caller has the lock.
func (c *Channel) start(ctx context.Context, l *listener) {
	var before []*listener

	for _, other := range c.ending {
		if other.id == l.id || (l.token != "" && other.token == l.token) {
			before = append(before, other)
		}
	}

	// Whoever called may be done long before the listener is.
	l.ctx, l.stop = context.WithCancel(context.WithoutCancel(ctx))
	l.done, l.waiting = make(chan struct{}), make(chan *models.Update, maxWaiting)
	c.listeners[l.id] = l

	c.running.Go(func() {
		defer close(l.done)
		defer l.stop()

		for _, other := range before {
			select {
			case <-other.done:
			case <-l.ctx.Done():
				return
			}
		}

		l.run(l.ctx)
	})
}

// Close ends all of it, and waits until nothing is being answered any more. Webhooks stay, as The Ark
// is most likely back in a moment.
func (c *Channel) Close() {
	c.mu.Lock()

	if !c.closed {
		c.closed = true
		close(c.closing)
	}

	for _, current := range c.listeners {
		current.stop()
	}

	clear(c.listeners)
	c.mu.Unlock()

	c.running.Wait()
}

// ReceiveWebhook takes a call for a channel, and works on it after it has returned.
func (c *Channel) ReceiveWebhook(ctx context.Context, channel uuid.UUID, token string, body []byte) error {
	c.mu.Lock()
	l := c.listeners[channel]
	c.mu.Unlock()

	if l == nil || l.mode != modeWebhook || !hmac.Equal([]byte(token), []byte(webhookToken(l.token, channel))) {
		return domain.ErrNotFound
	}

	var update models.Update
	if err := json.Unmarshal(body, &update); err != nil {
		// Telegram would send it again and again, and nothing else until it is taken. The error may quote it.
		c.log.Warn(ctx, "cannot read what telegram sent", "channel_id", channel.String())

		return nil //nolint:nilerr // It is logged, without what it quotes.
	}

	return l.accept(ctx, &update)
}

// over says whether the listener has ended.
func (l *listener) over() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// replace tells the listener to stop for good.
func (l *listener) replace() {
	l.mu.Lock()
	l.replaced = true
	l.mu.Unlock()

	l.stop()
}

// update takes over what can change while it listens, such as the chat.
func (l *listener) update(cfg config, desk ports.AlertDesk) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.cfg, l.desk = cfg, desk
}

func (l *listener) current() (config, ports.AlertDesk) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.cfg, l.desk
}

// hidden is an error without credentials.
func (l *listener) hidden(err error) error {
	return errors.New(domain.CleanReason(hide(err.Error(), l.token, webhookToken(l.token, l.id))))
}

func (l *listener) warn(ctx context.Context, message string, err error) {
	l.owner.log.Warn(ctx, message, "channel_id", l.id.String(), logging.Err(l.hidden(err)))
}

// tell tells the desk why it cannot listen, or with nil that it can, unless it knows.
func (l *listener) tell(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}

	reason := ""
	if err != nil {
		reason = l.hidden(err).Error()
	}

	l.mu.Lock()
	known, desk := l.trouble != nil && *l.trouble == reason, l.desk
	l.trouble = &reason
	l.mu.Unlock()

	if known {
		return
	}

	if err != nil {
		l.warn(ctx, "cannot listen on a channel", err)
	}

	if err := ports.Guarded(ID, func() { desk.Trouble(ctx, l.id, reason) }); err != nil {
		l.warn(ctx, "cannot note why a channel does not listen", err)
	}
}

// run listens until the context ends.
func (l *listener) run(ctx context.Context) {
	if l.problem != "" {
		l.tell(ctx, errors.New(l.problem))

		return
	}

	if l.mode == modeWebhook {
		l.takeCalls(ctx)

		return
	}

	for l.retry(ctx, func() error { return l.owner.dropWebhook(ctx, l.token) }) {
		l.poll(ctx)

		// It ends by itself only if the token was refused.
		if l.owner.opts.sleep(ctx, l.owner.opts.firstRetry) != nil {
			return
		}
	}
}

// retry does something until it works, and says whether it did before the context ended.
func (l *listener) retry(ctx context.Context, do func() error) bool {
	for pause := l.owner.opts.firstRetry; ; pause = min(2*pause, lastRetry) {
		err := do()
		if err == nil {
			l.tell(ctx, nil)

			return true
		}

		if ctx.Err() != nil {
			return false
		}

		l.tell(ctx, err)

		length := pause

		var limited *domain.RateLimitError
		if errors.As(err, &limited) {
			length = max(length, limited.RetryAfter)
		}

		if l.owner.opts.sleep(ctx, length) != nil {
			return false
		}
	}
}

// dropWebhook tells Telegram not to call. What was not taken yet is kept.
func (c *Channel) dropWebhook(ctx context.Context, token string) error {
	return c.call(ctx, token, "", func(ctx context.Context, client *bot.Bot) error {
		_, err := client.DeleteWebhook(ctx, &bot.DeleteWebhookParams{})

		return err
	})
}

// poll asks for updates until the context ends or the token is refused.
func (l *listener) poll(ctx context.Context) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	through := &caller{http: l.owner.polls, answered: func(ctx context.Context) { l.tell(ctx, nil) }}

	client, err := l.owner.client(l.token, through,
		bot.WithAllowedUpdates(updateKinds),
		// One after the other, or a chat that mutes and then does not would be muted in the end.
		bot.WithNotAsyncHandlers(),
		bot.WithDefaultHandler(func(ctx context.Context, _ *bot.Bot, update *models.Update) { l.handle(ctx, update) }),
		bot.WithErrorsHandler(func(err error) {
			if strings.HasPrefix(err.Error(), "error decode update") {
				// The error quotes what somebody wrote.
				l.owner.log.Warn(ctx, "cannot read what telegram sent", "channel_id", l.id.String())

				return
			}

			l.tell(ctx, explain(err, l.token))

			if errors.Is(err, bot.ErrorUnauthorized) || errors.Is(err, bot.ErrorNotFound) {
				stop()
			}
		}),
	)
	if err != nil {
		l.tell(ctx, err)

		return
	}

	client.Start(ctx)
}

// takeCalls has Telegram call until the context ends.
func (l *listener) takeCalls(ctx context.Context) {
	var working sync.WaitGroup

	// Telegram may know where to call from before.
	working.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case update := <-l.waiting:
				l.handle(ctx, update)
			}
		}
	})

	var uncertain bool

	set := l.retry(ctx, func() error {
		uncertain = true

		err := l.owner.call(ctx, l.token, "", func(ctx context.Context, client *bot.Bot) error {
			_, err := client.SetWebhook(ctx, &bot.SetWebhookParams{
				URL:            l.owner.opts.PublicURL + webhookPath + l.id.String(),
				AllowedUpdates: updateKinds,
				SecretToken:    webhookToken(l.token, l.id),
				// With more than one at a time, the order would be lost.
				MaxConnections: 1,
			})

			return err
		})
		if err == nil || ctx.Err() == nil {
			uncertain = false
		}

		return err
	})

	<-ctx.Done()

	working.Wait()

	l.mu.Lock()
	replaced := l.replaced
	l.mu.Unlock()

	if (set || uncertain) && replaced {
		l.farewell(ctx)
	}
}

// farewell keeps Telegram from calling a channel that is not there any more. If that fails, the calls
// lead nowhere.
func (l *listener) farewell(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), farewellTimeout)
	defer cancel()

	go func() {
		select {
		case <-l.owner.closing:
			cancel()
		case <-ctx.Done():
		}
	}()

	if err := l.owner.dropWebhook(ctx, l.token); err != nil {
		l.warn(ctx, "cannot remove a webhook", err)
	}
}

// accept puts an update that Telegram called with in line. It waits for no more than room.
func (l *listener) accept(ctx context.Context, update *models.Update) error {
	if l.ctx.Err() != nil {
		return domain.ErrNotFound
	}

	timer := time.NewTimer(roomTimeout)
	defer timer.Stop()

	select {
	case l.waiting <- update:
		return nil
	case <-timer.C:
		return &domain.RateLimitError{RetryAfter: busyRetry}
	case <-l.ctx.Done():
		return domain.ErrNotFound
	case <-ctx.Done():
		return fmt.Errorf("take an update: %w", ctx.Err())
	}
}
