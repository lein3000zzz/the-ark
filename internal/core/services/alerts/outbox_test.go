package alerts_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
)

func (f *fixture) pending() []domain.AlertDelivery {
	f.t.Helper()

	pending, err := f.store.PendingAlertDeliveries(f.t.Context(), 1000)
	require.NoError(f.t, err)

	return pending
}

func (f *fixture) quiet(on bool) {
	f.t.Helper()

	_, err := f.SaveSettings(f.t.Context(), domain.Client{}, f.actor(), alerts.SettingsInput{Settings: alerts.Settings{
		QuietHours: domain.QuietHours{Enabled: on, Start: "23:00", End: "08:00", Timezone: "Europe/Berlin"},
	}})
	require.NoError(f.t, err)
}

func (f *fixture) at(hour, minute int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	zone, err := time.LoadLocation("Europe/Berlin")
	require.NoError(f.t, err)

	next := f.now.In(zone)
	next = time.Date(next.Year(), next.Month(), next.Day(), hour, minute, 0, 0, zone)

	if next.Before(f.now) {
		next = next.AddDate(0, 0, 1)
	}

	f.now = next.UTC()
}

func TestAHostFailureIsOneMessage(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.downRule(domain.SeverityWarning)
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceConnector, Severity: domain.SeverityCritical})
	home := f.connector("Home")

	var services []domain.Bookmark
	for i := range 9 {
		services = append(services, f.bookmark(fmt.Sprintf("service-%d", i)))
	}

	for range 3 {
		f.poll(home, domain.StatusError)

		for _, service := range services {
			f.down(service)
			// They are not found out at the same moment.
			f.wait(time.Second)
		}

		f.wait(time.Minute)
	}

	message := one(t, f.settle())
	assert.Len(t, message.Items, 10)
	assert.Equal(t, domain.SeverityCritical, message.Severity, "that of the worst")
	assert.Equal(t, "10 alerts: Home is down, service-0 is down, service-1 is down and 7 more", message.Title)
	assert.Len(t, f.firing(), 10)

	f.poll(home, domain.StatusOK)

	for _, service := range services {
		f.up(service)
		f.wait(time.Second)
	}

	message = one(t, f.settle())
	assert.Equal(t, domain.AlertResolve, message.Event)
	assert.Len(t, message.Items, 10)
	assert.Contains(t, message.Title, "10 alerts are over")
}

func TestQuietHours(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.quiet(true)
	f.downRule(domain.SeverityWarning)
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceConnector, Severity: domain.SeverityCritical})
	films, music, home := f.bookmark("films"), f.bookmark("music"), f.connector("Home")

	f.at(23, 30)
	f.breakDown(films, music)
	assert.Empty(t, f.settle(), "a warning waits")
	assert.Len(t, f.pending(), 2)

	for range 4 {
		f.poll(home, domain.StatusError)
		f.wait(time.Minute)
	}

	assert.Equal(t, "Home is down", one(t, f.settle()).Title, "what is critical does not")

	f.up(films)
	assert.Empty(t, f.settle())

	f.at(7, 59)
	assert.Empty(t, f.sent())

	// A restart in between loses nothing.
	f = f.restart()

	f.at(8, 0)

	digest := one(t, f.sent())
	assert.Equal(t, domain.AlertDigest, digest.Event)
	assert.Equal(t, []string{"films is down", "music is down"}, titles(digest))
	assert.Equal(t, "While it was quiet: films is down (over), music is down", digest.Title)
	assert.Contains(t, digest.Text, "films is down (Media), over after")

	for _, item := range digest.Items {
		assert.Equal(t, item.Title == "films is down", item.ResolvedAt != nil, item.Title)
	}

	f.wait(time.Hour)
	f.up(music)
	assert.Equal(t, "music is back", one(t, f.settle()).Title)
	assert.Empty(t, f.pending())
}

func TestQuietHoursThatAreTurnedOff(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.quiet(true)
	f.downRule(domain.SeverityWarning)
	films := f.bookmark("films")

	f.at(23, 30)
	f.breakDown(films)
	assert.Empty(t, f.settle())

	f.quiet(false)
	assert.Equal(t, domain.AlertDigest, one(t, f.sent()).Event)
}

