package storetest

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// utc puts every time in a value into UTC. A database returns the same moment in another time zone.
func utc[T any](value T) T {
	timesToUTC(reflect.ValueOf(&value).Elem())

	return value
}

func timesToUTC(value reflect.Value) {
	if at, ok := value.Addr().Interface().(*time.Time); ok {
		*at = at.UTC()

		return
	}

	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			timesToUTC(value.Elem())
		}
	case reflect.Struct:
		for i := range value.NumField() {
			timesToUTC(value.Field(i))
		}
	case reflect.Slice:
		for i := range value.Len() {
			timesToUTC(value.Index(i))
		}
	default:
	}
}

// inOrder returns new IDs, the lowest first.
func inOrder(count int) []uuid.UUID {
	ids := make([]uuid.UUID, count)
	for i := range ids {
		ids[i] = uuid.New()
	}

	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })

	return ids
}

func addChannel(t *testing.T, store ports.Store, name string, at time.Time) domain.AlertChannel {
	t.Helper()

	channel := domain.AlertChannel{
		ID: uuid.New(), Kind: "webhook", Name: name, Enabled: true, Config: json.RawMessage(`{"url":"https://hook.example.com"}`),
		SealedSecret: "v1:sealed", CreatedAt: at, UpdatedAt: at,
	}
	require.NoError(t, store.CreateAlertChannel(t.Context(), channel))

	return channel
}

func addRule(t *testing.T, store ports.Store, name string, at time.Time) domain.AlertRule {
	t.Helper()

	rule := domain.AlertRule{
		ID: uuid.New(), Name: name, Enabled: true, Severity: domain.SeverityWarning, Type: domain.RuleStatus,
		Scope: domain.ScopeAllKind, SourceKind: domain.SourceConnector, ChannelIDs: []uuid.UUID{}, CreatedAt: at, UpdatedAt: at,
	}
	require.NoError(t, store.CreateAlertRule(t.Context(), rule))

	return rule
}

func addIncident(t *testing.T, store ports.Store, rule uuid.UUID, at time.Time) domain.AlertIncident {
	t.Helper()

	incident := domain.AlertIncident{
		ID: uuid.New(), RuleID: rule, RuleName: "Offline", Severity: domain.SeverityCritical, SourceKind: domain.SourceConnector,
		SourceID: uuid.New(), SourceName: "Home", Entity: "node/pve-2", EntityLabel: "pve-2", Status: domain.IncidentFiring,
		Summary: "pve-2 is offline", Detail: "no answer", StartedAt: at, Refs: map[string]domain.AlertRefs{},
	}
	require.NoError(t, store.CreateAlertIncident(t.Context(), incident))

	return incident
}

func newDelivery(channel, incident uuid.UUID, at time.Time) domain.AlertDelivery {
	return domain.AlertDelivery{
		ID: uuid.New(), IncidentID: incident, ChannelID: channel, Event: domain.AlertFire, Severity: domain.SeverityCritical,
		GroupKey: "connector", Status: domain.DeliveryPending, NextAttemptAt: at, CreatedAt: at,
		Item: domain.AlertItem{
			IncidentID: incident, Event: domain.AlertFire, Severity: domain.SeverityCritical, Title: "pve-2 is offline",
			Place: "Proxmox · Home", Detail: "no answer", StartedAt: at,
		},
	}
}

func stateOf(rule uuid.UUID, kind domain.SourceKind, source uuid.UUID, entity string) domain.AlertState {
	return domain.AlertState{
		RuleID: rule, SourceKind: kind, SourceID: source, Entity: entity, Phase: domain.PhaseOK, LastEvalAt: now(),
	}
}

