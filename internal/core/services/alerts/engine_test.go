package alerts_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

func TestHoldTime(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.downRule(domain.SeverityCritical)
	films := f.bookmark("films")

	f.up(films)
	assert.Equal(t, domain.PhaseOK, f.phase(rule.ID, ""))

	f.wait(time.Minute)
	f.down(films)
	assert.Equal(t, domain.PhasePending, f.phase(rule.ID, ""))

	f.wait(10 * time.Second)
	f.down(films)
	assert.Equal(t, domain.PhasePending, f.phase(rule.ID, ""), "twice, but not for long enough")

	f.wait(110 * time.Second)
	assert.Empty(t, f.sent())
	f.down(films)
	assert.Equal(t, domain.PhaseFiring, f.phase(rule.ID, ""))
	assert.Empty(t, f.sent(), "others may belong into the same message")

	message := one(t, f.settle())
	assert.Equal(t, domain.AlertFire, message.Event)
	assert.Equal(t, domain.SeverityCritical, message.Severity)
	assert.Equal(t, "films is down", message.Title)
	assert.Equal(t, publicURL+"/alerts", message.URL)
	require.Len(t, message.Items, 1)
	assert.Equal(t, "Media", message.Items[0].Place)
	assert.Equal(t, "connection refused", message.Items[0].Detail)
	assert.True(t, message.Items[0].StartedAt.Equal(start.Add(time.Minute)), "since it was bad for the first time")

	f.down(films)
	assert.Empty(t, f.settle(), "it is said once")

	f.up(films)

	message = one(t, f.settle())
	assert.Equal(t, domain.AlertResolve, message.Event)
	assert.Equal(t, "films is back", message.Title)
	assert.NotNil(t, message.Items[0].ResolvedAt)
	assert.Equal(t, "1", message.Items[0].Refs["message_id"], "it belongs to the first message")

	incidents, err := f.Incidents(t.Context(), domain.IncidentResolved, time.Time{}, 10)
	require.NoError(t, err)
	require.Len(t, incidents, 1)
	assert.Equal(t, rule.ID, incidents[0].RuleID)
	assert.NotNil(t, incidents[0].ResolvedAt)
	assert.Empty(t, f.firing())
}

func TestLongEnoughButOnlyOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	rule := f.downRule(domain.SeverityWarning)
	films := f.bookmark("films")

	f.down(films)
	f.wait(time.Hour)
	f.down(films)
	assert.Equal(t, domain.PhaseFiring, f.phase(rule.ID, ""), "twice, and for long enough")

	many := f.rule(domain.AlertRule{
		Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Config: domain.AlertRuleConfig{MinSamples: pointer(3), HoldSeconds: pointer(0)},
	})

	f.down(films)
	f.down(films)
	assert.Equal(t, domain.PhasePending, f.phase(many.ID, ""))
	f.down(films)
	assert.Equal(t, domain.PhaseFiring, f.phase(many.ID, ""))
}

func TestABlipIsNoAlert(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.downRule(domain.SeverityCritical)
	films := f.bookmark("films")

	for range 5 {
		f.down(films)
		f.wait(time.Minute)
		f.up(films)
		f.wait(time.Minute)
	}

	assert.Equal(t, domain.PhaseOK, f.phase(rule.ID, ""))
	assert.Empty(t, f.settle())
	assert.Empty(t, f.firing())
}

func TestTheFirstFailureIsLookedAtAgain(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.downRule(domain.SeverityCritical)
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Name: "Another"})
	films := f.bookmark("films")

	f.down(films)
	eventually(t, "it is looked at again", func() bool { return f.prober.count() == 1 })

	f.wait(time.Second)
	f.down(films)
	f.Close()
	assert.Equal(t, 1, f.prober.count(), "once for all rules, and not again while it is pending")
}