func TestSendingIsTriedAgain(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")
	f.downRule(domain.SeverityCritical)
	films := f.bookmark("films")

	f.pager.failWith(errRefused)
	f.breakDown(films)
	f.settle()

	pending := f.pending()
	require.Len(t, pending, 1)
	assert.Equal(t, 1, pending[0].Attempts)
	assert.Equal(t, "connection refused", pending[0].LastError)

	saved, err := f.store.AlertChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	assert.Equal(t, "connection refused", saved.LastError)

	// It is over before anyone was told.
	f.up(films)
	f.settle()
	assert.Len(t, f.pending(), 2)

	f = f.restart()
	f.pager.failWith(nil)
	f.wait(time.Minute)

	messages := f.sent()
	require.Len(t, messages, 2, "neither is lost")
	assert.Equal(t, domain.AlertFire, messages[0].Event)
	assert.Equal(t, domain.AlertResolve, messages[1].Event)
	assert.Empty(t, f.pending())

	saved, err = f.store.AlertChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	assert.Empty(t, saved.LastError)
	assert.NotNil(t, saved.LastSentAt)
}

func TestSendingIsGivenUp(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		err    error
		linked bool
	}{
		"in the end":         {errRefused, true},
		"as it is of no use": {domain.Invalid("no such chat"), true},
		"as the chat is gone": {
			fmt.Errorf("%w: blocked", domain.ErrChatGone), false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			channel := f.channel("pager", "Mine")
			f.downRule(domain.SeverityWarning)

			f.pager.failWith(test.err)
			f.breakDown(f.bookmark("films"))
			f.settle()

			for range 12 {
				f.wait(5 * time.Hour)
				f.sent()
			}

			assert.Empty(t, f.pending())

			channels, err := f.Channels(t.Context())
			require.NoError(t, err)
			assert.Equal(t, channel.ID, channels[0].ID)
			assert.NotEmpty(t, channels[0].LastError)
			assert.Equal(t, test.linked, channels[0].Chat != nil)
		})
	}
}

func TestARateLimitIsHeeded(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.downRule(domain.SeverityWarning)

	f.pager.failWith(&domain.RateLimitError{RetryAfter: 10 * time.Minute})
	f.breakDown(f.bookmark("films"))
	f.settle()
	f.pager.failWith(nil)

	f.wait(9 * time.Minute)
	assert.Empty(t, f.sent())
	f.wait(time.Minute)
	assert.Len(t, f.sent(), 1)
}

func TestNoErrorHasACredentialInIt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")
	f.downRule(domain.SeverityWarning)
	f.pager.failWith(fmt.Errorf("POST https://api.example.com/%s/send: refused", botToken))
	f.breakDown(f.bookmark("films"))
	f.settle()

	saved, err := f.store.AlertChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	assert.Contains(t, saved.LastError, "refused")
	assert.NotContains(t, saved.LastError, botToken)
	assert.NotContains(t, f.pending()[0].LastError, botToken)

	_, failure, err := f.TestChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	require.Error(t, failure)
	assert.NotContains(t, failure.Error(), botToken)

	f.pager.failWith(nil)

	result, failure, err := f.TestChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	require.NoError(t, failure)
	assert.NotContains(t, result.Message, botToken)
}

func TestWhereItGoes(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	mine := f.channel("pager", "Mine")
	horn := f.channel("horn", "Horn")
	films := f.bookmark("films")

	f.downRule(domain.SeverityWarning)
	f.breakDown(films)
	assert.Len(t, f.settle(), 1)
	assert.Len(t, f.other.take(), 1, "a rule that names no channel goes to all of them")

	f.up(films)
	f.settle()
	f.other.take()

	named := f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceBookmark, ChannelIDs: []uuid.UUID{horn.ID}})
	rules, err := f.Rules(t.Context())
	require.NoError(t, err)
	require.NoError(t, f.DeleteRule(t.Context(), domain.Client{}, f.actor(), rules[0].ID))

	f.breakDown(films)
	assert.Empty(t, f.settle())
	assert.Len(t, f.other.take(), 1)

	// Without its only channel, it goes to those there are.
	require.NoError(t, f.DeleteChannel(t.Context(), domain.Client{}, f.actor(), horn.ID))

	rules, err = f.Rules(t.Context())
	require.NoError(t, err)
	assert.Equal(t, named.ID, rules[0].ID)
	assert.Empty(t, rules[0].ChannelIDs)

	f.up(films)
	assert.Empty(t, f.settle(), "nobody who is there heard of the beginning")
	f.breakDown(films)
	assert.Len(t, f.settle(), 1)
	f.up(films)
	assert.Len(t, f.settle(), 1)

	_, err = f.UpdateChannel(t.Context(), domain.Client{}, f.actor(), mine.ID, alerts.ChannelInput{Name: "Mine"})
	require.NoError(t, err)
	f.breakDown(films)
	assert.Empty(t, f.settle())
	assert.Empty(t, f.pending(), "nothing waits for a channel that is off")
}

