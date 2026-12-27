package updates_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/updates"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const adminEmail = "ada@example.com"

func release(version string) domain.Release {
	return domain.Release{
		Version: version, Tag: "v" + version, Title: "The Ark " + version, Notes: "* things",
		URL: "https://github.com/ada/ark/releases/tag/v" + version, PublishedAt: time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC),
	}
}

// github is a source of releases that a test speaks for.
type github struct {
	mu     sync.Mutex
	latest domain.Release
	err    error
	asked  int
}

func (g *github) Latest(context.Context) (domain.Release, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.asked++

	return g.latest, g.err
}

func (g *github) set(latest domain.Release, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.latest, g.err = latest, err
}

func (g *github) times() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.asked
}

// fakeUpdater is an updater whose updates end when a test says so.
type fakeUpdater struct {
	mu    sync.Mutex
	none  bool
	err   error
	job   domain.UpdateJob
	asked []string
}

func (u *fakeUpdater) Configured() bool { return !u.none }

func (u *fakeUpdater) Status(context.Context) (domain.UpdateJob, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	return u.job, u.err
}

func (u *fakeUpdater) Apply(_ context.Context, version string) (domain.UpdateJob, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	u.asked = append(u.asked, version)

	if u.err != nil {
		return domain.UpdateJob{}, u.err
	}

	if u.job.State == domain.UpdateRunning {
		return domain.UpdateJob{}, domain.ErrUpdating
	}

	u.job = domain.UpdateJob{
		State: domain.UpdateRunning, TargetVersion: version, PreviousVersion: "latest", StartedAt: time.Now().UTC(),
	}

	return u.job, nil
}

func (u *fakeUpdater) change(change func(*fakeUpdater)) {
	u.mu.Lock()
	defer u.mu.Unlock()

	change(u)
}

func (u *fakeUpdater) end(state domain.UpdateState, message string) {
	u.change(func(u *fakeUpdater) {
		u.job.State, u.job.Message, u.job.FinishedAt = state, message, time.Now().UTC()
	})
}

type bench struct {
	store   *memstore.Store
	mailbox *memstore.Mailbox
	github  *github
	updater *fakeUpdater
	admin   uuid.UUID
}

func newBench(t *testing.T) *bench {
	t.Helper()

	b := &bench{
		store: memstore.New(), mailbox: &memstore.Mailbox{}, github: &github{latest: release("1.1.0")},
		updater: &fakeUpdater{job: domain.UpdateJob{State: domain.UpdateIdle}}, admin: uuid.New(),
	}
	b.mailbox.Connect(nil)

	_, err := b.store.CreateUser(t.Context(), domain.User{ID: b.admin, Email: adminEmail, Role: domain.RoleAdmin})
	require.NoError(t, err)

	return b
}

// service is one process, of a version. After a restart there is another on the same store.
func (b *bench) service(current string) *updates.Service {
	return updates.New(updates.Options{
		Store: b.store, Releases: b.github, Updater: b.updater, Mailer: b.mailbox, Events: events.New(), Log: logging.Noop(),
		Installation: domain.Installation{Version: current, PublicURL: "https://ark.example.com"}, Interval: 6 * time.Hour,
	})
}

// run is service, running until the function it returns is called.
func (b *bench) run(t *testing.T, current string) (service *updates.Service, stop func()) {
	t.Helper()

	service = b.service(current)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		service.Run(ctx)
	}()

	synctest.Wait()

	return service, func() {
		cancel()
		<-done
	}
}

func (b *bench) subjects() []string {
	var subjects []string
	for _, mail := range b.mailbox.Mails() {
		subjects = append(subjects, mail.Subject)
	}

	return subjects
}

func (b *bench) audited(t *testing.T) []domain.AuditEntry {
	t.Helper()

	entries, err := b.store.AuditPage(t.Context(), 0, domain.MaxAuditPage)
	require.NoError(t, err)

	return entries
}

func status(t *testing.T, service *updates.Service) updates.Status {
	t.Helper()

	status, err := service.Status(t.Context())
	require.NoError(t, err)

	return status
}

