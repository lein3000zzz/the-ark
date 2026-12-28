package alerts

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	hoursOfDay = 24
)

// source is what a rule looks at: a bookmark or a connector.
type source struct {
	kind domain.SourceKind
	id   uuid.UUID
	name string
	// connector is the kind of a connector, or empty.
	connector domain.ConnectorKind
	// place says what kind of thing it is, such as Proxmox VE.
	place    string
	interval time.Duration
	// watched says whether it is polled at all.
	watched bool
	// absent says that it is to be watched, but that its plugin does not run right now. What is known of it
	// stays as it is until then.
	absent bool
	// down says whether it did not answer when it was last asked.
	down bool
	// heardAt is when there was last a snapshot, or zero if that is not known here.
	heardAt   time.Time
	changedAt time.Time
}

func (s source) about(rule domain.AlertRule) bool { return rule.About(s.kind, s.id, s.connector) }

// where is the place of an entity of the source, or of the source itself.
func (s source) where(entity string) string {
	if entity == "" || s.name == "" {
		return s.place
	}

	return s.place + " · " + s.name
}

// readings is what a rule sees in a snapshot. Of a source that did not answer, there are no signals but
// that it is not up.
func readings(rule domain.AlertRule, snapshot domain.Snapshot, reason string, signals []domain.Signal) []reading {
	if rule.SignalKey == "" {
		seen := reading{verdict: good, reason: reason}
		if rule.Type == domain.RuleStatus && slices.Contains(rule.BadStatuses(), snapshot.Status) {
			seen.verdict = bad
		}

		return []reading{seen}
	}

	var found []reading

	for _, signal := range signals {
		if signal.Key != rule.SignalKey || !rule.AboutEntity(signal.Entity, signal.EntityLabel) {
			continue
		}

		if seen, ok := judge(rule, signal, snapshot.RecordedAt); ok {
			if rule.Type == domain.RuleStatus || rule.Type == domain.RuleAssertion {
				seen.reason = reason
			}

			found = append(found, seen)
		}
	}

	return found
}

// judge says what a rule makes of a signal. It is not ok if the rule cannot make anything of one of that
// kind.
func judge(rule domain.AlertRule, signal domain.Signal, at time.Time) (seen reading, ok bool) {
	value := signal.Value
	seen = reading{entity: signal.Entity, label: signal.EntityLabel, value: &value, signal: &signal}

	switch rule.Type {
	case domain.RuleNoData:
		// That it is there is all there is to know.
		return seen, true
	case domain.RuleStatus, domain.RuleAssertion:
		if signal.Value == 0 {
			seen.verdict = bad
		}

		return seen, signal.Kind == domain.SignalState
	case domain.RuleThreshold:
		seen.verdict = compare(rule.Config, signal.Value)

		return seen, signal.Kind == domain.SignalNumeric
	case domain.RuleExpiry:
		if signal.Kind != domain.SignalExpiry || signal.Timestamp == nil {
			return seen, false
		}

		// What the plugin says counts from now, which is wrong for an old snapshot.
		return expiry(rule, seen, signal.Timestamp.Sub(at).Hours()/hoursOfDay), true
	case domain.RuleArkEvent:
		return seen, false
	default:
		return seen, false
	}
}

func compare(config domain.AlertRuleConfig, value float64) verdict {
	switch {
	case config.FireValue == nil:
		return good
	case config.Op.Holds(value, *config.FireValue):
		return bad
	case config.ClearValue == nil || *config.ClearValue == *config.FireValue:
		return good
	case config.Op.Rising() && value < *config.ClearValue, !config.Op.Rising() && value > *config.ClearValue:
		return good
	default:
		return between
	}
}

func expiry(rule domain.AlertRule, seen reading, days float64) reading {
	seen.value, seen.verdict, seen.milestone = &days, good, 0

	if seen.signal != nil {
		// For the time when nothing but the state is known.
		seen.reason = seen.signal.Label
	}

	if days < float64(rule.ExpiryDays()) {
		seen.verdict, seen.milestone = bad, milestone(rule.ExpiryDays(), days)
	}

	return seen
}

