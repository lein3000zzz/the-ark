package telegram

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	maxAnswer = 8 * 1024 * 1024

	// longestWait is how long a message waits for its turn here. Beyond that, whoever sends it is told
	// when to come back.
	longestWait = 30 * time.Second
	// maxTurns is how often a message is sent when Telegram says that it was too many.
	maxTurns = 3
	// triesPerTurn is how many strangers can try a code in the time in which one of them can.
	triesPerTurn = 5
	// keptTurns is from how many chats on the limiter looks for those it can forget.
	keptTurns = 256
)

var (
	errToken    = errors.New("telegram does not accept the token of the bot (any more): enter a new one")
	errConflict = errors.New("another program reads the messages of this bot: make a bot of its own for The Ark")
	errTooMuch  = errors.New("it answered with too much")

	// otherRefusal is how the library writes an answer that it has no error of its own for.
	otherRefusal = regexp.MustCompile(`(?s)error response from telegram for method \S+, (\d+) (.*)$`)
)

// caller is the HTTP client of the library. It keeps an answer from being endless.
type caller struct {
	http *http.Client
	// answered is called when a question went well, unless it is nil.
	answered func(ctx context.Context)
}

// Do sends a request and reads all of the answer.
func (c *caller) Do(request *http.Request) (*http.Response, error) {
	response, err := c.http.Do(request) //nolint:gosec // G704: the address is that of the Bot API, from the options.
	if err != nil {
		return nil, err
	}

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer+1))
	_ = response.Body.Close()

	if err != nil {
		return nil, fmt.Errorf("the answer broke off: %w", err)
	}

	if len(raw) > maxAnswer {
		return nil, errTooMuch
	}

	response.Body = io.NopCloser(bytes.NewReader(raw))

	if c.answered != nil {
		var answer struct {
			OK bool `json:"ok"`
		}

		if json.Unmarshal(raw, &answer) == nil && answer.OK {
			c.answered(request.Context())
		}
	}

	return response, nil
}

// client returns a client of the library that does nothing by itself, and never logs.
func (c *Channel) client(token string, through *caller, more ...bot.Option) (*bot.Bot, error) {
	options := append([]bot.Option{
		bot.WithSkipGetMe(),
		bot.WithServerURL(c.opts.APIURL),
		bot.WithHTTPClient(pollTimeout, through),
		bot.WithErrorsHandler(func(error) {}),
		bot.WithDebugHandler(func(string, ...any) {}),
		bot.WithDefaultHandler(func(context.Context, *bot.Bot, *models.Update) {}),
	}, more...)

	client, err := bot.New(token, options...)
	if err != nil {
		return nil, explain(err, token)
	}

	return client, nil
}

// call asks the Bot API something, when it is the chat's turn. If that was still too often, it waits as
// long as Telegram asks for, within reason.
func (c *Channel) call(ctx context.Context, token, chat string, ask func(context.Context, *bot.Bot) error) error {
	client, err := c.client(token, c.calls)
	if err != nil {
		return err
	}

	// The same person can have chats with several bots. What is not a message only counts in all.
	turn, gap := strconv.FormatInt(client.ID(), 10), time.Duration(0)
	if chat != "" {
		turn, gap = turn+"/"+chat, c.opts.perChat
	}

	for try := 1; ; try++ {
		if err := c.turns.wait(ctx, turn, gap); err != nil {
			return err
		}

		err := explain(ask(ctx, client), token)

		var limited *domain.RateLimitError
		if !errors.As(err, &limited) {
			return err
		}

		c.turns.hold(turn, limited.RetryAfter)

		if try == maxTurns {
			return err
		}
	}
}

func (c *Channel) username(ctx context.Context, token string) (string, error) {
	var name string

	err := c.call(ctx, token, "", func(ctx context.Context, client *bot.Bot) error {
		me, err := client.GetMe(ctx)
		if err == nil {
			name = me.Username
		}

		return err
	})
	if err != nil {
		return "", err
	}

	if !usernamePattern.MatchString(name) {
		return "", errors.New("telegram did not say what the bot is called")
	}

	return name, nil
}