func TestHysteresis(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		op          domain.CompareOp
		fire, clear float64
		values      []float64
		phases      []domain.AlertPhase
	}{
		"high is bad": {
			domain.OpAbove, 90, 85, []float64{90, 91, 88, 85, 84, 88, 91},
			[]domain.AlertPhase{"ok", "firing", "firing", "firing", "ok", "ok", "firing"},
		},
		"low is bad": {
			domain.OpBelow, 10, 20, []float64{10, 9, 15, 20, 21, 15, 9},
			[]domain.AlertPhase{"ok", "firing", "firing", "firing", "ok", "ok", "firing"},
		},
		"at least": {domain.OpAtLeast, 90, 90, []float64{89, 90, 89}, []domain.AlertPhase{"ok", "firing", "ok"}},
		"at most":  {domain.OpAtMost, 5, 5, []float64{6, 5, 6}, []domain.AlertPhase{"ok", "firing", "ok"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			rule := f.rule(domain.AlertRule{
				Type: domain.RuleThreshold, SourceKind: domain.SourceConnector, SignalKey: "node.mem_pct",
				Config: domain.AlertRuleConfig{Op: test.op, FireValue: &test.fire, ClearValue: &test.clear, HoldSeconds: pointer(0), MinSamples: pointer(1)},
			})
			home := f.connector("Home")

			for i, value := range test.values {
				f.poll(home, domain.StatusOK, memory("pve-2", value))
				assert.Equal(t, test.phases[i], f.phase(rule.ID, "pve-2"), "value %d: %v", i, value)
				f.wait(time.Minute)
			}
		})
	}
}

func TestBetweenTheTwoValuesIsNotBadEnoughToFire(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	rule := f.rule(domain.AlertRule{
		Type: domain.RuleThreshold, SourceKind: domain.SourceConnector, SignalKey: "node.mem_pct",
		Config: domain.AlertRuleConfig{FireValue: pointer(90.0), ClearValue: pointer(85.0)},
	})
	home := f.connector("Home")

	f.poll(home, domain.StatusOK, memory("pve-2", 95))
	f.wait(3 * time.Minute)
	f.poll(home, domain.StatusOK, memory("pve-2", 88))
	assert.Equal(t, domain.PhaseOK, f.phase(rule.ID, "pve-2"))
}

func TestEntities(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.rule(domain.AlertRule{
		Type: domain.RuleStatus, SourceKind: domain.SourceConnector, ConnectorKind: "proxmox", SignalKey: "node.online",
		EntityPattern: "PVE-*", Config: domain.AlertRuleConfig{HoldSeconds: pointer(0), MinSamples: pointer(1)},
	})
	home := f.connector("Home")

	f.poll(home, domain.StatusOK, state("node.online", "pve-1", true), state("node.online", "pve-2", false),
		state("node.online", "backup", false), memory("pve-3", 1))

	message := one(t, f.settle())
	assert.Equal(t, []string{"pve-2 is offline"}, titles(message))
	assert.Equal(t, "Proxmox VE · Home", message.Items[0].Place)

	f.poll(home, domain.StatusOK, state("node.online", "pve-1", true), state("node.online", "pve-2", true))
	assert.Equal(t, "pve-2 is back", one(t, f.settle()).Title)
}

func TestWhatIsNotReportedAnyMore(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.rule(domain.AlertRule{
		Type: domain.RuleStatus, SourceKind: domain.SourceConnector, SignalKey: "guest.running",
		Config: domain.AlertRuleConfig{HoldSeconds: pointer(0), MinSamples: pointer(1)},
	})
	home := f.connector("Home")

	f.poll(home, domain.StatusOK, state("guest.running", "qemu/1", false), state("guest.running", "qemu/2", true))
	assert.Equal(t, "qemu/1 is not running", one(t, f.settle()).Title)

	f.wait(10 * time.Minute)
	f.poll(home, domain.StatusError)
	assert.Equal(t, domain.PhaseFiring, f.phase(rule.ID, "qemu/1"), "nothing is known without an answer")

	f.poll(home, domain.StatusOK)
	assert.Equal(t, domain.PhaseFiring, f.phase(rule.ID, "qemu/1"), "it may be back soon")
	assert.Empty(t, f.phase(rule.ID, "qemu/2"))

	f.wait(10 * time.Minute)
	f.poll(home, domain.StatusOK)
	assert.Equal(t, "qemu/1 is not reported any more", one(t, f.settle()).Title)
	assert.Empty(t, f.phase(rule.ID, "qemu/1"))
	assert.Empty(t, f.firing())
}

