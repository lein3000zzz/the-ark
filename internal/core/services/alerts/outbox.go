package alerts

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

const (
	maxPending = 5000
	// maxItems is how many alerts go into one message.
	maxItems = 100
	// maxNamed is how many of them the title names.
	maxNamed = 3

	sendTimeout = 45 * time.Second
	// lease is how long a message may be on its way before it counts as lost, as after a crash.
	lease = 2 * time.Minute
	// longestSleep is for what nobody wakes the outbox for, such as the end of the quiet hours.
	longestSleep = 30 * time.Second
	shortestWait = 50 * time.Millisecond
)

// backoff is how long to wait after each time that a message could not be sent. After the last one, it
// is given up.
var backoff = []time.Duration{
	30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour,
}

func (s *Service) sendRegularly(ctx context.Context) {
	var lanes sync.WaitGroup
	defer lanes.Wait()

	timer := time.NewTimer(0)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-timer.C:
		}

		wait, err := s.dispatch(ctx, &lanes)
		if err != nil && ctx.Err() == nil {
			s.log.Error(ctx, "cannot send alerts", logging.Err(err))
		}

		timer.Reset(wait)
	}
}

// batch is what goes to one channel in one message.
type batch struct {
	channel    domain.AlertChannel
	event      domain.AlertEvent
	deliveries []domain.AlertDelivery
}

// Dispatch sends what is due, waits until that is done, and returns when to look again.
func (s *Service) Dispatch(ctx context.Context) (time.Duration, error) {
	var lanes sync.WaitGroup

	wait, err := s.dispatch(ctx, &lanes)
	lanes.Wait()

	return wait, err
}

// dispatch begins to send what is due. Each channel has a lane of its own, so that one that takes its
// time does not hold up the others. Until that is done, nothing else is sent to it.
func (s *Service) dispatch(ctx context.Context, group *sync.WaitGroup) (time.Duration, error) {
	s.sending.Lock()
	defer s.sending.Unlock()

	batches, wait, err := s.claim(ctx)
	if err != nil {
		return wait, err
	}

	lanes := map[uuid.UUID][]batch{}
	for _, one := range batches {
		lanes[one.channel.ID] = append(lanes[one.channel.ID], one)
	}

	for id, lane := range lanes {
		s.busy[id] = true

		group.Go(func() {
			for _, one := range lane {
				s.send(ctx, one)
			}

			s.sending.Lock()
			delete(s.busy, id)
			s.sending.Unlock()

			// Something may have waited for this.
			poke(s.wake)
		})
	}

	return wait, nil
}

// claim takes what is due out of the outbox. It is on its way from then on, and nobody else takes it.
func (s *Service) claim(ctx context.Context) (batches []batch, wait time.Duration, err error) {
	wait = longestSleep

	// Mostly, there is nothing.
	waiting, err := s.store.PendingAlertDeliveries(ctx, 1)
	if err != nil || len(waiting) == 0 {
		return nil, wait, wrap("list deliveries", err)
	}

	err = s.locked(ctx, func(tx ports.Store) error {
		pending, err := tx.PendingAlertDeliveries(ctx, maxPending)
		if err != nil {
			return fmt.Errorf("list deliveries: %w", err)
		}

		channels, err := tx.AlertChannels(ctx)
		if err != nil {
			return fmt.Errorf("list channels: %w", err)
		}

		record, err := readSettings(ctx, tx.Setting)
		if err != nil {
			return err
		}

		now := s.now().UTC()
		quiet := record.quietHours().Cover(now)

		pending, stale, err := s.dropStale(ctx, tx, pending, quiet)
		if err != nil {
			return err
		}

		sorted := sortOut(pending, channels, now, quiet)
		batches, wait = sorted.batches, sorted.wait

		return wrap("store deliveries", tx.UpdateAlertDeliveries(ctx, append(stale, sorted.updates...)))
	})
	if err != nil {
		return nil, longestSleep, err
	}

	return batches, wait, nil
}

