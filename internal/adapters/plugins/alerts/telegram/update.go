package telegram

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	defaultMute = time.Hour
	day         = 24 * time.Hour

	maxName = 80
	// maxToast is how much Telegram shows for a button that was pressed.
	maxToast = 190

	untilFormat = "2 Jan 15:04 MST"

	helpText = "<b>What you can ask</b>\n" +
		"/status – how everything is doing\n" +
		"/alerts – what is wrong right now\n" +
		"/mute 1h – no alerts for a while, such as 30m, 8h or 2d\n" +
		"/unmute – alerts again\n" +
		"/help – this list"
	linkedText  = "✅ <b>This chat is linked</b>\nAlerts from The Ark come here from now on. /help says what you can ask."
	expiredText = "This link has expired or was used already. Make a new one in The Ark."
	failedText  = "That did not work. Try again in a moment."
	unknownText = "I do not know that one. /help says what you can ask."
	lengthText  = "Say for how long, from 1 minute to 30 days, such as /mute 30m, /mute 8h or /mute 2d."
)

var muteLength = regexp.MustCompile(`^(\d{1,5})([mhd])$`)

// handle works on one update, whoever it is from.
func (l *listener) handle(ctx context.Context, update *models.Update) {
	ctx, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()

	if err := ports.Guarded(ID, func() {
		switch {
		case update.Message != nil:
			l.message(ctx, update.Message)
		case update.CallbackQuery != nil:
			l.pressed(ctx, update.CallbackQuery)
		}
	}); err != nil {
		l.warn(ctx, "cannot handle a message", err)
	}
}

// private returns the number of a chat with one person, if it is that person who writes.
func private(chat models.Chat, from models.User) (string, bool) {
	return strconv.FormatInt(chat.ID, 10), chat.Type == models.ChatTypePrivate && chat.ID == from.ID && !from.IsBot
}

func (l *listener) message(ctx context.Context, message *models.Message) {
	if message.From == nil {
		return
	}

	chat, ok := private(message.Chat, *message.From)
	if !ok {
		return
	}

	cfg, desk := l.current()

	name, argument, ok := command(message.Text, cfg.BotUsername)
	if !ok {
		return
	}

	// Whoever has a code may link the chat. Everything else is for the one that is linked.
	if name == "start" && argument != "" {
		l.link(ctx, desk, chat, *message.From, argument)

		return
	}

	if cfg.ChatID == "" || chat != cfg.ChatID {
		return
	}

	l.reply(ctx, chat, l.answer(ctx, desk, name, argument))
}

// command takes a message apart. It is not ok if it is none, or one for another bot.
func command(text, botName string) (name, argument string, ok bool) {
	first, argument, _ := strings.Cut(strings.Join(strings.Fields(text), " "), " ")

	name, ok = strings.CutPrefix(first, "/")
	if !ok || name == "" {
		return "", "", false
	}

	name, addressee, named := strings.Cut(name, "@")
	if named && botName != "" && !strings.EqualFold(addressee, botName) {
		return "", "", false
	}

	return strings.ToLower(name), argument, true
}

func (l *listener) reply(ctx context.Context, chat, text string) {
	if _, err := l.owner.send(ctx, l.token, outgoing{chat: chat, text: text}); err != nil {
		l.warn(ctx, "cannot answer in a chat", err)
	}
}

// link spends a code. Nobody has a reason to try many of them, so whoever does is not answered.
func (l *listener) link(ctx context.Context, desk ports.AlertDesk, chat string, from models.User, code string) {
	if !l.owner.tries.allow(l.id.String() + "/" + chat) {
		return
	}

	err := domain.ErrNotFound
	if codePattern.MatchString(code) {
		err = desk.LinkChat(ctx, l.id, code, domain.AlertChat{ID: chat, Name: clip(cmp.Or(from.Username, from.FirstName), maxChatName)})
	}

	switch {
	case err == nil:
		l.reply(ctx, chat, linkedText)
	case errors.Is(err, domain.ErrNotFound):
		l.reply(ctx, chat, expiredText)
	default:
		l.warn(ctx, "cannot link a chat", err)
		l.reply(ctx, chat, failedText)
	}
}