func testAlertChannels(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()

	none, err := store.AlertChannels(ctx)
	require.NoError(t, err)
	assert.Empty(t, none)

	second, first := addChannel(t, store, "second", at), addChannel(t, store, "first", at.Add(-time.Hour))
	require.Error(t, store.CreateAlertChannel(ctx, first), "one channel for each ID")

	listed, err := store.AlertChannels(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, []uuid.UUID{first.ID, second.ID}, []uuid.UUID{listed[0].ID, listed[1].ID}, "the oldest first")

	saved, err := store.AlertChannel(ctx, first.ID)
	require.NoError(t, err)
	assert.JSONEq(t, string(first.Config), string(saved.Config))

	saved.Config = first.Config
	assert.Equal(t, first, utc(saved))

	require.NoError(t, store.NoteAlertChannel(ctx, first.ID, "", &at))
	require.NoError(t, store.NoteAlertChannel(ctx, first.ID, "refused", nil))

	changed := domain.AlertChannel{
		ID: first.ID, Kind: "other", Name: "changed", CreatedAt: at, UpdatedAt: at.Add(time.Hour), LastError: "not stored",
	}
	require.NoError(t, store.UpdateAlertChannel(ctx, changed))

	saved, err = store.AlertChannel(ctx, first.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(saved.Config), "nothing is an empty config")

	want := first
	want.Name, want.Enabled, want.Config, want.SealedSecret = "changed", false, saved.Config, ""
	want.UpdatedAt, want.LastError, want.LastSentAt = changed.UpdatedAt, "refused", &at
	assert.Equal(t, want, utc(saved))

	require.NoError(t, store.DeleteAlertChannel(ctx, first.ID))

	for name, err := range map[string]error{
		"delete": store.DeleteAlertChannel(ctx, first.ID),
		"update": store.UpdateAlertChannel(ctx, first),
		"note":   store.NoteAlertChannel(ctx, first.ID, "", nil),
	} {
		require.ErrorIs(t, err, domain.ErrNotFound, name)
	}

	_, err = store.AlertChannel(ctx, first.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func testAlertRules(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	number, value, until := 3, 90.5, at.Add(time.Hour)

	full := domain.AlertRule{
		ID: uuid.New(), Name: "Hot", Enabled: true, Severity: domain.SeverityCritical, Type: domain.RuleThreshold,
		Scope: domain.ScopeSingle, SourceKind: domain.SourceConnector, ConnectorKind: "proxmox", SourceID: uuid.New(),
		SignalKey: "node.cpu", EntityPattern: "node/*",
		Config: domain.AlertRuleConfig{
			HoldSeconds: &number, MinSamples: &number, Statuses: []domain.Status{domain.StatusDegraded}, Op: domain.OpAbove,
			FireValue: &value, ClearValue: &value, Days: &number, RenotifyHours: &number,
		},
		ChannelIDs: []uuid.UUID{uuid.New(), uuid.New()}, StarterKey: "hot", MutedUntil: &until, MuteUntilRecovered: true,
		CreatedAt: at, UpdatedAt: at.Add(time.Minute),
	}
	require.NoError(t, store.CreateAlertRule(ctx, full))
	require.Error(t, store.CreateAlertRule(ctx, full), "one rule for each ID")

	saved, err := store.AlertRule(ctx, full.ID)
	require.NoError(t, err)
	assert.Equal(t, full, utc(saved))

	older := addRule(t, store, "older", at.Add(-time.Hour))
	addRule(t, store, "no starter key either", at.Add(time.Hour))

	saved, err = store.AlertRule(ctx, older.ID)
	require.NoError(t, err)
	assert.Equal(t, older, utc(saved), "what is not set stays that way")

	listed, err := store.AlertRules(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 3)
	assert.Equal(t, []uuid.UUID{older.ID, full.ID}, []uuid.UUID{listed[0].ID, listed[1].ID}, "the oldest first")

	same := older
	same.ID, same.StarterKey = uuid.New(), "hot"
	require.Error(t, store.CreateAlertRule(ctx, same), "one rule for each starter key")

	same.ID = older.ID
	require.Error(t, store.UpdateAlertRule(ctx, same), "also after a change")

	changed := older
	changed.ID, changed.CreatedAt, changed.UpdatedAt, changed.ChannelIDs = full.ID, at.Add(time.Hour), at.Add(time.Hour), nil
	require.NoError(t, store.UpdateAlertRule(ctx, changed))

	saved, err = store.AlertRule(ctx, full.ID)
	require.NoError(t, err)

	changed.CreatedAt, changed.ChannelIDs = full.CreatedAt, []uuid.UUID{}
	assert.Equal(t, changed, utc(saved), "everything but when it was created")

	require.NoError(t, store.DeleteAlertRule(ctx, full.ID))
	require.ErrorIs(t, store.DeleteAlertRule(ctx, full.ID), domain.ErrNotFound)
	require.ErrorIs(t, store.UpdateAlertRule(ctx, full), domain.ErrNotFound)

	_, err = store.AlertRule(ctx, full.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
	require.NoError(t, store.CreateAlertRule(ctx, full), "the starter key is free again")
}

func testAlertStates(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	rules, sources := []uuid.UUID{addRule(t, store, "a", at).ID, addRule(t, store, "b", at).ID}, inOrder(2)

	slices.SortFunc(rules, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })

	value := 0.0
	full := stateOf(rules[0], domain.SourceBookmark, sources[1], "")
	full.Phase, full.FirstBadAt, full.LastEvalAt, full.BadSamples = domain.PhaseFiring, &at, at.Add(time.Minute), 4
	full.LastValue, full.LastLabel, full.LastReason, full.IncidentID = &value, "pve-2", "too hot", uuid.New()
	full.MutedUntil, full.MuteUntilRecovered, full.LastNotifiedAt, full.ExpiryBucket = &at, true, &at, 7

	want := []domain.AlertState{
		stateOf(rules[0], domain.SourceArk, uuid.Nil, ""),
		full,
		stateOf(rules[0], domain.SourceConnector, sources[0], ""),
		stateOf(rules[0], domain.SourceConnector, sources[0], "B"),
		stateOf(rules[0], domain.SourceConnector, sources[0], "a/b"),
		stateOf(rules[0], domain.SourceConnector, sources[0], "a_a"),
		stateOf(rules[0], domain.SourceConnector, sources[0], "b"),
		stateOf(rules[0], domain.SourceConnector, sources[0], "ä"),
		stateOf(rules[0], domain.SourceConnector, sources[1], "a"),
		stateOf(rules[1], domain.SourceBookmark, sources[0], "a"),
		stateOf(rules[1], domain.SourceConnector, sources[0], "a"),
	}

	require.NoError(t, store.PutAlertStates(ctx, nil))
	require.NoError(t, store.DeleteAlertStates(ctx, nil))

	shuffled := slices.Clone(want)
	slices.Reverse(shuffled)
	require.NoError(t, store.PutAlertStates(ctx, shuffled))

	listed, err := store.AlertStates(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, utc(listed), "by rule, source and entity")

	of, err := store.AlertStatesOf(ctx, domain.SourceConnector, sources[0])
	require.NoError(t, err)
	assert.Equal(t, append(slices.Clone(want[2:8]), want[10]), utc(of), "in the same order")

	of, err = store.AlertStatesOf(ctx, domain.SourceBookmark, sources[1])
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertState{full}, utc(of))

	// One in place of another, one that is new, and the same twice, of which the last one counts.
	replaced := stateOf(full.RuleID, full.SourceKind, full.SourceID, full.Entity)
	added := stateOf(rules[1], domain.SourceConnector, sources[1], "z")
	first, last := want[10], want[10]
	first.LastReason, last.LastReason = "first", "last"
	require.NoError(t, store.PutAlertStates(ctx, []domain.AlertState{replaced, first, added, last}))

	want[1], want[10] = replaced, last
	want = append(want, added)

	listed, err = store.AlertStates(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, utc(listed))

	orphan := stateOf(uuid.New(), domain.SourceConnector, sources[0], "a")
	fine := stateOf(rules[0], domain.SourceConnector, sources[0], "not stored")
	require.Error(t, store.PutAlertStates(ctx, []domain.AlertState{fine, orphan}), "there is no such rule")

	require.NoError(t, store.DeleteAlertStates(ctx, []domain.AlertState{want[0], orphan, want[2]}))

	listed, err = store.AlertStates(ctx)
	require.NoError(t, err)
	assert.Equal(t, append([]domain.AlertState{want[1]}, want[3:]...), utc(listed), "all of a batch is stored, or none of it")
}

func testAlertIncidents(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	rule := addRule(t, store, "Offline", at)

	incident := addIncident(t, store, rule.ID, at)
	require.Error(t, store.CreateAlertIncident(ctx, incident), "one incident for each ID")

	orphan := incident
	orphan.ID, orphan.RuleID = uuid.New(), uuid.New()
	require.Error(t, store.CreateAlertIncident(ctx, orphan), "there is no such rule")

	saved, err := store.AlertIncident(ctx, incident.ID)
	require.NoError(t, err)
	assert.Equal(t, incident, utc(saved))

	// About The Ark itself, of no rule, and with what the channels said.
	channel, resolvedAt := uuid.NewString(), at.Add(-time.Minute)
	other := domain.AlertIncident{
		ID: uuid.New(), RuleName: "New sign-in", Severity: domain.SeverityWarning, SourceKind: domain.SourceArk,
		SourceName: "The Ark", Status: domain.IncidentResolved, Summary: "Someone signed in", StartedAt: at.Add(-time.Hour),
		ResolvedAt: &resolvedAt, Refs: map[string]domain.AlertRefs{channel: {"message_id": "12"}},
	}
	require.NoError(t, store.CreateAlertIncident(ctx, other))

	saved, err = store.AlertIncident(ctx, other.ID)
	require.NoError(t, err)
	assert.Equal(t, other, utc(saved))

	bare := other
	bare.ID, bare.Refs, bare.StartedAt = uuid.New(), nil, at.Add(-2*time.Hour)
	require.NoError(t, store.CreateAlertIncident(ctx, bare))

	saved, err = store.AlertIncident(ctx, bare.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]domain.AlertRefs{}, saved.Refs, "never nil")

	firing, err := store.CountFiringIncidents(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, firing)

	changed := domain.AlertIncident{
		ID: incident.ID, RuleName: "not stored", Status: domain.IncidentResolved, Summary: "pve-2 is back", Detail: "after an hour",
		StartedAt: at.Add(time.Hour), ResolvedAt: &at,
	}
	require.NoError(t, store.UpdateAlertIncident(ctx, changed))

	saved, err = store.AlertIncident(ctx, incident.ID)
	require.NoError(t, err)

	incident.Status, incident.Summary, incident.Detail, incident.ResolvedAt = changed.Status, changed.Summary, changed.Detail, &at
	assert.Equal(t, incident, utc(saved), "the rest stays")

	firing, err = store.CountFiringIncidents(ctx)
	require.NoError(t, err)
	assert.Zero(t, firing)

	changed.ID = uuid.New()
	require.ErrorIs(t, store.UpdateAlertIncident(ctx, changed), domain.ErrNotFound)

	_, err = store.AlertIncident(ctx, changed.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func testAlertIncidentList(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	ids := make([]uuid.UUID, 5)

	// The newest first, every other one of them over.
	for i := range ids {
		incident := addIncident(t, store, uuid.Nil, at.Add(-time.Duration(i)*time.Hour))
		ids[i] = incident.ID

		if i%2 == 1 {
			incident.Status, incident.ResolvedAt = domain.IncidentResolved, &at
			require.NoError(t, store.UpdateAlertIncident(ctx, incident))
		}
	}

	for name, test := range map[string]struct {
		status domain.IncidentStatus
		before time.Time
		limit  int
		want   []uuid.UUID
	}{
		"all":             {limit: 10, want: ids},
		"the first page":  {limit: 2, want: ids[:2]},
		"the second page": {before: at.Add(-time.Hour), limit: 2, want: ids[2:4]},
		"past the end":    {before: at.Add(-4 * time.Hour), limit: 2, want: []uuid.UUID{}},
		"firing":          {status: domain.IncidentFiring, limit: 10, want: []uuid.UUID{ids[0], ids[2], ids[4]}},
		"over, before a time": {
			status: domain.IncidentResolved, before: at.Add(-time.Hour), limit: 10, want: []uuid.UUID{ids[3]},
		},
	} {
		listed, err := store.AlertIncidents(ctx, test.status, test.before, test.limit)
		require.NoError(t, err, name)

		got := make([]uuid.UUID, len(listed))
		for i, incident := range listed {
			got[i] = incident.ID
		}

		assert.Equal(t, test.want, got, name)
	}
}

func testAlertRefs(t *testing.T, store ports.Store) {
	ctx := t.Context()
	incident, one, other := addIncident(t, store, uuid.Nil, now()), uuid.New(), uuid.New()

	require.NoError(t, store.SetAlertRefs(ctx, incident.ID, one, domain.AlertRefs{"message_id": "1", "chat": "a"}))
	require.NoError(t, store.SetAlertRefs(ctx, incident.ID, other, nil))
	require.NoError(t, store.SetAlertRefs(ctx, incident.ID, one, domain.AlertRefs{"message_id": "2"}))

	saved, err := store.AlertIncident(ctx, incident.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]domain.AlertRefs{
		one.String(): {"message_id": "2"}, other.String(): {},
	}, saved.Refs, "what a channel says takes the place of what it said before")

	require.ErrorIs(t, store.SetAlertRefs(ctx, uuid.New(), one, domain.AlertRefs{}), domain.ErrNotFound)
}

func testAlertRefsRace(t *testing.T, store ports.Store) {
	ctx, incident, want := t.Context(), addIncident(t, store, uuid.Nil, now()), map[string]domain.AlertRefs{}

	var group sync.WaitGroup

	for range contenders {
		channel := uuid.New()
		want[channel.String()] = domain.AlertRefs{"message_id": channel.String()}

		group.Go(func() {
			assert.NoError(t, store.SetAlertRefs(ctx, incident.ID, channel, domain.AlertRefs{"message_id": channel.String()}))
		})
	}

	group.Wait()

	saved, err := store.AlertIncident(ctx, incident.ID)
	require.NoError(t, err)
	assert.Equal(t, want, saved.Refs, "no channel takes away what another said")
}

func testAlertDeliveries(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	channel, incident := addChannel(t, store, "Hook", at), addIncident(t, store, uuid.Nil, at)

	require.NoError(t, store.AddAlertDeliveries(ctx, nil))
	require.NoError(t, store.UpdateAlertDeliveries(ctx, nil))

	oldest, tie := newDelivery(channel.ID, incident.ID, at.Add(-time.Hour)), inOrder(2)
	oldest.Item.ResolvedAt, oldest.Item.Instant, oldest.Attempts, oldest.LastError = &at, true, 2, "refused"
	// It is still to be sent, only later.
	oldest.NextAttemptAt = at.Add(time.Hour)

	low, high := newDelivery(channel.ID, uuid.Nil, at), newDelivery(channel.ID, incident.ID, at)
	low.ID, high.ID = tie[0], tie[1]

	withRefs := high
	withRefs.Item.Refs = domain.AlertRefs{"message_id": "1"}
	require.NoError(t, store.AddAlertDeliveries(ctx, []domain.AlertDelivery{withRefs, low, oldest}))

	pending, err := store.PendingAlertDeliveries(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertDelivery{low, high, oldest}, utc(pending), "what is tried again comes after what is new, without the refs")

	about, err := store.AlertDeliveriesOf(ctx, incident.ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertDelivery{oldest, high}, utc(about), "the oldest first")

	about, err = store.AlertDeliveriesOf(ctx, uuid.Nil)
	require.NoError(t, err)
	assert.Empty(t, about, "that is no incident")

	pending, err = store.PendingAlertDeliveries(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertDelivery{low, high}, utc(pending))

	noChannel, noIncident := newDelivery(uuid.New(), incident.ID, at), newDelivery(channel.ID, uuid.New(), at)
	for name, bad := range map[string]domain.AlertDelivery{
		"no channel": noChannel, "no incident": noIncident, "the same ID": low,
	} {
		require.Error(t, store.AddAlertDeliveries(ctx, []domain.AlertDelivery{newDelivery(channel.ID, uuid.Nil, at), bad}), name)
	}

	changed := newDelivery(uuid.New(), uuid.New(), at.Add(-24*time.Hour))
	changed.ID, changed.Item.Title, changed.GroupKey = low.ID, "not stored", domain.GroupDigest
	changed.Attempts, changed.LastError, changed.NextAttemptAt = 3, "timed out", at.Add(time.Minute)

	sent := oldest
	sent.Status, sent.SentAt = domain.DeliverySent, &at

	gone := newDelivery(channel.ID, uuid.Nil, at)
	require.NoError(t, store.UpdateAlertDeliveries(ctx, []domain.AlertDelivery{gone, changed, sent}))

	low.GroupKey, low.Attempts, low.LastError, low.NextAttemptAt = domain.GroupDigest, 3, "timed out", changed.NextAttemptAt

	pending, err = store.PendingAlertDeliveries(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertDelivery{high, low}, utc(pending), "what was sent and what is gone are left out, and what is held back is last")

	about, err = store.AlertDeliveriesOf(ctx, incident.ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertDelivery{sent, high}, utc(about), "also what was sent")

	// Back to pending, it shows what else was stored.
	sent.Status = domain.DeliveryPending
	require.NoError(t, store.UpdateAlertDeliveries(ctx, []domain.AlertDelivery{sent}))

	pending, err = store.PendingAlertDeliveries(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertDelivery{high, sent, low}, utc(pending))
}

func testAlertMutes(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()

	later := domain.AlertMute{ID: uuid.New(), Scope: domain.MuteGlobal, Until: at.Add(time.Hour), CreatedAt: at}
	sooner := domain.AlertMute{
		ID: uuid.New(), Scope: domain.MuteSource, SourceKind: domain.SourceBookmark, SourceID: uuid.New(),
		Until: at.Add(time.Minute), CreatedAt: at,
	}
	over := domain.AlertMute{ID: uuid.New(), Scope: domain.MuteGlobal, Until: at, CreatedAt: at.Add(-time.Hour)}

	for _, mute := range []domain.AlertMute{later, sooner, over} {
		require.NoError(t, store.AddAlertMute(ctx, mute))
	}

	require.Error(t, store.AddAlertMute(ctx, later), "one mute for each ID")

	mutes, err := store.AlertMutes(ctx, at)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertMute{sooner, later}, utc(mutes), "the first to end first")

	require.NoError(t, store.DeleteAlertMute(ctx, sooner.ID))
	require.ErrorIs(t, store.DeleteAlertMute(ctx, sooner.ID), domain.ErrNotFound)

	mutes, err = store.AlertMutes(ctx, at)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertMute{later}, utc(mutes))
}