// dropStale returns what is still worth sending, the oldest first, and settles the rest: a reminder of
// something that is over by now, and the end of something that a channel was never told of. What goes to
// a channel that is busy is left for later.
func (s *Service) dropStale(
	ctx context.Context, tx ports.Store, pending []domain.AlertDelivery, quiet bool,
) (fresh, stale []domain.AlertDelivery, err error) {
	untold := untoldOf(pending)

	for _, delivery := range pending {
		if s.busy[delivery.ChannelID] {
			continue
		}

		reason := ""

		switch {
		case quiet && delivery.Severity != domain.SeverityCritical:
			// There is time to find out when it is sent.
		case delivery.Event == domain.AlertRenotify:
			reason, err = overAlready(ctx, tx, delivery)
		case delivery.Event == domain.AlertResolve && !untold[thingOf(delivery)]:
			reason, err = neverTold(ctx, tx, delivery)
		}

		if err != nil {
			return nil, nil, err
		}

		if reason == "" {
			fresh = append(fresh, delivery)

			continue
		}

		delivery.Status, delivery.LastError = domain.DeliveryFailed, reason
		stale = append(stale, delivery)
	}

	slices.SortStableFunc(fresh, func(a, b domain.AlertDelivery) int { return a.CreatedAt.Compare(b.CreatedAt) })

	return fresh, stale, nil
}

func overAlready(ctx context.Context, tx ports.Store, delivery domain.AlertDelivery) (reason string, err error) {
	incident, err := tx.AlertIncident(ctx, delivery.IncidentID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && incident.Status == domain.IncidentResolved) {
		return "it was over before this could be sent", nil
	}

	return "", wrap("read incident", err)
}

func neverTold(ctx context.Context, tx ports.Store, delivery domain.AlertDelivery) (reason string, err error) {
	about, err := tx.AlertDeliveriesOf(ctx, delivery.IncidentID)
	if err != nil {
		return "", fmt.Errorf("list deliveries: %w", err)
	}

	if slices.ContainsFunc(about, func(other domain.AlertDelivery) bool {
		return other.ChannelID == delivery.ChannelID && other.Event != domain.AlertResolve && other.Status == domain.DeliverySent
	}) {
		return "", nil
	}

	return "the channel was never told that it began", nil
}

// thing is an incident as one channel sees it.
type thing struct{ channel, incident uuid.UUID }

func thingOf(delivery domain.AlertDelivery) thing {
	return thing{channel: delivery.ChannelID, incident: delivery.IncidentID}
}

// untoldOf are the incidents that a channel is still to be told of.
func untoldOf(pending []domain.AlertDelivery) map[thing]bool {
	untold := map[thing]bool{}

	for _, delivery := range pending {
		if delivery.Event == domain.AlertFire {
			untold[thingOf(delivery)] = true
		}
	}

	return untold
}

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w", what, err)
}

type sorting struct {
	batches []batch
	updates []domain.AlertDelivery
	wait    time.Duration
}

type lane struct {
	channel uuid.UUID
	group   string
}

// sortOut decides what is sent now, and in which messages. What belongs together goes out as soon as the
// first of it is due.
func sortOut(pending []domain.AlertDelivery, channels []domain.AlertChannel, now time.Time, quiet bool) sorting {
	var (
		result = sorting{wait: longestSleep}
		order  []lane
		groups = map[lane][]domain.AlertDelivery{}
		untold = untoldOf(pending)
	)

	for _, delivery := range pending {
		on := slices.ContainsFunc(channels, func(channel domain.AlertChannel) bool { return channel.ID == delivery.ChannelID && channel.Enabled })

		switch {
		case !on:
			delivery.Status, delivery.LastError = domain.DeliveryFailed, "the channel is turned off"
			result.updates = append(result.updates, delivery)

			continue
		case quiet && delivery.Severity != domain.SeverityCritical:
			if delivery.GroupKey != domain.GroupDigest {
				delivery.GroupKey = domain.GroupDigest
				result.updates = append(result.updates, delivery)
			}

			continue
		case delivery.GroupKey != domain.GroupDigest && delivery.Event != domain.AlertFire && untold[thingOf(delivery)]:
			// Nobody is told that something is over before they are told that it began.
			continue
		}

		key := lane{channel: delivery.ChannelID, group: delivery.GroupKey}
		if groups[key] == nil {
			order = append(order, key)
		}

		groups[key] = append(groups[key], delivery)
	}

	for _, key := range order {
		var (
			taken []domain.AlertDelivery
			first time.Duration = -1
		)

		for _, delivery := range groups[key] {
			until := delivery.NextAttemptAt.Sub(now)
			if key.group == domain.GroupDigest && delivery.Attempts == 0 {
				until = 0
			}

			if first < 0 || until < first {
				first = max(until, 0)
			}

			// What was tried before waits for its own turn.
			if (until <= 0 || delivery.Attempts == 0) && len(taken) < maxItems {
				taken = append(taken, delivery)
			}
		}

		if first > 0 {
			result.wait = min(result.wait, max(first, shortestWait))

			continue
		}

		for i := range taken {
			taken[i].Attempts++
			taken[i].NextAttemptAt = now.Add(lease)
		}

		result.updates = append(result.updates, taken...)
		result.batches = append(result.batches, newBatch(channels, key, taken))
	}

	return result
}