// milestone is the last one that was reached with some days left. The first is when the rule fires.
func milestone(first int, days float64) int {
	reached := first

	for _, one := range domain.ExpiryMilestones {
		if one < reached && days <= float64(one) {
			reached = one
		}
	}

	return reached
}

// texts is what to say about something.
type texts struct {
	title  string
	detail string
}

// describe says what is the matter, or that it is over.
func describe(rule domain.AlertRule, from source, seen reading, over bool) texts {
	subject := cmp.Or(seen.label, seen.entity, from.name)
	said := texts{detail: seen.reason}

	pick := func(matter, end string) {
		if said.title = matter; over {
			said.title, said.detail = end, ""
		}
	}

	switch rule.Type {
	case domain.RuleNoData:
		pick("No data from "+subject, subject+" sends data again")
	case domain.RuleAssertion:
		pick(subject+" does not answer as expected", subject+" answers as expected again")
	case domain.RuleThreshold:
		value := number(seen)
		pick(fmt.Sprintf("%s: %s at %s", subject, signalLabel(rule, seen), value),
			fmt.Sprintf("%s: %s back to %s", subject, signalLabel(rule, seen), value))
	case domain.RuleExpiry:
		said.detail = ""
		pick(subject+": "+ends(signalLabel(rule, seen), seen.value), subject+": renewed, "+left(seen.value))
	case domain.RuleStatus, domain.RuleArkEvent:
		pick(notWell(rule, seen, subject))
	default:
	}

	return said
}

// notWell says that something is not as it should be, and that it is again.
func notWell(rule domain.AlertRule, seen reading, subject string) (matter, end string) {
	if seen.signal == nil || seen.signal.Key == domain.SignalUp {
		if slices.Contains(rule.BadStatuses(), domain.StatusDegraded) {
			return subject + " is not well", subject + " is well again"
		}

		return subject + " is down", subject + " is back"
	}

	key := seen.signal.Key

	switch {
	case strings.HasSuffix(key, "online"):
		return subject + " is offline", subject + " is back"
	case strings.HasSuffix(key, "running"):
		return subject + " is not running", subject + " is running again"
	case strings.HasSuffix(key, "available"):
		return subject + " is not available", subject + " is available again"
	default:
		return fmt.Sprintf("%s: not so: %s", subject, signalLabel(rule, seen)), fmt.Sprintf("%s: %s again", subject, signalLabel(rule, seen))
	}
}

func signalLabel(rule domain.AlertRule, seen reading) string {
	if seen.signal != nil && seen.signal.Label != "" {
		return seen.signal.Label
	}

	return rule.SignalKey
}

func number(seen reading) string {
	if seen.value == nil {
		return "nothing"
	}

	text := strconv.FormatFloat(math.Round(*seen.value*100)/100, 'f', -1, 64)
	if seen.signal != nil && seen.signal.Unit != "" {
		text += " " + seen.signal.Unit
	}

	return text
}

// ends turns a label such as Certificate expires into when that is.
func ends(label string, days *float64) string {
	if days == nil {
		return label + " soon"
	}

	if *days < 0 {
		return fmt.Sprintf("%s %s ago", strings.Replace(label, "expires", "expired", 1), count(-*days))
	}

	return fmt.Sprintf("%s in %s", label, count(*days))
}

func left(days *float64) string {
	if days == nil {
		return "some time left"
	}

	return count(*days) + " left"
}

// count writes a number of days, and hours when there is less than one.
func count(days float64) string {
	whole, unit := int(days), "day"
	if whole == 0 {
		whole, unit = int(days*hoursOfDay), "hour"
	}

	if whole != 1 {
		unit += "s"
	}

	return fmt.Sprintf("%d %s", whole, unit)
}

// span writes how long something took, such as 14 min.
func span(length time.Duration) string {
	switch {
	case length < time.Minute:
		return fmt.Sprintf("%d s", max(int(length.Seconds()), 0))
	case length < 2*time.Hour:
		return fmt.Sprintf("%d min", int(length.Minutes()))
	default:
		return fmt.Sprintf("%d h", int(length.Hours()))
	}
}