func TestAPluginThatPanicsDoesNotStopTheMeasuring(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.rule(domain.AlertRule{
		Type: domain.RuleThreshold, SourceKind: domain.SourceConnector, SignalKey: "x", Config: domain.AlertRuleConfig{FireValue: pointer(1.0)},
	})
	home := f.connector("Home")

	f.pollRaw(home, domain.StatusOK, json.RawMessage(`{"Panic":true}`))

	latest, err := f.store.LatestSnapshots(t.Context(), domain.SourceConnector, []uuid.UUID{home.ID})
	require.NoError(t, err)
	assert.Len(t, latest, 1)
}

func TestExpiryMilestones(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.rule(domain.AlertRule{Type: domain.RuleExpiry, SourceKind: domain.SourceConnector, SignalKey: "key_expiry", Severity: domain.SeverityCritical})
	home := f.connector("Home")
	ends := start.Add(20 * 24 * time.Hour)

	var said []string

	poll := func(at time.Time) {
		f.poll(home, domain.StatusOK, ending(at))
		f.tick()

		for _, message := range f.settle() {
			said = append(said, string(message.Event)+": "+message.Items[0].Title)
		}
	}

	for f.clock().Before(ends) {
		poll(ends)
		f.wait(6*time.Hour - window)
		// Nothing is remembered but what is stored.
		f = f.restart()
	}

	assert.Equal(t, []string{
		"fire: laptop: Key expires in 13 days", "renotify: laptop: Key expires in 7 days",
		"renotify: laptop: Key expires in 3 days", "renotify: laptop: Key expires in 1 day",
	}, said)

	said = nil

	poll(f.clock().Add(90 * 24 * time.Hour))
	assert.Equal(t, []string{"resolve: laptop: renewed, 90 days left"}, said)

	said = nil

	poll(f.clock().Add(2 * 24 * time.Hour))
	assert.Equal(t, []string{"fire: laptop: Key expires in 2 days"}, said, "it begins anew")
}

func TestAnEndComesCloserWithoutBeingMeasured(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.rule(domain.AlertRule{Type: domain.RuleExpiry, SourceKind: domain.SourceConnector, SignalKey: "key_expiry"})
	home := f.connector("Home")

	f.poll(home, domain.StatusOK, ending(start.Add(15*24*time.Hour)))
	f.tick()
	assert.Empty(t, f.settle())

	f.wait(36 * time.Hour)
	f.tick()
	assert.Equal(t, "laptop: Key expires in 13 days", one(t, f.settle()).Title)

	f.tick()
	assert.Empty(t, f.settle())

	f.wait(7 * 24 * time.Hour)
	f.tick()
	assert.Equal(t, "Still: laptop: Key expires in 6 days", one(t, f.settle()).Title)
}

func TestNoData(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.rule(domain.AlertRule{Type: domain.RuleNoData, SourceKind: domain.SourceBookmark})
	films := f.bookmark("films")

	f.up(films)
	f.wait(3 * time.Minute)
	f.tick()
	assert.Empty(t, f.settle(), "three times as long as usual is not too long yet")

	f.tick()
	assert.Equal(t, domain.PhaseNoData, f.phase(rule.ID, ""))

	message := one(t, f.settle())
	assert.Equal(t, "No data from films", message.Title)

	f.tick()
	assert.Empty(t, f.settle())

	f.down(films)
	assert.Equal(t, "films sends data again", one(t, f.settle()).Title, "bad news is data too")
}