// outgoing is a message that is ready to be sent.
type outgoing struct {
	chat string
	// text is HTML as Telegram knows it.
	text    string
	replyTo int
	buttons [][]models.InlineKeyboardButton
}

// send returns the number of the message.
func (c *Channel) send(ctx context.Context, token string, message outgoing) (int, error) {
	params := &bot.SendMessageParams{
		ChatID: message.chat, Text: message.text, ParseMode: models.ParseModeHTML,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: bot.True()},
	}

	if message.replyTo != 0 {
		params.ReplyParameters = &models.ReplyParameters{MessageID: message.replyTo, AllowSendingWithoutReply: true}
	}

	if len(message.buttons) > 0 {
		params.ReplyMarkup = &models.InlineKeyboardMarkup{InlineKeyboard: message.buttons}
	}

	var number int

	err := c.call(ctx, token, message.chat, func(ctx context.Context, client *bot.Bot) error {
		sent, err := client.SendMessage(ctx, params)
		if err == nil {
			number = sent.ID
		}

		return err
	})

	// A button that leads somewhere must never cost the alert.
	if trimmed := withoutLinks(message.buttons); err != nil && len(trimmed) < len(message.buttons) && refusedButton(err) {
		message.buttons = trimmed

		return c.send(ctx, token, message)
	}

	return number, err
}

func refusedButton(err error) bool {
	var invalid *domain.InvalidError

	return errors.As(err, &invalid) && strings.Contains(strings.ToLower(invalid.Reason), "button")
}

// withoutLinks leaves out the rows that lead somewhere.
func withoutLinks(rows [][]models.InlineKeyboardButton) [][]models.InlineKeyboardButton {
	return slices.DeleteFunc(slices.Clone(rows), func(row []models.InlineKeyboardButton) bool {
		return slices.ContainsFunc(row, func(key models.InlineKeyboardButton) bool { return key.URL != "" })
	})
}

// hide takes the token out of a text, and whatever else is given.
func hide(text, token string, more ...string) string {
	_, key, _ := strings.Cut(token, ":")

	return rest.Hide(text, append([]string{token, url.QueryEscape(token), key}, more...))
}

// explain turns an error of the library into one that says what to do, and has no token in it. The
// library puts the token into addresses, and quotes answers.
func explain(err error, token string) error {
	if err == nil {
		return nil
	}

	reason := func(kind error) string {
		text := strings.TrimPrefix(strings.TrimPrefix(err.Error(), kind.Error()), ", ")

		return domain.CleanReason(hide(text, token))
	}

	var (
		tooMany *bot.TooManyRequestsError
		moved   *bot.MigrateError
	)

	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("ask telegram: %w", context.Canceled)
	case errors.As(err, &tooMany):
		return &domain.RateLimitError{RetryAfter: time.Duration(max(tooMany.RetryAfter, 1)) * time.Second}
	case errors.Is(err, bot.ErrorForbidden):
		return fmt.Errorf("%w: %s", domain.ErrChatGone, reason(bot.ErrorForbidden))
	case errors.As(err, &moved):
		return domain.Invalid("telegram refused: the chat has moved, link it again")
	case errors.Is(err, bot.ErrorBadRequest):
		text := reason(bot.ErrorBadRequest)
		if strings.Contains(strings.ToLower(text), "chat not found") {
			return fmt.Errorf("%w: %s", domain.ErrChatGone, text)
		}

		return domain.Invalid("telegram refused: %s", text)
	case errors.Is(err, bot.ErrorUnauthorized):
		return errToken
	case errors.Is(err, bot.ErrorConflict):
		return errConflict
	case errors.Is(err, bot.ErrorNotFound):
		return domain.Invalid("telegram knows no such bot: check the token")
	}

	if found := otherRefusal.FindStringSubmatch(err.Error()); found != nil {
		text := domain.CleanReason(hide(found[2], token))

		if code, codeErr := strconv.Atoi(found[1]); codeErr == nil && code >= http.StatusBadRequest && code < http.StatusInternalServerError {
			return domain.Invalid("telegram refused: %s", text)
		}

		return fmt.Errorf("telegram has trouble of its own: %s %s", found[1], text)
	}

	return unreachable(err, token)
}