func testAlertLinkTokens(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	channel, other := addChannel(t, store, "Chat", at), addChannel(t, store, "Another chat", at)

	add := func(hash string, channel uuid.UUID) error {
		return store.AddAlertLinkToken(ctx, domain.AlertLinkToken{
			TokenHash: hash, ChannelID: channel, CreatedAt: at, ExpiresAt: at.Add(time.Minute),
		})
	}

	require.NoError(t, add("one", channel.ID))
	require.NoError(t, add("two", channel.ID))
	require.Error(t, add("one", channel.ID), "one token for each hash")
	require.Error(t, add("three", uuid.New()), "there is no such channel")

	require.ErrorIs(t, store.UseAlertLinkToken(ctx, "missing", channel.ID, at), domain.ErrNotFound)
	require.ErrorIs(t, store.UseAlertLinkToken(ctx, "one", other.ID, at), domain.ErrNotFound, "it is another channel's")
	require.ErrorIs(t, store.UseAlertLinkToken(ctx, "one", channel.ID, at.Add(time.Minute)), domain.ErrNotFound, "too late")

	require.NoError(t, store.UseAlertLinkToken(ctx, "one", channel.ID, at), "a wrong try does not spend it")
	require.ErrorIs(t, store.UseAlertLinkToken(ctx, "one", channel.ID, at), domain.ErrNotFound, "only once")
	require.NoError(t, store.UseAlertLinkToken(ctx, "two", channel.ID, at))
}