func TestAStartIsNoSilence(t *testing.T) {
	t.Parallel()

	first := newFixture(t)
	first.rule(domain.AlertRule{Type: domain.RuleNoData, SourceKind: domain.SourceBookmark})
	films := first.bookmark("films")
	first.up(films)

	// The server was off for a night.
	first.wait(9 * time.Hour)
	f := first.restart()
	f.tick()
	assert.Empty(t, f.firing())
}

func TestNoDataOfAPart(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.rule(domain.AlertRule{Type: domain.RuleNoData, SourceKind: domain.SourceConnector, SignalKey: "node.online"})
	home := f.connector("Home")
	both := []domain.Signal{state("node.online", "pve-1", true), state("node.online", "pve-2", true)}

	f.poll(home, domain.StatusOK, both...)

	// The connector is down for long. Its parts are silent because of that alone.
	for range 10 {
		f.wait(time.Minute)
		f.poll(home, domain.StatusError)
		f.tick()
	}

	assert.Empty(t, f.settle())
	assert.Empty(t, f.firing())

	// It is back, and one part is not. That silence begins now.
	f.poll(home, domain.StatusOK, both[0])
	f.tick()
	assert.Empty(t, f.firing())

	for range 3 {
		f.wait(time.Minute)
		f.poll(home, domain.StatusOK, both[0])
		f.tick()
	}

	message := one(t, f.settle())
	assert.Equal(t, []string{"No data from pve-2"}, titles(message))
	assert.Equal(t, domain.PhaseOK, f.phase(rule.ID, "pve-1"))

	f.poll(home, domain.StatusOK, both...)
	assert.Equal(t, "pve-2 sends data again", one(t, f.settle()).Title)
}

func TestAConnectorThatIsDownIsOneAlert(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceConnector, Severity: domain.SeverityCritical})
	f.rule(domain.AlertRule{Type: domain.RuleNoData, SourceKind: domain.SourceConnector, SignalKey: "node.online"})
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceConnector, SignalKey: "node.online"})
	home := f.connector("Home")

	f.poll(home, domain.StatusOK, state("node.online", "pve-1", true), state("node.online", "pve-2", true))

	var messages []domain.AlertMessage

	for range 20 {
		f.wait(time.Minute)
		f.poll(home, domain.StatusError)
		f.tick()
		messages = append(messages, f.sent()...)
	}

	assert.Equal(t, []string{"Home is down"}, titles(one(t, messages)))
}

func TestAssertions(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.rule(domain.AlertRule{Type: domain.RuleAssertion, SourceKind: domain.SourceBookmark, Config: domain.AlertRuleConfig{HoldSeconds: pointer(0), MinSamples: pointer(1)}})
	films := f.bookmark("films")

	f.probe(films, domain.StatusOK, `{}`)
	assert.Empty(t, f.settle(), "nothing is expected of it")

	f.probe(films, domain.StatusDegraded, `{"assertions_passed":false,"assertion_error":"no healthy","reason":"no healthy"}`)

	message := one(t, f.settle())
	assert.Equal(t, "films does not answer as expected", message.Title)
	assert.Equal(t, "no healthy", message.Items[0].Detail)

	f.probe(films, domain.StatusOK, `{"assertions_passed":true}`)
	assert.Equal(t, "films answers as expected again", one(t, f.settle()).Title)
}

func TestCriticalAlertsAreSentAgain(t *testing.T) {
	t.Parallel()

	for severity, times := range map[domain.AlertSeverity]int{domain.SeverityCritical: 3, domain.SeverityWarning: 1} {
		t.Run(string(severity), func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.channel("pager", "Mine")
			f.downRule(severity)
			films := f.bookmark("films")

			f.breakDown(films)

			var messages []domain.AlertMessage

			for range 9 * 6 {
				f.down(films)
				f.tick()
				messages = append(messages, f.settle()...)
				f.wait(10*time.Minute - window)
			}

			require.Len(t, messages, times)

			if times > 1 {
				assert.Equal(t, domain.AlertRenotify, messages[1].Event)
				assert.Equal(t, "Still: films is down", messages[1].Title)
			}
		})
	}
}

