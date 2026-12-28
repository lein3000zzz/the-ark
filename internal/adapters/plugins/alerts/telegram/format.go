package telegram

import (
	"fmt"
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// maxText stays below the 4096 that Telegram takes. It counts the tags too, which Telegram does not.
	maxText = 3600
	// maxLines is how many incidents or sources one message lists.
	maxLines = 25

	maxTitle  = 200
	maxPlace  = 120
	maxDetail = 500

	iconCritical = "🔴"
	iconWarning  = "🟠"
	iconOver     = "🟢"
	iconEvent    = "🔔"
	iconUnknown  = "⚪"
	iconMuted    = "🔕"
	iconQuiet    = "🌙"

	muteHour      = "mute:1h:"
	muteRecovered = "mute:rec:"
	// settledData is what a button sends that only says how it is.
	settledData = "settled"
)

// clip puts a text on one line, and cuts what is too long.
func clip(text string, longest int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}

		return r
	}, strings.ToValidUTF8(text, ""))

	letters := []rune(strings.Join(strings.Fields(text), " "))
	if len(letters) > longest {
		return string(letters[:longest-1]) + "…"
	}

	return string(letters)
}

// escaped is clip for a text that goes into HTML. It is cut before, so that no entity is.
func escaped(text string, longest int) string { return html.EscapeString(clip(text, longest)) }

func bold(text string) string { return "<b>" + text + "</b>" }

// page puts whole lines together for as long as they fit.
type page struct {
	lines []string
	size  int
}

// add says whether there was room for a line of HTML.
func (p *page) add(line string) bool {
	// Telegram counts as UTF-16 does.
	size := len(utf16.Encode([]rune(line))) + 1
	if p.size+size > maxText {
		return false
	}

	p.lines = append(p.lines, line)
	p.size += size

	return true
}

// list adds as many lines as there is room for, and says how many there would be.
func (p *page) list(lines []string) {
	for i, line := range lines {
		if i == maxLines || !p.add(line) {
			p.lines = append(p.lines, fmt.Sprintf("and %d more", len(lines)-i))

			return
		}
	}
}

func (p *page) String() string { return strings.Join(p.lines, "\n") }

// lasting writes a length of time as people say it, or nothing if it is none.
func lasting(length time.Duration) string {
	minutes := int(length / time.Minute)

	switch {
	case length < time.Second:
		return ""
	case minutes < 1:
		return fmt.Sprintf("%d s", int(length/time.Second))
	case minutes < 60:
		return fmt.Sprintf("%d min", minutes)
	case minutes < 24*60:
		return joined(minutes/60, "h", minutes%60, "min")
	default:
		return joined(minutes/(24*60), "d", minutes/60%24, "h")
	}
}

func joined(large int, largeUnit string, small int, smallUnit string) string {
	if small == 0 {
		return fmt.Sprintf("%d %s", large, largeUnit)
	}

	return fmt.Sprintf("%d %s %d %s", large, largeUnit, small, smallUnit)
}

// after puts a word before a length of time, unless there is none.
func after(word string, length time.Duration) string {
	if text := lasting(length); text != "" {
		return word + " " + text
	}

	return ""
}

func severityIcon(severity domain.AlertSeverity) string {
	if severity == domain.SeverityCritical {
		return iconCritical
	}

	return iconWarning
}

// facts joins what there is to say with dots. What is empty is left out.
func facts(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " · ")
}

// over says whether an item is about something that has ended.
func over(item domain.AlertItem) bool {
	return item.Event == domain.AlertResolve || (item.ResolvedAt != nil && !item.Instant)
}

func icon(item domain.AlertItem) string {
	switch {
	case over(item):
		return iconOver
	case item.Instant && item.Severity != domain.SeverityCritical:
		return iconEvent
	default:
		return severityIcon(item.Severity)
	}
}

// lasted is how long an item went on, or has so far.
func lasted(item domain.AlertItem, now time.Time) time.Duration {
	if item.StartedAt.IsZero() {
		return 0
	}

	if item.ResolvedAt != nil {
		return item.ResolvedAt.Sub(item.StartedAt)
	}

	return now.Sub(item.StartedAt)
}

// since says how long an item has gone on.
func since(item domain.AlertItem, now time.Time) string {
	if item.Instant {
		return ""
	}

	return after("for", lasted(item, now))
}

// format writes a message as HTML.
func format(message domain.AlertMessage, now time.Time) string {
	if !message.At.IsZero() {
		now = message.At
	}

	switch {
	case message.Event == domain.AlertTest || len(message.Items) == 0:
		return formatPlain(message)
	case message.Event == domain.AlertDigest:
		return formatDigest(message.Items, now)
	case len(message.Items) == 1:
		return formatOne(message.Event, message.Items[0], now)
	default:
		return formatSeveral(message, now)
	}
}

func formatPlain(message domain.AlertMessage) string {
	var text page

	text.add(iconEvent + " " + bold(escaped(message.Title, maxTitle)))

	var lines []string

	for line := range strings.Lines(message.Text) {
		if line := escaped(line, maxDetail); line != "" {
			lines = append(lines, line)
		}
	}

	text.list(lines)

	return text.String()
}