// answer does what the linked chat asks for, which only ever looks or mutes, and says how it went.
func (l *listener) answer(ctx context.Context, desk ports.AlertDesk, name, argument string) string {
	var (
		text string
		err  error
	)

	switch name {
	case "status":
		text, err = l.status(ctx, desk)
	case "alerts":
		text, err = l.alerts(ctx, desk)
	case "mute":
		text, err = mute(ctx, desk, argument)
	case "unmute":
		text, err = iconEvent+" Alerts come again.", desk.UnmuteAll(ctx)
	case "start", "help":
		return helpText
	default:
		return unknownText
	}

	var invalid *domain.InvalidError

	switch {
	case errors.As(err, &invalid):
		return escaped(hide(invalid.Reason, l.token), maxDetail)
	case err != nil:
		l.warn(ctx, "cannot do what a chat asks for", err)

		return failedText
	default:
		return text
	}
}

func (l *listener) status(ctx context.Context, desk ports.AlertDesk) (string, error) {
	overview, err := desk.Overview(ctx)
	if err != nil {
		return "", err
	}

	var text page

	if overview.Firing == 0 {
		text.add(iconOver + " " + bold("No alerts"))
	} else {
		text.add(iconCritical + " " + bold(counted(overview.Firing)) + ", see /alerts")
	}

	if until := overview.MutedUntil; until != nil && until.After(l.owner.opts.now()) {
		text.add(iconMuted + " Everything is muted until " + html.EscapeString(until.Format(untilFormat)))
	}

	for _, group := range []struct {
		title   string
		sources []domain.SourceSummary
	}{{"Connectors", overview.Connectors}, {"Bookmarks", overview.Bookmarks}} {
		if len(group.sources) == 0 {
			continue
		}

		text.add("")
		text.add(bold(group.title))
		text.list(sources(group.sources))
	}

	return text.String(), nil
}

// sources writes a line for each, with those that are worst first, should there not be room for all.
func sources(all []domain.SourceSummary) []string {
	ranks := []domain.Status{domain.StatusError, domain.StatusDegraded, domain.StatusUnknown, domain.StatusOK}
	icons := map[domain.Status]string{
		domain.StatusError: iconCritical, domain.StatusDegraded: iconWarning, domain.StatusOK: iconOver,
	}

	sorted := slices.SortedStableFunc(slices.Values(all), func(a, b domain.SourceSummary) int {
		return cmp.Compare(slices.Index(ranks, a.Status), slices.Index(ranks, b.Status))
	})

	lines := make([]string, 0, len(sorted))

	for _, source := range sorted {
		reason := ""
		if source.Status != domain.StatusOK {
			reason = escaped(source.Reason, maxTitle)
		}

		lines = append(lines, facts(cmp.Or(icons[source.Status], iconUnknown)+" "+escaped(source.Name, maxName), reason))
	}

	return lines
}

func (l *listener) alerts(ctx context.Context, desk ports.AlertDesk) (string, error) {
	firing, err := desk.Firing(ctx)
	if err != nil {
		return "", err
	}

	if len(firing) == 0 {
		return iconOver + " Nothing is wrong right now.", nil
	}

	now := l.owner.opts.now()
	lines := make([]string, 0, len(firing))

	for _, incident := range firing {
		source := incident.SourceName
		if strings.Contains(incident.Summary, source) {
			source = ""
		}

		lines = append(lines, facts(
			severityIcon(incident.Severity)+" "+escaped(cmp.Or(incident.Summary, incident.RuleName), maxTitle),
			escaped(source, maxName), after("for", now.Sub(incident.StartedAt)),
		))
	}

	var text page

	text.add(bold(counted(len(firing))))
	text.add("")
	text.list(lines)

	return text.String(), nil
}

func counted(alerts int) string {
	if alerts == 1 {
		return "1 alert"
	}

	return fmt.Sprintf("%d alerts", alerts)
}

func mute(ctx context.Context, desk ports.AlertDesk, argument string) (string, error) {
	length, ok := parseLength(argument)
	if !ok {
		return lengthText, nil
	}

	until, err := desk.MuteAll(ctx, length)
	if err != nil {
		return "", err
	}

	return iconMuted + " Everything is muted until " + bold(html.EscapeString(until.Format(untilFormat))) + ". /unmute ends that.", nil
}