func TestWhatWaitsForLongIsLookedAtBeforeItFires(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.downRule(domain.SeverityCritical)
	films := f.bookmark("films")

	f.down(films)
	eventually(t, "it is looked at again", func() bool { return f.prober.count() == 1 })
	f.wait(10 * time.Second)
	f.down(films)
	f.tick()
	time.Sleep(5 * time.Millisecond)
	assert.Equal(t, 1, f.prober.count())

	// The next probe may be an hour away.
	f.wait(2 * time.Minute)
	f.tick()
	eventually(t, "it is looked at once more", func() bool { return f.prober.count() == 2 })
	assert.Empty(t, f.firing(), "only what is measured can make it fire")
}

func TestWhatNobodyWatchesAnyMore(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.downRule(domain.SeverityCritical)
	films, music, books := f.bookmark("films"), f.bookmark("music"), f.bookmark("books")
	f.breakDown(films, music, books)
	require.Len(t, one(t, f.settle()).Items, 3)

	// One is not checked any more, and one was deleted by a version that knows nothing of alerts.
	music.Probe.Type = domain.ProbeNone
	_, err := f.store.UpdateBookmark(t.Context(), music)
	require.NoError(t, err)
	require.NoError(t, f.store.DeleteBookmark(t.Context(), films.ID))

	f.tick()
	assert.Empty(t, f.settle(), "nobody has to be told")

	firing := f.firing()
	require.Len(t, firing, 1)
	assert.Equal(t, books.ID, firing[0].SourceID)
}

func TestForget(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	all := f.downRule(domain.SeverityCritical)
	films, music := f.bookmark("films"), f.bookmark("music")
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Scope: domain.ScopeSingle, SourceID: films.ID})
	f.breakDown(films, music)
	f.settle()
	require.Len(t, f.firing(), 3)

	require.NoError(t, f.store.InTx(t.Context(), func(tx ports.Store) error {
		_, err := f.Forget(t.Context(), tx, domain.SourceBookmark, films.ID)

		return err
	}))

	firing := f.firing()
	require.Len(t, firing, 1)
	assert.Equal(t, music.ID, firing[0].SourceID)

	rules, err := f.Rules(t.Context())
	require.NoError(t, err)
	require.Len(t, rules, 1, "a rule about it alone goes with it")
	assert.Equal(t, all.ID, rules[0].ID)
	assert.Equal(t, 1, rules[0].Firing)
	assert.Empty(t, f.settle())
}

func TestASnapshotAndItsAlertsAreOneThing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, Config: domain.AlertRuleConfig{HoldSeconds: pointer(0), MinSamples: pointer(1)}})
	films := f.bookmark("films")
	broken := errors.New("the connection broke off")

	err := f.store.InTx(t.Context(), func(tx ports.Store) error {
		snapshot, err := tx.AddSnapshot(t.Context(), domain.Snapshot{
			SourceKind: domain.SourceBookmark, SourceID: films.ID, Status: domain.StatusError, RecordedAt: f.clock(),
		})
		if err != nil {
			return err
		}

		if _, err := f.Observe(t.Context(), tx, domain.Observation{Snapshot: snapshot, Bookmark: &films}); err != nil {
			return err
		}

		pending, err := tx.PendingAlertDeliveries(t.Context(), 10)
		if err != nil {
			return err
		}

		assert.Len(t, pending, 1)

		return broken
	})
	require.ErrorIs(t, err, broken)
	assert.Empty(t, f.firing())
	assert.Empty(t, f.settle())
}