func newBatch(channels []domain.AlertChannel, key lane, deliveries []domain.AlertDelivery) batch {
	at := slices.IndexFunc(channels, func(channel domain.AlertChannel) bool { return channel.ID == key.channel })
	one := batch{channel: channels[at], event: deliveries[0].Event, deliveries: deliveries}

	if key.group == domain.GroupDigest {
		one.event = domain.AlertDigest
	}

	return one
}

// send sends one message and notes how that went.
func (s *Service) send(ctx context.Context, one batch) {
	refs, err := s.deliver(ctx, one)

	// What was sent has to be noted, also when the server is ending.
	stopping := err != nil && ctx.Err() != nil

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()

	now := s.now().UTC()

	for i := range one.deliveries {
		note(&one.deliveries[i], now, err, stopping)
	}

	if noteErr := s.noteSent(ctx, one, refs, now, err, stopping); noteErr != nil {
		s.log.Error(ctx, "cannot note how an alert was sent", "channel_id", one.channel.ID.String(), logging.Err(noteErr))
	}

	if err != nil && !stopping {
		s.log.Warn(ctx, "cannot send an alert", "channel_id", one.channel.ID.String(), "kind", one.channel.Kind, logging.Err(err))
	}
}

// note writes how a delivery went into it.
func note(delivery *domain.AlertDelivery, now time.Time, err error, stopping bool) {
	var (
		useless *domain.InvalidError
		limited *domain.RateLimitError
	)

	switch {
	case err == nil:
		delivery.Status, delivery.SentAt, delivery.LastError = domain.DeliverySent, &now, ""

		return
	case stopping:
		delivery.Attempts--
		delivery.NextAttemptAt = now

		return
	}

	delivery.LastError = domain.CleanReason(err.Error())

	switch {
	case errors.As(err, &useless), errors.Is(err, domain.ErrChatGone):
		delivery.Status = domain.DeliveryFailed
	case delivery.Attempts > len(backoff):
		delivery.Status = domain.DeliveryDead
	case errors.As(err, &limited):
		delivery.NextAttemptAt = now.Add(max(limited.RetryAfter, time.Second))
	default:
		delivery.NextAttemptAt = now.Add(backoff[max(delivery.Attempts-1, 0)])
	}
}

func (s *Service) noteSent(
	ctx context.Context, one batch, refs domain.AlertRefs, now time.Time, sendErr error, stopping bool,
) error {
	if err := s.store.UpdateAlertDeliveries(ctx, one.deliveries); err != nil {
		return fmt.Errorf("store deliveries: %w", err)
	}

	if stopping {
		return nil
	}

	if sendErr != nil {
		return s.troubled(ctx, one.channel, sendErr)
	}

	if len(refs) > 0 && one.event != domain.AlertResolve {
		for _, delivery := range one.deliveries {
			if err := s.noteMessage(ctx, delivery.IncidentID, one.channel.ID, refs); err != nil {
				return err
			}
		}
	}

	if err := s.store.NoteAlertChannel(ctx, one.channel.ID, "", &now); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return fmt.Errorf("store channel: %w", err)
	}

	s.changed()

	return nil
}