func TestAChannelThatComesLaterHearsOfWhatGoesOn(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.downRule(domain.SeverityWarning)
	f.breakDown(f.bookmark("films"))
	require.Len(t, f.firing(), 1)

	f.channel("pager", "Mine")
	f.tick()
	assert.Equal(t, "films is down", one(t, f.settle()).Title)
	f.tick()
	assert.Empty(t, f.settle())
}

func TestMutes(t *testing.T) {
	t.Parallel()

	for name, mute := range map[string]func(f *fixture, rule uuid.UUID, about domain.Bookmark) error{
		"everything": func(f *fixture, _ uuid.UUID, _ domain.Bookmark) error {
			_, err := f.MuteAll(f.t.Context(), time.Hour)

			return err
		},
		"the source": func(f *fixture, _ uuid.UUID, about domain.Bookmark) error {
			_, err := f.AddMute(f.t.Context(), domain.AuditEntry{Action: domain.AuditAlertMuted}, domain.AlertMute{
				Scope: domain.MuteSource, SourceKind: domain.SourceBookmark, SourceID: about.ID,
			}, time.Hour)

			return err
		},
		"the rule": func(f *fixture, rule uuid.UUID, _ domain.Bookmark) error {
			_, err := f.MuteRule(f.t.Context(), domain.Client{}, f.actor(), rule, time.Hour)

			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.channel("pager", "Mine")
			rule := f.downRule(domain.SeverityCritical)
			films := f.bookmark("films")

			require.NoError(t, mute(f, rule.ID, films))
			f.breakDown(films)
			f.tick()
			assert.Equal(t, domain.PhaseFiring, f.phase(rule.ID, ""), "it is watched all the same")
			assert.Empty(t, f.settle())

			f.up(films)
			assert.Empty(t, f.settle(), "nor is anyone told that it is over")

			f.breakDown(films)
			f.wait(time.Hour)
			f.down(films)
			f.tick()
			assert.Equal(t, domain.AlertFire, one(t, f.settle()).Event, "what still goes on after the mute is told then")

			f.up(films)
			assert.Len(t, f.settle(), 1)
		})
	}
}

func TestMuteAnIncidentUntilItIsOver(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")
	rule := f.downRule(domain.SeverityCritical)
	films, music, books := f.bookmark("films"), f.bookmark("music"), f.bookmark("books")

	f.breakDown(films, music)
	require.Len(t, one(t, f.settle()).Items, 2)
	f.breakDown(books)
	require.Len(t, one(t, f.settle()).Items, 1)

	var about uuid.UUID

	// What the channel said about the first message.
	message := domain.AlertRefs{"message_id": "1", "config": f.pager.config}

	for _, incident := range f.firing() {
		if incident.SourceID == films.ID {
			about = incident.ID
		}
	}

	muted, err := f.MuteIncident(t.Context(), channel.ID, about, message, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, muted, "both that were in the message")

	f.wait(5 * time.Hour)
	f.tick()
	assert.Equal(t, []string{"books is down"}, titles(one(t, f.settle())), "only the other is sent again")

	f.up(films)
	f.up(music)
	assert.Empty(t, f.settle())

	states, err := f.store.AlertStates(t.Context())
	require.NoError(t, err)

	for _, state := range states {
		assert.False(t, state.MuteUntilRecovered, "it ends by itself")
	}

	f.breakDown(films)
	assert.Equal(t, "films is down", one(t, f.settle()).Title)

	_, err = f.MuteIncident(t.Context(), channel.ID, about, message, time.Hour)
	require.ErrorIs(t, err, domain.ErrNotFound, "that one is over")
	assert.Equal(t, 2, mustRule(t, f, rule.ID).Firing)
}