// unreachable says why there was no answer to make sense of. The text is the same for the same cause, so
// it has no ports in it.
func unreachable(err error, token string) error {
	var (
		slow        net.Error
		name        *net.DNSError
		operation   *net.OpError
		certificate *tls.CertificateVerificationError
		syntax      *json.SyntaxError
		mismatch    *json.UnmarshalTypeError
		cause       = err
	)

	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &slow) && slow.Timeout():
		return errors.New("telegram did not answer in time")
	case errors.As(err, &name):
		return errors.New("cannot reach telegram: its name cannot be resolved")
	case errors.As(err, &syntax), errors.As(err, &mismatch), errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("telegram did not answer with what was expected")
	case errors.As(err, &certificate):
		cause = certificate.Err
	case errors.As(err, &operation):
		cause = operation.Err
	default:
		var failure *url.Error
		if errors.As(err, &failure) {
			cause = failure.Err
		}
	}

	return fmt.Errorf("cannot reach telegram: %s", domain.CleanReason(hide(cause.Error(), token)))
}

// limiter spaces out what is sent, to one chat and in all.
type limiter struct {
	now              func() time.Time
	sleep            func(ctx context.Context, length time.Duration) error
	perChat, overall time.Duration

	mu sync.Mutex
	// chats and all are when the next one may go out.
	chats map[string]time.Time
	all   time.Time
}

func newLimiter(opts Options, perChat, overall time.Duration) *limiter {
	return &limiter{now: opts.now, sleep: opts.sleep, perChat: perChat, overall: overall, chats: map[string]time.Time{}}
}

// wait returns when it is the chat's turn. The next one is after a gap.
func (l *limiter) wait(ctx context.Context, chat string, gap time.Duration) error {
	// First its own turn, so that a chat with a lot to say does not hold up the others.
	err := l.take(ctx, func(now time.Time) time.Time {
		l.forget(now)

		return latest(now, l.chats[chat])
	}, func(turn time.Time) { l.chats[chat] = turn.Add(gap) })
	if err != nil {
		return err
	}

	return l.take(ctx, func(now time.Time) time.Time { return latest(now, l.all) }, func(turn time.Time) { l.all = turn.Add(l.overall) })
}

// take finds the next turn, notes that it is taken, and waits for it. A turn that is too far away is
// left to someone else.
func (l *limiter) take(ctx context.Context, next func(now time.Time) time.Time, note func(turn time.Time)) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("wait to write to telegram: %w", err)
	}

	l.mu.Lock()
	now := l.now()
	turn := next(now)
	length := turn.Sub(now)

	end, ends := ctx.Deadline()
	if length > longestWait || (length > 0 && ends && time.Until(end) < length) {
		l.mu.Unlock()

		return &domain.RateLimitError{RetryAfter: length}
	}

	note(turn)
	l.mu.Unlock()

	if length <= 0 {
		return nil
	}

	if err := l.sleep(ctx, length); err != nil {
		return fmt.Errorf("wait to write to telegram: %w", err)
	}

	return nil
}

// allow is wait for what is better dropped than done later.
func (l *limiter) allow(chat string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.forget(now)

	if l.chats[chat].After(now) || l.all.After(now) {
		return false
	}

	l.chats[chat], l.all = now.Add(l.perChat), now.Add(l.overall)

	return true
}

// hold keeps a chat from being written to for a while.
func (l *limiter) hold(chat string, length time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.chats[chat] = latest(l.chats[chat], l.now().Add(length))
}

// forget drops the chats that can be written to at once. The caller has the lock.
func (l *limiter) forget(now time.Time) {
	if len(l.chats) < keptTurns {
		return
	}

	for chat, turn := range l.chats {
		if !turn.After(now) {
			delete(l.chats, chat)
		}
	}
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}