func TestStatusBeforeAnything(t *testing.T) {
	t.Parallel()

	b := newBench(t)
	b.updater.none = true

	assert.Equal(t, updates.Status{
		Current: "1.0.0", Job: domain.UpdateJob{State: domain.UpdateIdle}, Notices: domain.UpdateNotices{Available: true, Result: true},
	}, status(t, b.service("1.0.0")))
	assert.Zero(t, b.github.times(), "asking for the status does not ask GitHub")
}

func TestCheckComparesVersions(t *testing.T) {
	t.Parallel()

	for current, available := range map[string]bool{
		"1.0.0": true, "1.1.0-beta.1": true, "1.1.0": false, "1.2.0": false, "dev": false, "": false,
	} {
		b := newBench(t)

		got, err := b.service(current).CheckNow(t.Context())
		require.NoError(t, err)
		assert.Equal(t, available, got.Available, current)
		require.NotNil(t, got.Latest, "a build of its own shows the latest release as well")
		assert.Equal(t, release("1.1.0"), *got.Latest)
		assert.WithinDuration(t, time.Now(), got.CheckedAt, time.Minute)
	}
}

func TestFailedCheckKeepsWhatIsKnown(t *testing.T) {
	t.Parallel()

	b := newBench(t)
	service := b.service("1.0.0")

	_, err := service.CheckNow(t.Context())
	require.NoError(t, err)

	b.github.set(domain.Release{}, errors.New("GitHub is away"))

	got, err := service.CheckNow(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "GitHub is away", got.CheckError)
	assert.True(t, got.Available)

	b.github.set(domain.Release{}, domain.ErrNoRelease)

	got, err = service.CheckNow(t.Context())
	require.NoError(t, err)
	assert.Empty(t, got.CheckError)
	assert.Nil(t, got.Latest)
}

func TestChecksThatSomeoneAsksForAreLimited(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		service := newBench(t).service("1.0.0")

		for range 5 {
			_, err := service.CheckNow(t.Context())
			require.NoError(t, err)
		}

		var limited *domain.RateLimitError

		time.Sleep(time.Minute)

		_, err := service.CheckNow(t.Context())
		require.ErrorAs(t, err, &limited)
		assert.Equal(t, 4*time.Minute, limited.RetryAfter)

		time.Sleep(limited.RetryAfter)

		_, err = service.CheckNow(t.Context())
		require.NoError(t, err)
	})
}

func TestChecksByItself(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		service, stop := b.run(t, "1.0.0")
		assert.Equal(t, 1, b.github.times(), "at the first start")

		time.Sleep(3 * time.Hour)

		_, err := service.CheckNow(t.Context())
		require.NoError(t, err)

		time.Sleep(4 * time.Hour)
		assert.Equal(t, 2, b.github.times(), "someone has asked since")

		time.Sleep(2*time.Hour + time.Minute)
		assert.Equal(t, 3, b.github.times())

		stop()

		_, stop = b.run(t, "1.0.0")
		assert.Equal(t, 3, b.github.times(), "a restart is no reason to ask")

		b.github.set(domain.Release{}, errors.New("GitHub is away"))
		time.Sleep(6 * time.Hour)
		assert.Equal(t, 4, b.github.times())
		time.Sleep(time.Hour)
		assert.Equal(t, 5, b.github.times(), "sooner after a failure")

		stop()
		assert.Empty(t, b.updater.asked, "nothing is ever installed by itself")
	})
}

func TestReleaseIsAnnouncedOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		_, stop := b.run(t, "1.0.0")
		assert.Equal(t, []string{"The Ark 1.1.0 is available"}, b.subjects())
		assert.Equal(t, adminEmail, b.mailbox.Mails()[0].To)

		time.Sleep(25 * time.Hour)
		stop()

		for range 3 {
			_, stop = b.run(t, "1.0.0")
			time.Sleep(7 * time.Hour)
			stop()
		}

		assert.Len(t, b.subjects(), 1)
		assert.Greater(t, b.github.times(), 5)

		b.github.set(release("1.2.0"), nil)

		_, stop = b.run(t, "1.0.0")
		time.Sleep(7 * time.Hour)

		// It was taken back, so the older one is the latest again.
		b.github.set(release("1.1.0"), nil)
		time.Sleep(7 * time.Hour)
		b.github.set(release("1.2.0"), nil)
		time.Sleep(7 * time.Hour)
		stop()

		assert.Equal(t, []string{"The Ark 1.1.0 is available", "The Ark 1.2.0 is available"}, b.subjects())
	})
}