func TestAReminderKeepsTheFirstMessage(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")
	f.downRule(domain.SeverityWarning)
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceConnector, Severity: domain.SeverityCritical})
	films, home := f.bookmark("films"), f.connector("Home")

	for range 3 {
		f.down(films)
		f.poll(home, domain.StatusError)
		f.wait(time.Minute)
	}

	require.Len(t, one(t, f.settle()).Items, 2)

	first := domain.AlertRefs{"message_id": "1", "config": f.pager.config}
	about := f.firing()[0].ID

	if f.firing()[0].SourceKind != domain.SourceConnector {
		about = f.firing()[1].ID
	}

	f.wait(4 * time.Hour)
	f.tick()
	assert.Equal(t, domain.AlertRenotify, one(t, f.settle()).Event)

	f.poll(home, domain.StatusOK)

	over := one(t, f.settle())
	assert.Equal(t, "1", over.Items[0].Refs["message_id"], "it answers the first message, not the reminder")

	muted, err := f.MuteIncident(t.Context(), channel.ID, about, domain.AlertRefs{"message_id": "2", "config": f.pager.config}, 0)
	require.ErrorIs(t, err, domain.ErrNotFound, "the second message was about one thing, which is over")
	assert.Zero(t, muted)

	muted, err = f.MuteIncident(t.Context(), channel.ID, about, first, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, muted, "the first one still has something in it that fires")
}

func TestNoReminderAfterTheEnd(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.downRule(domain.SeverityCritical)
	films := f.bookmark("films")
	f.breakDown(films)
	f.settle()

	f.pager.failWith(errRefused)
	f.wait(4 * time.Hour)
	f.tick()

	for range 5 {
		f.settle()
		f.wait(5 * time.Minute)
	}

	require.Len(t, f.pending(), 1, "the reminder is tried again")

	f.pager.failWith(nil)
	f.up(films)

	messages := f.settle()

	for range 10 {
		f.wait(time.Hour)

		messages = append(messages, f.sent()...)
	}

	assert.Equal(t, "films is back", one(t, messages).Title, "that is the last word")
	assert.Empty(t, f.pending())
}

func TestAnEndGoesToWhoeverHeardOfTheBeginning(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	first := f.channel("pager", "Mine")
	rule := f.downRule(domain.SeverityWarning)
	films := f.bookmark("films")

	f.breakDown(films)
	require.Len(t, f.settle(), 1)

	// Another channel comes, and takes the place of the first one.
	horn := f.channel("horn", "Horn")
	edit := rule.AlertRule
	edit.ChannelIDs = []uuid.UUID{horn.ID}
	_, err := f.UpdateRule(t.Context(), domain.Client{}, f.actor(), edit)
	require.NoError(t, err)

	f.up(films)
	assert.Equal(t, "films is back", one(t, f.settle()).Title)
	assert.Empty(t, f.other.take(), "it never heard that anything was wrong")

	// A beginning that never arrived.
	edit.ChannelIDs = []uuid.UUID{first.ID}
	_, err = f.UpdateRule(t.Context(), domain.Client{}, f.actor(), edit)
	require.NoError(t, err)
	f.breakDown(films)
	f.up(films)
	f.pager.failWith(domain.Invalid("too long"))
	f.settle()
	f.pager.failWith(nil)
	assert.Empty(t, f.settle())
	assert.Empty(t, f.pending())
}

func TestTheMuteEndsWithWhatWasBad(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.downRule(domain.SeverityCritical)
	films, music := f.bookmark("films"), f.bookmark("music")
	f.breakDown(films)
	f.settle()

	_, err := f.MuteRule(t.Context(), domain.Client{}, f.actor(), rule.ID, 0)
	require.NoError(t, err)

	f.tick()
	assert.True(t, mustRule(t, f, rule.ID).MuteUntilRecovered)

	// It does not get well. It goes away.
	require.NoError(t, f.store.DeleteBookmark(t.Context(), films.ID))
	f.tick()
	assert.False(t, mustRule(t, f, rule.ID).MuteUntilRecovered)

	f.breakDown(music)
	assert.Equal(t, "music is down", one(t, f.settle()).Title)
}