func formatOne(event domain.AlertEvent, item domain.AlertItem, now time.Time) string {
	headline := icon(item) + " " + bold(escaped(item.Title, maxTitle))

	if event == domain.AlertResolve || over(item) {
		if length := after("after", lasted(item, now)); length != "" {
			headline += ", " + length
		}

		return headline
	}

	if event == domain.AlertRenotify {
		headline += ", still"
	}

	var text page

	text.add(headline)

	for _, line := range []string{facts(escaped(item.Place, maxPlace), since(item, now)), escaped(item.Detail, maxDetail)} {
		if line != "" {
			text.add(line)
		}
	}

	return text.String()
}

func formatSeveral(message domain.AlertMessage, now time.Time) string {
	var (
		text     page
		items    = message.Items
		headline = fmt.Sprintf("%s %s", severityIcon(message.Severity), bold(counted(len(items))))
		instant  = !slices.ContainsFunc(items, func(item domain.AlertItem) bool { return !item.Instant })
	)

	switch {
	case message.Event == domain.AlertResolve:
		headline = fmt.Sprintf("%s %s", iconOver, bold(fmt.Sprintf("%d alerts are over", len(items))))
	case message.Event == domain.AlertRenotify:
		headline += ", still"
	case instant && message.Severity != domain.SeverityCritical:
		headline = fmt.Sprintf("%s %s", iconEvent, bold(counted(len(items))))
	}

	text.add(headline)

	// What is the same for all of them is said once.
	place := items[0].Place
	shared := !slices.ContainsFunc(items, func(item domain.AlertItem) bool { return item.Place != place })

	if shared && place != "" {
		text.add(escaped(place, maxPlace))
	}

	lines := make([]string, 0, len(items))

	for _, item := range items {
		if shared {
			item.Place = ""
		}

		lines = append(lines, line(message.Event, item, now))
	}

	text.add("")
	text.list(lines)

	return text.String()
}

// line is one of several items.
func line(event domain.AlertEvent, item domain.AlertItem, now time.Time) string {
	title, place := icon(item)+" "+escaped(item.Title, maxTitle), escaped(item.Place, maxPlace)

	if event == domain.AlertResolve || over(item) {
		if length := after("after", lasted(item, now)); length != "" {
			title += ", " + length
		}

		return facts(title, place)
	}

	return facts(title, place, since(item, now))
}

func formatDigest(items []domain.AlertItem, now time.Time) string {
	var text page

	text.add(iconQuiet + " " + bold("While it was quiet"))
	text.add("")

	lines := make([]string, 0, len(items))

	for _, item := range items {
		// Its title says already that it is over if it is about that.
		if !over(item) || item.Event == domain.AlertResolve {
			lines = append(lines, line(domain.AlertDigest, item, now))

			continue
		}

		state := "over"
		if length := after("after", lasted(item, now)); length != "" {
			state += " " + length
		}

		lines = append(lines, facts(iconOver+" "+escaped(item.Title, maxTitle), escaped(item.Place, maxPlace), state))
	}

	text.list(lines)

	return text.String()
}

// buttons are what can be done with a message.
func buttons(message domain.AlertMessage) [][]models.InlineKeyboardButton {
	var rows [][]models.InlineKeyboardButton

	mutable := message.Event == domain.AlertFire || message.Event == domain.AlertRenotify
	if mutable {
		// What only happened does not go on, so there is nothing to mute until it is over. The others in the
		// message are muted along with the one that is named.
		at := slices.IndexFunc(message.Items, func(item domain.AlertItem) bool { return !item.Instant && item.IncidentID != uuid.Nil })
		if at >= 0 {
			incident := message.Items[at].IncidentID.String()
			rows = append(rows, []models.InlineKeyboardButton{
				{Text: "Mute 1h", CallbackData: muteHour + incident},
				{Text: "Until recovered", CallbackData: muteRecovered + incident},
			})
		}
	}

	if (mutable || message.Event == domain.AlertDigest) && opens(message.URL) {
		rows = append(rows, []models.InlineKeyboardButton{{Text: "Open", URL: message.URL}})
	}

	return rows
}

// opens says whether Telegram takes an address for a button. If not, it would refuse all of the message.
func opens(address string) bool {
	parsed, err := url.Parse(address)

	if err != nil || !strings.HasPrefix(address, "https://") {
		return false
	}

	// Telegram takes only hosts that look like those of the internet.
	host := parsed.Hostname()

	return strings.Contains(strings.Trim(host, "."), ".") || strings.Contains(host, ":")
}

// firstMessage is the number of the message that said that the items began, or 0 if there is no such one
// in the chat.
func firstMessage(items []domain.AlertItem, chat string) int {
	found := 0

	for _, item := range items {
		number, err := strconv.Atoi(item.Refs[refMessage])
		if err != nil || number <= 0 || item.Refs[refChat] != chat || (found != 0 && found != number) {
			return 0
		}

		found = number
	}

	return found
}
