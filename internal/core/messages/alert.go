package messages

import (
	"fmt"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// maxAlertSubject is what fits into a subject before it becomes a burden.
const maxAlertSubject = 150

const day = 24 * time.Hour

// alertBlock is one incident in the mail.
type alertBlock struct {
	Label string
	// Loud is for what is critical and goes on.
	Loud   bool
	Title  string
	Detail string
	Facts  []alertFact
}

type alertFact struct{ Name, Value string }

// Alert is the mail that tells of incidents. The prefix comes before the title in the subject, and may
// be empty.
func Alert(to, prefix string, message domain.AlertMessage) (ports.Mail, error) {
	blocks := make([]alertBlock, 0, len(message.Items))

	for _, item := range message.Items {
		blocks = append(blocks, blockOf(item, message.At))
	}

	return render(to, alertSubject(prefix, message.Title), "alert", map[string]any{
		"Title": domain.CleanReason(message.Title),
		"Lead":  alertLead(message.Event, len(blocks)),
		"Text":  strings.TrimSpace(message.Text),
		"Items": blocks,
		"URL":   message.URL,
	})
}

func alertSubject(prefix, title string) string {
	subject := domain.CleanReason(prefix + " " + title)

	if letters := []rune(subject); len(letters) > maxAlertSubject {
		return string(letters[:maxAlertSubject-1]) + "…"
	}

	return subject
}

// alertLead says what kind of message it is, which the titles of the incidents leave open.
func alertLead(event domain.AlertEvent, count int) string {
	one := count == 1

	switch {
	case event == domain.AlertResolve && one:
		return "This is over."
	case event == domain.AlertResolve:
		return "These are over."
	case event == domain.AlertRenotify && one:
		return "This still goes on."
	case event == domain.AlertRenotify:
		return "These still go on."
	case event == domain.AlertDigest:
		return "This was held back during quiet hours."
	case event == domain.AlertTest:
		return "This is a test. Nothing is wrong."
	default:
		return "This is what The Ark noticed."
	}
}

func blockOf(item domain.AlertItem, at time.Time) alertBlock {
	over := item.ResolvedAt != nil || item.Event == domain.AlertResolve

	block := alertBlock{
		Label:  "Warning",
		Loud:   item.Severity == domain.SeverityCritical && !over,
		Title:  domain.CleanReason(item.Title),
		Detail: strings.TrimSpace(item.Detail),
	}

	if item.Severity == domain.SeverityCritical {
		block.Label = "Critical"
	}

	if over && !item.Instant {
		block.Label += ", over"
	}

	add := func(name, value string) { block.Facts = append(block.Facts, alertFact{Name: name, Value: value}) }

	if place := domain.CleanReason(item.Place); place != "" {
		add("Where", place)
	}

	switch {
	case item.Instant:
		add("When", moment(item.StartedAt))
	case item.ResolvedAt != nil:
		add("Since", moment(item.StartedAt))
		add("Until", moment(*item.ResolvedAt))
		addLength(add, "Lasted", item.StartedAt, *item.ResolvedAt)
	default:
		add("Since", moment(item.StartedAt))

		if !over {
			addLength(add, "So far", item.StartedAt, at)
		}
	}

	return block
}

// addLength leaves it out if one of the times is not known.
func addLength(add func(name, value string), name string, from, to time.Time) {
	if !from.IsZero() && !to.IsZero() {
		add(name, length(to.Sub(from)))
	}
}

// length writes a duration with its two largest units, such as 2 h 5 min.
func length(d time.Duration) string {
	d = max(d, 0)

	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", d/time.Second)
	case d < time.Hour:
		return fmt.Sprintf("%d min", d/time.Minute)
	case d < day:
		return units(d/time.Hour, "h", d%time.Hour/time.Minute, "min")
	default:
		return units(d/day, "d", d%day/time.Hour, "h")
	}
}

func units(large time.Duration, largeUnit string, small time.Duration, smallUnit string) string {
	if small == 0 {
		return fmt.Sprintf("%d %s", large, largeUnit)
	}

	return fmt.Sprintf("%d %s %d %s", large, largeUnit, small, smallUnit)
}