func TestMilestonesDuringAMuteAreOwed(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.rule(domain.AlertRule{Type: domain.RuleExpiry, SourceKind: domain.SourceConnector, SignalKey: "key_expiry"})
	home, ends := f.connector("Home"), start.Add(12*24*time.Hour+12*time.Hour)

	f.poll(home, domain.StatusOK, ending(ends))
	require.Len(t, f.settle(), 1)

	_, err := f.MuteRule(t.Context(), domain.Client{}, f.actor(), rule.ID, 11*24*time.Hour)
	require.NoError(t, err)

	for range 10 {
		f.wait(24 * time.Hour)
		f.poll(home, domain.StatusOK, ending(ends))
		f.tick()
		assert.Empty(t, f.settle())
	}

	f.wait(24 * time.Hour)
	f.tick()
	assert.Equal(t, "laptop: Key expires in 2 days", one(t, f.settle()).Title, "as it was last seen")
	f.tick()
	assert.Empty(t, f.settle())
}

func TestWhatIsHeldBackDoesNotHideWhatIsNot(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")
	f.quiet(true)
	f.at(23, 30)

	held := make([]domain.AlertDelivery, 6000)
	for i := range held {
		held[i] = domain.AlertDelivery{
			ID: uuid.New(), ChannelID: channel.ID, Event: domain.AlertFire, Severity: domain.SeverityWarning, GroupKey: domain.GroupDigest,
			Status: domain.DeliveryPending, NextAttemptAt: f.clock(), CreatedAt: f.clock(),
		}
	}

	require.NoError(t, f.store.AddAlertDeliveries(t.Context(), held))
	f.downRule(domain.SeverityCritical)
	f.breakDown(f.bookmark("films"))
	assert.Equal(t, "films is down", one(t, f.settle()).Title)
}

func TestAChannelThatHangsHoldsUpNoOther(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.channel("horn", "Horn")
	f.downRule(domain.SeverityCritical)

	release := make(chan struct{})
	f.pager.hold(release)

	ctx, stop := contextWithStop(t)
	ended := make(chan struct{})

	go func() {
		defer close(ended)

		f.Run(ctx)
	}()

	for _, name := range []string{"films", "music"} {
		f.breakDown(f.bookmark(name))
		f.wait(window)
		eventually(t, name, func() bool { return len(f.other.take()) == 1 })
	}

	close(release)
	eventually(t, "the other gets both in the end", func() bool {
		f.pager.mu.Lock()
		defer f.pager.mu.Unlock()

		return len(f.pager.messages) == 2
	})
	stop()
	<-ended
}

func TestANewChatIsNotUnlinkedForTheOldOne(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")
	f.downRule(domain.SeverityWarning)
	f.breakDown(f.bookmark("films"))
	f.wait(window)

	release := make(chan struct{})
	f.pager.hold(release)
	f.pager.failWith(fmt.Errorf("%w: blocked", domain.ErrChatGone))

	done := make(chan struct{})

	go func() {
		defer close(done)

		_, _ = f.Dispatch(t.Context())
	}()

	eventually(t, "it is on its way", func() bool { return len(f.pending()) == 1 && f.pending()[0].Attempts == 1 })
	require.NoError(t, f.link(channel.ID, "4712", "grace"))
	close(release)
	<-done

	channels, err := f.Channels(t.Context())
	require.NoError(t, err)
	require.NotNil(t, channels[0].Chat)
	assert.Equal(t, "grace", channels[0].Chat.Name)
}

func TestThatAChannelCannotListenStaysKnown(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := f.channel("pager", "Mine")
	last := func() string {
		channels, err := f.Channels(t.Context())
		require.NoError(t, err)

		return channels[0].LastError
	}

	f.Trouble(t.Context(), channel.ID, "another program reads this")
	_, failure, err := f.TestChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	require.NoError(t, failure)
	assert.Equal(t, "another program reads this", last(), "that it can send does not change that")

	f.Trouble(t.Context(), channel.ID, "")
	assert.Empty(t, last())
}