// noteMessage adds a message to those that an incident was in. What the channel said about the first one
// stays, as that is what an answer refers to. Only one message goes to a channel at a time.
func (s *Service) noteMessage(ctx context.Context, id, channel uuid.UUID, refs domain.AlertRefs) error {
	incident, err := s.store.AlertIncident(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read incident: %w", err)
	}

	err = s.store.SetAlertRefs(ctx, id, channel, withMessage(incident.Refs[channel.String()], refs))
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return fmt.Errorf("store what the channel said: %w", err)
	}

	return nil
}

// refMessages has all the messages that an incident was in, beside what was said about the first.
const refMessages = "messages"

// nameOf writes what was said about a message in the same way every time.
func nameOf(refs domain.AlertRefs) string {
	refs = maps.Clone(refs)
	delete(refs, refMessages)

	// The keys are in their order.
	raw, _ := json.Marshal(refs) //nolint:errchkjson // Texts can always be encoded.

	return string(raw)
}

func messagesOf(refs domain.AlertRefs) []string {
	var names []string

	// It was written by withMessage. Were it damaged, there would be nothing to go by.
	_ = json.Unmarshal([]byte(refs[refMessages]), &names)

	return names
}

func withMessage(known, refs domain.AlertRefs) domain.AlertRefs {
	names := append(messagesOf(known), nameOf(refs))

	if len(known) == 0 {
		known = refs
	}

	next := maps.Clone(known)

	raw, _ := json.Marshal(names) //nolint:errchkjson // Texts can always be encoded.
	next[refMessages] = string(raw)

	return next
}

// troubled notes why a channel could not send. A chat that is gone is unlinked.
func (s *Service) troubled(ctx context.Context, channel domain.AlertChannel, cause error) error {
	reason := domain.CleanReason(cause.Error())

	// Whoever cannot be linked has nothing to take back.
	if _, linkable := s.linker(channel.Kind); linkable && errors.Is(cause, domain.ErrChatGone) {
		if err := s.unlink(ctx, channel, reason); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
	}

	if err := s.store.NoteAlertChannel(ctx, channel.ID, reason, nil); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return fmt.Errorf("store channel: %w", err)
	}

	s.changed()

	return nil
}

// deliver has the plugin of a channel send a message. No error of it has a credential in it.
func (s *Service) deliver(ctx context.Context, one batch) (domain.AlertRefs, error) {
	message, err := s.compose(ctx, one)
	if err != nil {
		return nil, err
	}

	return callChannel(ctx, s, one.channel, func(ctx context.Context, plugin ports.AlertChannelPlugin, secret []byte) (domain.AlertRefs, error) {
		return plugin.Send(ctx, one.channel.Config, secret, message)
	})
}

// callChannel opens the credentials of a channel for one call to its plugin.
func callChannel[T any](
	ctx context.Context, s *Service, channel domain.AlertChannel,
	call func(ctx context.Context, plugin ports.AlertChannelPlugin, secret []byte) (T, error),
) (result T, err error) {
	plugin, ok := s.registry.AlertChannel(channel.Kind)
	if !ok {
		// It may be an external plugin that is just starting again, so this is worth another try.
		return result, fmt.Errorf("the plugin %s does not run", channel.Kind)
	}

	secret, err := s.open(channel)
	if err != nil {
		return result, err
	}

	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	var failure error

	if err := ports.Guarded(channel.Kind, func() { result, failure = call(ctx, plugin, secret) }); err != nil {
		s.log.Error(ctx, "a channel panicked", "kind", channel.Kind, "reason", telemetry.HideSecret(err.Error(), secret))

		return result, domain.Invalid("the plugin could not send this")
	}

	return result, clean(failure, secret)
}

// clean takes the credentials out of an error, should a plugin have left one in it. What kind of error
// it is stays.
func clean(err error, secret []byte) error {
	if err == nil {
		return nil
	}

	reason := err.Error()

	hidden := telemetry.HideSecret(reason, secret)
	if hidden == reason {
		return err
	}

	var (
		useless *domain.InvalidError
		limited *domain.RateLimitError
	)

	switch {
	case errors.As(err, &useless):
		return domain.Invalid("%s", hidden)
	case errors.As(err, &limited):
		return limited
	case errors.Is(err, domain.ErrChatGone):
		return fmt.Errorf("%w: %s", domain.ErrChatGone, hidden)
	default:
		return errors.New(hidden)
	}
}