func TestReleaseIsNotAnnounced(t *testing.T) {
	t.Parallel()

	off := false

	for name, test := range map[string]struct {
		current string
		change  func(*testing.T, *bench)
	}{
		"without mail":       {"1.0.0", func(_ *testing.T, b *bench) { b.mailbox = &memstore.Mailbox{} }},
		"when it runs":       {"1.1.0", func(*testing.T, *bench) {}},
		"to a build of dev":  {"dev", func(*testing.T, *bench) {}},
		"when it is too old": {"2.0.0", func(*testing.T, *bench) {}},
		"when turned off": {"1.0.0", func(t *testing.T, b *bench) {
			t.Helper()

			_, err := b.service("1.0.0").SaveNotices(t.Context(), domain.Client{}, b.admin, updates.NoticesPatch{Available: &off})
			require.NoError(t, err)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				b := newBench(t)
				test.change(t, b)

				_, stop := b.run(t, test.current)
				time.Sleep(13 * time.Hour)
				stop()

				assert.Empty(t, b.subjects())
				assert.Greater(t, b.github.times(), 1)
			})
		})
	}
}

func TestReleaseIsAnnouncedWhenMailWorksAgain(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		b.mailbox.Connect(domain.ErrMailFailed)

		_, stop := b.run(t, "1.0.0")
		assert.Empty(t, b.subjects())

		b.mailbox.Connect(nil)
		time.Sleep(7 * time.Hour)
		stop()

		assert.Len(t, b.subjects(), 1)
	})
}

func TestApplyRefuses(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		current string
		version string
		change  func(*bench)
		reason  string
	}{
		"what is no version":  {"1.0.0", "1.1.0; reboot", func(*bench) {}, "not the version of a release"},
		"a pre-release":       {"1.0.0", "1.1.0-rc.1", func(*bench) {}, "not the version of a release"},
		"the tag":             {"1.0.0", "v1.1.0", func(*bench) {}, "not the version of a release"},
		"another version":     {"1.0.0", "1.0.5", func(*bench) {}, "the latest release is 1.1.0"},
		"what runs already":   {"1.1.0", "1.1.0", func(*bench) {}, "1.1.0 runs already"},
		"an older version":    {"1.2.0", "1.1.0", func(*bench) {}, "1.2.0 runs already"},
		"for a build of dev":  {"dev", "1.1.0", func(*bench) {}, "a build of its own"},
		"without an updater":  {"1.0.0", "1.1.0", func(b *bench) { b.updater.none = true }, "no updater is set up"},
		"when nothing is out": {"1.0.0", "1.1.0", func(b *bench) { b.github.set(domain.Release{}, domain.ErrNoRelease) }, "no release is known"},
	} {
		b := newBench(t)
		test.change(b)

		service := b.service(test.current)
		_, err := service.CheckNow(t.Context())
		require.NoError(t, err)

		_, err = service.Apply(t.Context(), domain.Client{}, b.admin, test.version)
		require.ErrorContains(t, err, test.reason, name)
		assert.Empty(t, b.updater.asked, name)
		assert.Empty(t, b.audited(t), name)
	}
}