func TestAnOutageOfEverythingIsNotLookedAtAllAtOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.downRule(domain.SeverityWarning)

	for i := range 60 {
		f.down(f.bookmark(fmt.Sprintf("service-%d", i)))
	}

	eventually(t, "each is looked at", func() bool { return f.prober.count() == 60 })
	assert.LessOrEqual(t, f.prober.most.Load(), int32(4))
}

func TestPartsOfWhatIsDownAreNotAskedAfter(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceConnector, SignalKey: "node.online"})
	home := f.connector("Home")
	f.poll(home, domain.StatusOK, state("node.online", "pve-1", false))
	eventually(t, "it is looked at again", func() bool { return f.prober.count() == 1 })

	for range 20 {
		f.wait(time.Minute)
		f.poll(home, domain.StatusError)
		f.tick()
	}

	f.Close()
	assert.Equal(t, 1, f.prober.count())
}

func mustRule(t *testing.T, f *fixture, id uuid.UUID) alerts.RuleView {
	t.Helper()

	rules, err := f.Rules(t.Context())
	require.NoError(t, err)

	for _, rule := range rules {
		if rule.ID == id {
			return rule
		}
	}

	require.Fail(t, "there is no such rule")

	return alerts.RuleView{}
}

func TestMuteARuleUntilItIsOver(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.downRule(domain.SeverityWarning)
	films, music := f.bookmark("films"), f.bookmark("music")

	_, err := f.MuteRule(t.Context(), domain.Client{}, f.actor(), rule.ID, 0)
	require.Error(t, err, "there is nothing to wait for")

	f.breakDown(films)
	f.settle()

	_, err = f.MuteRule(t.Context(), domain.Client{}, f.actor(), rule.ID, 0)
	require.NoError(t, err)

	f.breakDown(music)
	assert.Empty(t, f.settle())

	f.up(films)
	assert.True(t, mustRule(t, f, rule.ID).MuteUntilRecovered, "the other is still down")
	f.up(music)
	assert.False(t, mustRule(t, f, rule.ID).MuteUntilRecovered)
	assert.Empty(t, f.settle())

	f.breakDown(music)
	assert.Len(t, f.settle(), 1)
}

func TestUnmute(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.downRule(domain.SeverityWarning)

	_, err := f.MuteAll(t.Context(), time.Hour)
	require.NoError(t, err)
	until, err := f.MuteAll(t.Context(), 8*time.Hour)
	require.NoError(t, err)

	mutes, err := f.Mutes(t.Context())
	require.NoError(t, err)
	require.Len(t, mutes, 1, "one takes the place of the other")
	assert.True(t, mutes[0].Until.Equal(until))

	overview, err := f.Overview(t.Context())
	require.NoError(t, err)
	require.NotNil(t, overview.MutedUntil)

	require.NoError(t, f.UnmuteAll(t.Context()))
	require.NoError(t, f.UnmuteAll(t.Context()))

	mutes, err = f.Mutes(t.Context())
	require.NoError(t, err)
	assert.Empty(t, mutes)

	f.breakDown(f.bookmark("films"))
	_, err = f.MuteIncident(t.Context(), uuid.Nil, f.firing()[0].ID, nil, time.Hour)
	require.NoError(t, err)

	views, err := f.IncidentViews(t.Context(), domain.IncidentFiring, time.Time{}, 10)
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.NotNil(t, views[0].MutedUntil)

	_, err = f.MuteRule(t.Context(), domain.Client{}, f.actor(), rule.ID, time.Hour)
	require.NoError(t, err)
	_, err = f.UnmuteRule(t.Context(), domain.Client{}, f.actor(), rule.ID)
	require.NoError(t, err)
	assert.Nil(t, mustRule(t, f, rule.ID).MutedUntil)

	views, err = f.IncidentViews(t.Context(), domain.IncidentFiring, time.Time{}, 10)
	require.NoError(t, err)
	assert.Nil(t, views[0].MutedUntil)

	for _, length := range []time.Duration{-time.Hour, 0, domain.MaxMute + time.Second} {
		_, err := f.MuteAll(t.Context(), length)
		require.Error(t, err)
	}
}