func testAlertLinkRace(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	channel := addChannel(t, store, "Chat", at)

	require.NoError(t, store.AddAlertLinkToken(ctx, domain.AlertLinkToken{
		TokenHash: "hash", ChannelID: channel.ID, CreatedAt: at, ExpiresAt: at.Add(time.Minute),
	}))

	var (
		group sync.WaitGroup
		used  atomic.Int32
	)

	for range contenders {
		group.Go(func() {
			err := store.UseAlertLinkToken(ctx, "hash", channel.ID, at)
			if err == nil {
				used.Add(1)

				return
			}

			assert.ErrorIs(t, err, domain.ErrNotFound)
		})
	}

	group.Wait()
	assert.EqualValues(t, 1, used.Load(), "one of them links its chat")
}

func testAlertLockRace(t *testing.T, store ports.Store) {
	ctx, rule := t.Context(), addRule(t, store, "Counted", now())

	var group sync.WaitGroup

	for range contenders {
		group.Go(func() {
			assert.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
				if err := tx.LockAlerts(ctx); err != nil {
					return err
				}

				state := stateOf(rule.ID, domain.SourceConnector, uuid.Nil, "")

				states, err := tx.AlertStatesOf(ctx, domain.SourceConnector, uuid.Nil)
				if err != nil {
					return err
				}

				if len(states) > 0 {
					state = states[0]
				}

				state.BadSamples++

				return tx.PutAlertStates(ctx, []domain.AlertState{state})
			}))
		})
	}

	group.Wait()

	states, err := store.AlertStates(ctx)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, contenders, states[0].BadSamples, "one after the other")
}