// compose puts a message together.
func (s *Service) compose(ctx context.Context, one batch) (domain.AlertMessage, error) {
	message := domain.AlertMessage{Event: one.event, Severity: domain.SeverityWarning, URL: s.pageURL(), At: s.now().UTC()}

	for _, delivery := range one.deliveries {
		item := delivery.Item

		// It may have come to an end since. That is told by itself, except in a digest.
		incident, err := s.store.AlertIncident(ctx, delivery.IncidentID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.AlertMessage{}, fmt.Errorf("read incident: %w", err)
		}

		if err == nil {
			item.Refs = incident.Refs[one.channel.ID.String()]
		}

		message.Items = append(message.Items, item)
	}

	if one.event == domain.AlertDigest {
		message.Items = oncePerIncident(message.Items)
	}

	for _, item := range message.Items {
		if item.Severity == domain.SeverityCritical {
			message.Severity = domain.SeverityCritical
		}
	}

	slices.SortStableFunc(message.Items, worstFirst)

	message.Title, message.Text = title(message), text(message)

	return message, nil
}

// worstFirst puts what is critical before the rest, and otherwise what began first.
func worstFirst(a, b domain.AlertItem) int {
	rank := func(item domain.AlertItem) int {
		if item.Severity == domain.SeverityCritical {
			return 0
		}

		return 1
	}

	return cmp.Or(cmp.Compare(rank(a), rank(b)), a.StartedAt.Compare(b.StartedAt), cmp.Compare(a.Title, b.Title))
}

// oncePerIncident says of each incident how it is by now.
func oncePerIncident(items []domain.AlertItem) []domain.AlertItem {
	var once []domain.AlertItem

	for _, item := range items {
		at := slices.IndexFunc(once, func(other domain.AlertItem) bool { return other.IncidentID == item.IncidentID })

		switch {
		case at < 0 || item.Instant:
			once = append(once, item)
		case item.Event == domain.AlertResolve:
			// What was the matter says more than that it is not any more.
			once[at].ResolvedAt = item.ResolvedAt
		default:
			once[at].Title, once[at].Detail = item.Title, item.Detail
		}
	}

	return once
}

func title(message domain.AlertMessage) string {
	names := make([]string, 0, maxNamed)
	for _, item := range message.Items[:min(len(message.Items), maxNamed)] {
		name := item.Title
		if message.Event == domain.AlertDigest && item.ResolvedAt != nil && item.Event != domain.AlertResolve {
			name += " (over)"
		}

		names = append(names, name)
	}

	total := len(message.Items)
	if total == 1 && message.Event != domain.AlertDigest {
		if message.Event == domain.AlertRenotify {
			return "Still: " + names[0]
		}

		return names[0]
	}

	list := strings.Join(names, ", ")
	if total > maxNamed {
		list += fmt.Sprintf(" and %d more", total-maxNamed)
	}

	switch message.Event {
	case domain.AlertResolve:
		return fmt.Sprintf("%d alerts are over: %s", total, list)
	case domain.AlertRenotify:
		return fmt.Sprintf("%d alerts go on: %s", total, list)
	case domain.AlertDigest:
		return "While it was quiet: " + list
	case domain.AlertFire, domain.AlertTest:
	}

	return fmt.Sprintf("%d alerts: %s", total, list)
}

func text(message domain.AlertMessage) string {
	lines := make([]string, 0, len(message.Items))

	for _, item := range message.Items {
		line := item.Title

		if item.Place != "" {
			line += " (" + item.Place + ")"
		}

		if item.ResolvedAt != nil {
			line += ", over after " + span(item.ResolvedAt.Sub(item.StartedAt))
		} else if !item.Instant {
			line += ", for " + span(message.At.Sub(item.StartedAt))
		}

		if item.Detail != "" {
			line += ": " + item.Detail
		}

		lines = append(lines, cmp.Or(line, "alert"))
	}

	return strings.Join(lines, "\n")
}