func TestArkEvents(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")

	event := domain.ArkEvent{Kind: domain.ArkNewSignIn, Summary: "New sign-in to The Ark", Detail: "Firefox on Linux", At: f.clock()}

	rule := f.rule(domain.AlertRule{Type: domain.RuleArkEvent, SourceKind: domain.SourceArk, SignalKey: domain.ArkNewSignIn, Severity: domain.SeverityCritical})
	f.downRule(domain.SeverityCritical)

	f.Raise(t.Context(), event)
	f.Raise(t.Context(), domain.ArkEvent{Kind: domain.ArkUpdateFailed, Summary: "Something else"})
	eventually(t, "it is in the outbox", func() bool { return len(f.pending()) == 1 })

	f.breakDown(f.bookmark("films"))

	messages := f.settle()
	require.Len(t, messages, 2, "what happened is not mixed with what goes on")

	for _, message := range messages {
		if message.Items[0].Instant {
			assert.Equal(t, "New sign-in to The Ark", message.Title)
			assert.Equal(t, "Firefox on Linux", message.Items[0].Detail)
		}
	}

	incidents, err := f.Incidents(t.Context(), domain.IncidentResolved, time.Time{}, 10)
	require.NoError(t, err)
	require.Len(t, incidents, 1)
	assert.Equal(t, domain.SourceArk, incidents[0].SourceKind)
	assert.Len(t, f.firing(), 1, "it does not go on")

	f.tick()
	assert.Empty(t, f.settle())

	_, err = f.MuteIncident(t.Context(), uuid.Nil, incidents[0].ID, nil, time.Hour)
	require.NoError(t, err)
	assert.NotNil(t, mustRule(t, f, rule.ID).MutedUntil)

	f.Raise(t.Context(), event)
	eventually(t, "it is stored", func() bool {
		incidents, err := f.Incidents(t.Context(), domain.IncidentResolved, time.Time{}, 10)

		return err == nil && len(incidents) == 2
	})
	assert.Empty(t, f.settle())
}

func TestAnEventNobodyAskedFor(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.downRule(domain.SeverityWarning)
	f.Raise(t.Context(), domain.ArkEvent{Kind: domain.ArkNewSignIn, Summary: "New sign-in to The Ark"})
	f.Close()

	incidents, err := f.Incidents(t.Context(), "", time.Time{}, 10)
	require.NoError(t, err)
	assert.Empty(t, incidents)
	assert.Empty(t, f.pending())
}

func TestRunSendsByItself(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.downRule(domain.SeverityCritical)
	f.breakDown(f.bookmark("films"))
	f.wait(window)

	changes := f.hub.Subscribe(t.Context())
	ended := make(chan struct{})
	ctx, stop := contextWithStop(t)

	go func() {
		defer close(ended)

		f.Run(ctx)
	}()

	eventually(t, "it is sent", func() bool { return len(f.pager.take()) == 1 })
	eventually(t, "the pages are told", func() bool { return (<-changes).Kind == domain.EventAlertChanged })

	stop()
	<-ended

	f.pager.mu.Lock()
	defer f.pager.mu.Unlock()

	assert.True(t, f.pager.closed)
	require.NotEmpty(t, f.pager.heard)
	assert.Len(t, f.pager.heard[0], 1)
	assert.Contains(t, string(f.pager.heard[0][0].Secret), botToken)
}

func TestWhatIsOnItsWayIsNotTakenTwice(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	f.downRule(domain.SeverityCritical)
	f.breakDown(f.bookmark("films"))
	f.wait(window)

	// Another process took it, and is gone.
	pending := f.pending()
	pending[0].Attempts, pending[0].NextAttemptAt = 1, f.clock().Add(2*time.Minute)
	require.NoError(t, f.store.InTx(t.Context(), func(tx ports.Store) error { return tx.UpdateAlertDeliveries(t.Context(), pending) }))

	assert.Empty(t, f.sent())
	f.wait(2 * time.Minute)
	assert.Len(t, f.sent(), 1)
}