func testAlertCascades(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	rule, otherRule := addRule(t, store, "gone", at), addRule(t, store, "stays", at)
	channel, otherChannel := addChannel(t, store, "gone", at), addChannel(t, store, "stays", at)
	incident, otherIncident := addIncident(t, store, rule.ID, at), addIncident(t, store, otherRule.ID, at)
	delivery, otherDelivery := newDelivery(channel.ID, incident.ID, at), newDelivery(otherChannel.ID, incident.ID, at)

	kept := stateOf(otherRule.ID, domain.SourceConnector, incident.SourceID, "")
	require.NoError(t, store.PutAlertStates(ctx, []domain.AlertState{
		stateOf(rule.ID, domain.SourceConnector, incident.SourceID, ""), kept,
	}))
	require.NoError(t, store.AddAlertDeliveries(ctx, []domain.AlertDelivery{delivery, otherDelivery}))

	for _, id := range []uuid.UUID{channel.ID, otherChannel.ID} {
		require.NoError(t, store.AddAlertLinkToken(ctx, domain.AlertLinkToken{
			TokenHash: id.String(), ChannelID: id, CreatedAt: at, ExpiresAt: at.Add(time.Hour),
		}))
	}

	require.NoError(t, store.DeleteAlertRule(ctx, rule.ID))

	states, err := store.AlertStates(ctx)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertState{kept}, utc(states))

	saved, err := store.AlertIncident(ctx, incident.ID)
	require.NoError(t, err)

	incident.RuleID = uuid.Nil
	assert.Equal(t, incident, utc(saved), "an incident outlives its rule")

	saved, err = store.AlertIncident(ctx, otherIncident.ID)
	require.NoError(t, err)
	assert.Equal(t, otherRule.ID, saved.RuleID)

	require.NoError(t, store.DeleteAlertChannel(ctx, channel.ID))

	pending, err := store.PendingAlertDeliveries(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []domain.AlertDelivery{otherDelivery}, utc(pending))

	require.ErrorIs(t, store.UseAlertLinkToken(ctx, channel.ID.String(), channel.ID, at), domain.ErrNotFound)
	require.NoError(t, store.UseAlertLinkToken(ctx, otherChannel.ID.String(), otherChannel.ID, at))

	// Its token went too, or there would be two with the same hash.
	require.NoError(t, store.CreateAlertChannel(ctx, channel))
	require.NoError(t, store.AddAlertLinkToken(ctx, domain.AlertLinkToken{
		TokenHash: channel.ID.String(), ChannelID: channel.ID, CreatedAt: at, ExpiresAt: at.Add(time.Hour),
	}))
}