func TestUpdateFromStartToEnd(t *testing.T) {
	t.Parallel()

	for state, subject := range map[domain.UpdateState]string{
		domain.UpdateSucceeded:  "The Ark was updated to 1.1.0",
		domain.UpdateRolledBack: "The update to 1.1.0 was rolled back",
		domain.UpdateFailed:     "The update to 1.1.0 failed",
	} {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				b := newBench(t)
				service, stop := b.run(t, "1.0.0")

				job, err := service.Apply(t.Context(), domain.Client{IP: "203.0.113.9"}, b.admin, "1.1.0")
				require.NoError(t, err)
				assert.Equal(t, domain.UpdateRunning, job.State)
				assert.Equal(t, "1.0.0", job.PreviousVersion)

				_, err = service.Apply(t.Context(), domain.Client{}, b.admin, "1.1.0")
				require.ErrorIs(t, err, domain.ErrUpdating)

				entries := b.audited(t)
				require.Len(t, entries, 2)
				assert.Equal(t, domain.AuditUpdateStarted, entries[1].Action)
				assert.Equal(t, "1.1.0", entries[1].TargetID)
				assert.Equal(t, "203.0.113.9", entries[1].IP)
				assert.Equal(t, map[string]any{"from": "1.0.0", "to": "1.1.0", "result": "accepted"}, entries[1].Metadata)
				assert.Equal(t, "refused", entries[0].Metadata["result"])

				// The API is replaced, and so is the updater.
				stop()
				b.updater.change(func(u *fakeUpdater) { u.err = domain.ErrUpdaterFailed })

				running := "1.1.0"
				if state != domain.UpdateSucceeded {
					running = "1.0.0"
				}

				service, stop = b.run(t, running)

				time.Sleep(time.Minute)

				got := status(t, service)
				assert.Equal(t, domain.UpdateRunning, got.Job.State)
				assert.False(t, got.Reachable)
				assert.NotEmpty(t, got.UpdaterError)

				b.updater.change(func(u *fakeUpdater) { u.err = nil })
				b.updater.end(state, "this is how it went")
				time.Sleep(time.Minute)

				got = status(t, service)
				assert.Equal(t, state, got.Job.State)
				assert.Equal(t, "1.0.0", got.Job.PreviousVersion)
				assert.True(t, got.Reachable)
				assert.Equal(t, []string{"The Ark 1.1.0 is available", subject}, b.subjects())
				assert.Contains(t, b.mailbox.Mails()[1].Text, "this is how it went")

				entries = b.audited(t)
				require.Len(t, entries, 3)
				assert.Equal(t, domain.AuditUpdateFinished, entries[0].Action)
				assert.Equal(t, string(state), entries[0].Metadata["result"])
				assert.Nil(t, entries[0].ActorID)

				stop()

				_, stop = b.run(t, running)
				time.Sleep(time.Hour)
				stop()
				assert.Len(t, b.subjects(), 2, "a restart mails nothing twice")
			})
		})
	}
}

func TestResultIsNotMailedWhenTurnedOff(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		service, stop := b.run(t, "1.0.0")
		off := false

		saved, err := service.SaveNotices(t.Context(), domain.Client{}, b.admin, updates.NoticesPatch{Result: &off})
		require.NoError(t, err)
		assert.Equal(t, domain.UpdateNotices{Available: true}, saved)
		assert.Equal(t, saved, status(t, service).Notices)
		assert.Equal(t, domain.AuditUpdateNotices, b.audited(t)[0].Action)

		_, err = service.Apply(t.Context(), domain.Client{}, b.admin, "1.1.0")
		require.NoError(t, err)
		b.updater.end(domain.UpdateFailed, "")
		time.Sleep(time.Minute)
		stop()

		assert.Equal(t, []string{"The Ark 1.1.0 is available"}, b.subjects())
	})
}

func TestResultIsMailedAgainAfterAFailure(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		service, stop := b.run(t, "1.0.0")

		_, err := service.Apply(t.Context(), domain.Client{}, b.admin, "1.1.0")
		require.NoError(t, err)

		b.mailbox.Connect(domain.ErrMailFailed)
		b.updater.end(domain.UpdateSucceeded, "")
		time.Sleep(5 * time.Minute)
		assert.Len(t, b.subjects(), 1)

		b.mailbox.Connect(nil)
		time.Sleep(2 * time.Minute)
		assert.Len(t, b.subjects(), 2)

		time.Sleep(time.Hour)
		stop()
		assert.Len(t, b.subjects(), 2)
	})
}

func TestUpdateThatNobodyHeardOf(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		now := time.Now().UTC()

		// The answer of the updater was lost, and then the API was replaced.
		b.updater.job = domain.UpdateJob{
			State: domain.UpdateSucceeded, TargetVersion: "1.1.0", PreviousVersion: "1.0.0", StartedAt: now, FinishedAt: now,
		}
		_, stop := b.run(t, "1.1.0")
		stop()
		assert.Equal(t, []string{"The Ark was updated to 1.1.0"}, b.subjects())

		// Such as a new database next to an old updater.
		b = newBench(t)
		b.updater.job = domain.UpdateJob{
			State: domain.UpdateFailed, TargetVersion: "1.1.0", StartedAt: now.Add(-48 * time.Hour), FinishedAt: now.Add(-47 * time.Hour),
		}
		service, stop := b.run(t, "1.1.0")
		assert.Equal(t, domain.UpdateFailed, status(t, service).Job.State)
		stop()
		assert.Empty(t, b.subjects())
	})
}