// parseLength reads a length of time such as 30m, 8h or 2d.
func parseLength(text string) (time.Duration, bool) {
	if text == "" {
		return defaultMute, true
	}

	found := muteLength.FindStringSubmatch(strings.ToLower(text))
	if found == nil {
		return 0, false
	}

	number, err := strconv.Atoi(found[1])
	if err != nil {
		return 0, false
	}

	unit := map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": day}[found[2]]
	length := time.Duration(number) * unit

	return length, length >= time.Minute && length <= domain.MaxMute
}

// pressed works on a button below a message. That of anyone but the linked chat is not even answered.
func (l *listener) pressed(ctx context.Context, query *models.CallbackQuery) {
	var (
		chat   models.Chat
		number int
		keys   *models.InlineKeyboardMarkup
	)

	switch {
	case query.Message.Message != nil:
		chat, number, keys = query.Message.Message.Chat, query.Message.Message.ID, query.Message.Message.ReplyMarkup
	case query.Message.InaccessibleMessage != nil:
		chat, number = query.Message.InaccessibleMessage.Chat, query.Message.InaccessibleMessage.MessageID
	default:
		return
	}

	cfg, desk := l.current()

	if id, ok := private(chat, query.From); !ok || cfg.ChatID == "" || id != cfg.ChatID {
		return
	}

	toast, state := l.muteIncident(ctx, desk, query.Data, domain.AlertRefs{refChat: cfg.ChatID, refMessage: strconv.Itoa(number)})

	l.request(ctx, "", "cannot answer a button", func(ctx context.Context, client *bot.Bot) error {
		_, err := client.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{CallbackQueryID: query.ID, Text: clip(toast, maxToast)})

		return err
	})

	// What the buttons were is not known of a message that is too old.
	if state == "" || keys == nil {
		return
	}

	l.request(ctx, cfg.ChatID, "cannot change the buttons of a message", func(ctx context.Context, client *bot.Bot) error {
		_, err := client.EditMessageReplyMarkup(ctx, &bot.EditMessageReplyMarkupParams{
			ChatID: cfg.ChatID, MessageID: number, ReplyMarkup: &models.InlineKeyboardMarkup{InlineKeyboard: settled(keys, state)},
		})

		return err
	})
}

func (l *listener) request(ctx context.Context, chat, failure string, ask func(context.Context, *bot.Bot) error) {
	if err := l.owner.call(ctx, l.token, chat, ask); err != nil {
		l.warn(ctx, failure, err)
	}
}

// muteIncident does what a button asks for. It returns what to say about it, and what the button is to
// say from now on, which is empty if it stays as it is.
func (l *listener) muteIncident(
	ctx context.Context, desk ports.AlertDesk, data string, message domain.AlertRefs,
) (toast, state string) {
	if data == settledData {
		return "There is nothing more to do here.", ""
	}

	length, done := time.Hour, "Muted for 1 h"

	incident, ok := strings.CutPrefix(data, muteHour)
	if !ok {
		length, done = 0, "Muted until recovered"
		incident, ok = strings.CutPrefix(data, muteRecovered)
	}

	id, err := uuid.Parse(incident)
	if !ok || err != nil {
		return "This button does nothing any more.", ""
	}

	muted, err := desk.MuteIncident(ctx, l.id, id, message, length)

	var invalid *domain.InvalidError

	switch {
	case err == nil && muted > 1:
		return fmt.Sprintf("%s: %s", done, counted(muted)), iconMuted + " " + done
	case err == nil:
		return done, iconMuted + " " + done
	case errors.Is(err, domain.ErrNotFound):
		return "This is over already.", iconOver + " Over already"
	case errors.As(err, &invalid):
		return hide(invalid.Reason, l.token), ""
	default:
		l.warn(ctx, "cannot mute an alert", err)

		return failedText, ""
	}
}

// settled replaces the buttons that mute with one that says how it is, and keeps those that lead
// somewhere.
func settled(keys *models.InlineKeyboardMarkup, state string) [][]models.InlineKeyboardButton {
	rows := [][]models.InlineKeyboardButton{{{Text: state, CallbackData: settledData}}}

	for _, row := range keys.InlineKeyboard {
		for _, key := range row {
			if opens(key.URL) {
				rows = append(rows, []models.InlineKeyboardButton{{Text: key.Text, URL: key.URL}})
			}
		}
	}

	return rows
}