func testAlertRetention(t *testing.T, store ports.Store) {
	ctx, before := t.Context(), now()
	old, recent := before.Add(-time.Second), before.Add(time.Second)
	channel := addChannel(t, store, "Hook", old)

	// The start does not matter, as long as it goes on.
	firing := addIncident(t, store, uuid.Nil, before.Add(-time.Hour))
	over, justOver := addIncident(t, store, uuid.Nil, old), addIncident(t, store, uuid.Nil, old)

	for id, at := range map[uuid.UUID]time.Time{over.ID: old, justOver.ID: recent} {
		require.NoError(t, store.UpdateAlertIncident(ctx, domain.AlertIncident{
			ID: id, Status: domain.IncidentResolved, ResolvedAt: &at,
		}))
	}

	settle := func(status domain.DeliveryStatus, at time.Time) domain.AlertDelivery {
		delivery := newDelivery(channel.ID, firing.ID, before.Add(-time.Hour))
		delivery.Status, delivery.NextAttemptAt = status, at

		if status == domain.DeliverySent {
			delivery.NextAttemptAt, delivery.SentAt = delivery.CreatedAt, &at
		}

		return delivery
	}

	pending := settle(domain.DeliveryPending, old)
	pending.IncidentID = over.ID

	removed := []domain.AlertDelivery{
		settle(domain.DeliverySent, old), settle(domain.DeliveryFailed, old), settle(domain.DeliveryDead, old),
	}
	kept := []domain.AlertDelivery{
		settle(domain.DeliverySent, recent), settle(domain.DeliveryFailed, recent), settle(domain.DeliveryDead, recent), pending,
	}
	require.NoError(t, store.AddAlertDeliveries(ctx, append(slices.Clone(removed), kept...)))

	for _, until := range []time.Time{old, recent} {
		require.NoError(t, store.AddAlertMute(ctx, domain.AlertMute{
			ID: uuid.New(), Scope: domain.MuteGlobal, Until: until, CreatedAt: old,
		}))
		require.NoError(t, store.AddAlertLinkToken(ctx, domain.AlertLinkToken{
			TokenHash: until.String(), ChannelID: channel.ID, CreatedAt: old, ExpiresAt: until,
		}))
	}

	require.NoError(t, store.PruneAlerts(ctx, before))
	require.NoError(t, store.PruneAlerts(ctx, before), "a second time has nothing to do")

	_, err := store.AlertIncident(ctx, over.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)

	incidents, err := store.AlertIncidents(ctx, "", time.Time{}, 10)
	require.NoError(t, err)
	assert.Len(t, incidents, 2, "what goes on and what was just over stay")

	// Once they are pending again, all that are left are listed.
	reopened := slices.Concat(removed, kept)
	for i := range reopened {
		reopened[i].Status = domain.DeliveryPending
	}

	require.NoError(t, store.UpdateAlertDeliveries(ctx, reopened))

	left, err := store.PendingAlertDeliveries(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, left, len(kept))

	for _, delivery := range left {
		at := slices.IndexFunc(kept, func(other domain.AlertDelivery) bool { return other.ID == delivery.ID })
		require.GreaterOrEqual(t, at, 0)

		if delivery.ID == pending.ID {
			assert.Equal(t, uuid.Nil, delivery.IncidentID, "it outlives its incident")
			assert.Equal(t, pending.Item, utc(delivery.Item))
		}
	}

	mutes, err := store.AlertMutes(ctx, before.Add(-time.Hour))
	require.NoError(t, err)
	assert.Len(t, mutes, 1)

	early := before.Add(-time.Hour)
	require.ErrorIs(t, store.UseAlertLinkToken(ctx, old.String(), channel.ID, early), domain.ErrNotFound)
	require.NoError(t, store.UseAlertLinkToken(ctx, recent.String(), channel.ID, early))
}