func TestUpdateThatIsLost(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		change func(*fakeUpdater)
		after  time.Duration
		reason string
	}{
		"the updater forgot": {
			func(u *fakeUpdater) { u.job = domain.UpdateJob{State: domain.UpdateIdle} }, time.Minute, "does not know of this",
		},
		"the updater is gone": {
			func(u *fakeUpdater) { u.err = domain.ErrUpdaterFailed }, 61 * time.Minute, "never said how this ended",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				b := newBench(t)
				service, stop := b.run(t, "1.0.0")

				_, err := service.Apply(t.Context(), domain.Client{}, b.admin, "1.1.0")
				require.NoError(t, err)
				b.updater.change(test.change)
				time.Sleep(test.after)
				stop()

				job := status(t, service).Job
				assert.Equal(t, domain.UpdateFailed, job.State)
				assert.Contains(t, job.Message, test.reason)
				assert.Contains(t, b.subjects(), "The update to 1.1.0 failed")
			})
		})
	}
}

// The updater replaces itself last, so the new one may be what does not come up.
func TestTheUpdaterComesBackLate(t *testing.T) {
	t.Parallel()

	for running, guessed := range map[string]domain.UpdateState{
		"1.1.0": domain.UpdateSucceeded, "1.0.0": domain.UpdateFailed,
	} {
		t.Run(running, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				b := newBench(t)
				service, stop := b.run(t, "1.0.0")

				_, err := service.Apply(t.Context(), domain.Client{}, b.admin, "1.1.0")
				require.NoError(t, err)
				stop()

				b.updater.end(domain.UpdateSucceeded, "Updated to 1.1.0")
				b.updater.change(func(u *fakeUpdater) { u.err = domain.ErrUpdaterFailed })

				// Such as after the machine was off for the night.
				time.Sleep(8 * time.Hour)

				service, stop = b.run(t, running)
				assert.Equal(t, domain.UpdateRunning, status(t, service).Job.State, "one answer that is missing says nothing")

				time.Sleep(61 * time.Minute)
				assert.Equal(t, guessed, status(t, service).Job.State)

				mails := len(b.subjects())

				b.updater.change(func(u *fakeUpdater) { u.err = nil })

				job := status(t, service).Job
				assert.Equal(t, domain.UpdateSucceeded, job.State)
				assert.Equal(t, "Updated to 1.1.0", job.Message)

				time.Sleep(time.Hour)
				stop()

				if guessed == domain.UpdateSucceeded {
					assert.Len(t, b.subjects(), mails, "that is known already")
				}

				assert.Equal(t, job.State, status(t, service).Job.State)
			})
		})
	}
}

// moody is a mailer that cannot say whether it is set up for a while.
type moody struct {
	*memstore.Mailbox

	broken atomic.Bool
}

func (m *moody) SetUp(ctx context.Context) (bool, error) {
	if m.broken.Load() {
		return false, errors.New("the database is away")
	}

	return m.Mailbox.SetUp(ctx)
}

func TestResultIsMailedAfterTheDatabaseWasAway(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := newBench(t)
		mailer := &moody{Mailbox: b.mailbox}
		mailer.broken.Store(true)

		now := time.Now().UTC()
		b.updater.job = domain.UpdateJob{
			State: domain.UpdateSucceeded, TargetVersion: "1.1.0", PreviousVersion: "1.0.0", StartedAt: now, FinishedAt: now,
		}

		service := updates.New(updates.Options{
			Store: b.store, Releases: b.github, Updater: b.updater, Mailer: mailer, Events: events.New(), Log: logging.Noop(),
			Installation: domain.Installation{Version: "1.1.0"},
		})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			defer close(done)

			service.Run(ctx)
		}()

		time.Sleep(30 * time.Second)
		assert.Empty(t, b.subjects())

		mailer.broken.Store(false)

		time.Sleep(2 * time.Minute)
		cancel()
		<-done
		assert.Equal(t, []string{"The Ark was updated to 1.1.0"}, b.subjects())
	})
}