// What a transaction did before it failed must not be seen, whatever it was.
func testAlertTransactions(t *testing.T, store ports.Store) {
	ctx, at, stop := t.Context(), now(), errors.New("stop")
	channel, rule, incident := addChannel(t, store, "Hook", at), addRule(t, store, "Offline", at), addIncident(t, store, uuid.Nil, at)
	state, delivery := stateOf(rule.ID, domain.SourceConnector, incident.SourceID, ""), newDelivery(channel.ID, incident.ID, at)
	mute := domain.AlertMute{ID: uuid.New(), Scope: domain.MuteGlobal, Until: at.Add(time.Hour), CreatedAt: at}
	snapshot := domain.Snapshot{SourceKind: domain.SourceConnector, SourceID: incident.SourceID, Status: domain.StatusOK, RecordedAt: at}

	require.NoError(t, store.PutAlertStates(ctx, []domain.AlertState{state}))
	require.NoError(t, store.AddAlertDeliveries(ctx, []domain.AlertDelivery{delivery}))
	require.NoError(t, store.AddAlertMute(ctx, mute))
	require.NoError(t, store.AddToUptime(ctx, snapshot))
	require.NoError(t, store.AddAlertLinkToken(ctx, domain.AlertLinkToken{
		TokenHash: "hash", ChannelID: channel.ID, CreatedAt: at, ExpiresAt: at.Add(time.Hour),
	}))

	look := func() []any {
		channels, err := store.AlertChannels(ctx)
		require.NoError(t, err)
		rules, err := store.AlertRules(ctx)
		require.NoError(t, err)
		states, err := store.AlertStates(ctx)
		require.NoError(t, err)
		incidents, err := store.AlertIncidents(ctx, "", time.Time{}, 10)
		require.NoError(t, err)
		deliveries, err := store.PendingAlertDeliveries(ctx, 10)
		require.NoError(t, err)
		mutes, err := store.AlertMutes(ctx, at)
		require.NoError(t, err)
		days, err := store.UptimeDays(ctx, snapshot.SourceKind, snapshot.SourceID, at)
		require.NoError(t, err)

		return []any{channels, rules, states, incidents, deliveries, mutes, days}
	}

	before := look()

	for name, change := range map[string]func(tx ports.Store) error{
		"changes": func(tx ports.Store) error {
			later := state
			later.Phase, later.LastReason = domain.PhaseFiring, "refused"
			settled := delivery
			settled.Status = domain.DeliverySent
			renamed := rule
			renamed.Name = "renamed"

			return errors.Join(
				tx.LockAlerts(ctx),
				tx.NoteAlertChannel(ctx, channel.ID, "refused", &at),
				tx.UpdateAlertRule(ctx, renamed),
				tx.PutAlertStates(ctx, []domain.AlertState{later}),
				tx.SetAlertRefs(ctx, incident.ID, channel.ID, domain.AlertRefs{"message_id": "1"}),
				tx.UpdateAlertDeliveries(ctx, []domain.AlertDelivery{settled}),
				tx.UseAlertLinkToken(ctx, "hash", channel.ID, at),
				tx.AddToUptime(ctx, snapshot),
			)
		},
		"additions": func(tx ports.Store) error {
			addChannel(t, tx, "Another", at)
			added := addIncident(t, tx, addRule(t, tx, "Another", at).ID, at)
			another := mute
			another.ID = uuid.New()

			return errors.Join(
				tx.AddAlertDeliveries(ctx, []domain.AlertDelivery{newDelivery(channel.ID, added.ID, at)}),
				tx.AddAlertMute(ctx, another),
			)
		},
		"removals": func(tx ports.Store) error {
			return errors.Join(
				tx.DeleteAlertStates(ctx, []domain.AlertState{state}),
				tx.DeleteAlertMute(ctx, mute.ID),
				tx.DeleteAlertRule(ctx, rule.ID),
				tx.DeleteAlertChannel(ctx, channel.ID),
				tx.DeleteTelemetry(ctx, snapshot.SourceKind, snapshot.SourceID),
				tx.PruneAlerts(ctx, at.Add(24*time.Hour)),
			)
		},
	} {
		err := store.InTx(ctx, func(tx ports.Store) error {
			if err := change(tx); err != nil {
				return err
			}

			return stop
		})
		require.Equal(t, stop, err, name)
		assert.Equal(t, before, look(), name)
	}

	require.NoError(t, store.UseAlertLinkToken(ctx, "hash", channel.ID, at), "it was not spent")

	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		return tx.PutAlertStates(ctx, []domain.AlertState{stateOf(rule.ID, domain.SourceArk, uuid.Nil, "")})
	}))

	states, err := store.AlertStates(ctx)
	require.NoError(t, err)
	assert.Len(t, states, 2, "what ends well is kept")
}

// Whoever stores or reads something may go on to change it.
func testAlertCopies(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	number, value, until, evaluated, statuses := 5, 5.0, at, at, []int{200, 204}

	channel := addChannel(t, store, "Hook", at)
	rule := addRule(t, store, "Hot", at)
	rule.Config.HoldSeconds, rule.Config.FireValue, rule.MutedUntil = &number, &value, &until
	rule.Config.Statuses, rule.ChannelIDs = []domain.Status{domain.StatusError}, []uuid.UUID{channel.ID}
	require.NoError(t, store.UpdateAlertRule(ctx, rule))

	state := stateOf(rule.ID, domain.SourceConnector, uuid.Nil, "")
	state.LastValue, state.FirstBadAt = &value, &evaluated
	require.NoError(t, store.PutAlertStates(ctx, []domain.AlertState{state}))

	refs := domain.AlertRefs{"message_id": "1"}
	incident := addIncident(t, store, rule.ID, at)
	require.NoError(t, store.SetAlertRefs(ctx, incident.ID, channel.ID, refs))

	bookmark, err := store.CreateBookmark(ctx, domain.Bookmark{
		ID: uuid.New(), Title: "NAS", Probe: domain.Probe{Type: domain.ProbeHTTP},
		ProbeAssertions: domain.ProbeAssertions{ExpectedStatuses: statuses, MaxLatencyMS: &number},
	})
	require.NoError(t, err)

	spoil := func(rule domain.AlertRule, state domain.AlertState, assertions domain.ProbeAssertions, refs domain.AlertRefs) {
		*rule.Config.HoldSeconds, *rule.Config.FireValue, *rule.MutedUntil = 0, 0, time.Time{}
		rule.Config.Statuses[0], rule.ChannelIDs[0] = domain.StatusOK, uuid.Nil
		*state.LastValue, *state.FirstBadAt = 0, time.Time{}
		*assertions.MaxLatencyMS, assertions.ExpectedStatuses[0] = 0, 0
		refs["message_id"] = "spoiled"
	}

	spoil(rule, state, domain.ProbeAssertions{ExpectedStatuses: statuses, MaxLatencyMS: &number}, refs)
	*bookmark.ProbeAssertions.MaxLatencyMS = 0
	bookmark.ProbeAssertions.ExpectedStatuses[0] = 0

	for range 2 {
		savedRule, err := store.AlertRule(ctx, rule.ID)
		require.NoError(t, err)
		assert.Equal(t, 5, *savedRule.Config.HoldSeconds)
		assert.InDelta(t, 5, *savedRule.Config.FireValue, 0)
		assert.Equal(t, []domain.Status{domain.StatusError}, savedRule.Config.Statuses)
		assert.Equal(t, []uuid.UUID{channel.ID}, savedRule.ChannelIDs)
		assert.True(t, savedRule.MutedUntil.Equal(at))

		states, err := store.AlertStates(ctx)
		require.NoError(t, err)
		require.Len(t, states, 1)
		assert.InDelta(t, 5, *states[0].LastValue, 0)
		assert.True(t, states[0].FirstBadAt.Equal(at))

		savedIncident, err := store.AlertIncident(ctx, incident.ID)
		require.NoError(t, err)
		assert.Equal(t, domain.AlertRefs{"message_id": "1"}, savedIncident.Refs[channel.ID.String()])

		savedBookmark, err := store.Bookmark(ctx, bookmark.ID)
		require.NoError(t, err)
		assert.Equal(t, []int{200, 204}, savedBookmark.ProbeAssertions.ExpectedStatuses)
		assert.Equal(t, 5, *savedBookmark.ProbeAssertions.MaxLatencyMS)

		spoil(savedRule, states[0], savedBookmark.ProbeAssertions, savedIncident.Refs[channel.ID.String()])
	}
}
