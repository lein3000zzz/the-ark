// Package updates knows whether there is a newer version of The Ark, has it installed when an
// admin asks, and mails about both. It never starts an update by itself.
package updates

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/semver"
)

const (
	// retryInterval is how soon to look again after GitHub did not answer.
	retryInterval = time.Hour

	// Someone may ask for a check this often.
	manualChecks = 5
	manualWindow = 5 * time.Minute

	storeTimeout = 5 * time.Second
)

// Options is what the service needs.
type Options struct {
	Store    ports.Store
	Releases ports.ReleaseSource
	Updater  ports.Updater
	Mailer   ports.Mailer
	Events   ports.EventPublisher
	// Ark hears of new releases, and of updates that fail. There may be nobody.
	Ark ports.ArkEventSink
	Log logging.Logger

	Installation domain.Installation
	// Interval is how often to look for a release, or 0 for only when asked.
	Interval time.Duration
}

// Service knows about updates.
type Service struct {
	store    ports.Store
	releases ports.ReleaseSource
	updater  ports.Updater
	mailer   ports.Mailer
	events   ports.EventPublisher
	ark      ports.ArkEventSink
	log      logging.Logger

	current   string
	publicURL string
	interval  time.Duration

	// wake has Run look at what there is to do.
	wake chan struct{}

	// checking is held during a check, so that there is one at a time.
	checking sync.Mutex
	asked    []time.Time // the checks someone asked for lately

	// job is held while the record of the latest update is brought up to date.
	job sync.Mutex
	// silent is since when the updater has not answered.
	silent time.Time
}

// New returns a Service, which looks for releases by itself while Run runs.
func New(opts Options) *Service {
	return &Service{
		store:     opts.Store,
		releases:  opts.Releases,
		updater:   opts.Updater,
		mailer:    opts.Mailer,
		events:    opts.Events,
		ark:       opts.Ark,
		log:       opts.Log.With("component", "updates"),
		current:   opts.Installation.Version,
		publicURL: opts.Installation.PublicURL,
		interval:  opts.Interval,
		wake:      make(chan struct{}, 1),
	}
}

// Status is everything there is to know about updates.
type Status struct {
	Current string
	// Latest is the newest release, or nil when none is known.
	Latest *domain.Release
	// Available says whether Latest is newer than Current. A build that is not a release has
	// no version to compare.
	Available bool
	// CheckedAt is when somebody last looked, and CheckError why that failed, if it did.
	CheckedAt  time.Time
	CheckError string

	// Configured says whether there is an updater, Reachable whether it answers, and
	// UpdaterError why it does not.
	Configured   bool
	Reachable    bool
	UpdaterError string

	Job     domain.UpdateJob
	Notices domain.UpdateNotices
}

// Status asks the updater how it is doing. It does not ask GitHub.
func (s *Service) Status(ctx context.Context) (Status, error) {
	check, err := s.lastCheck(ctx)
	if err != nil {
		return Status{}, err
	}

	notices, err := s.notices(ctx, s.store.Setting)
	if err != nil {
		return Status{}, err
	}

	record, updaterErr, err := s.sync(ctx)
	if err != nil {
		return Status{}, err
	}

	status := Status{
		Current:    s.current,
		CheckedAt:  check.CheckedAt,
		CheckError: check.Error,
		Configured: s.updater.Configured(),
		Reachable:  s.updater.Configured() && updaterErr == nil,
		Job:        record.job(),
		Notices:    notices,
	}

	if status.Configured && updaterErr != nil {
		status.UpdaterError = updaterErr.Error()
	}

	if check.Latest != nil {
		release := domain.Release(*check.Latest)
		status.Latest = &release
		status.Available = semver.Newer(release.Version, s.current)
	}

	return status, nil
}

func (s *Service) lastCheck(ctx context.Context) (checkRecord, error) {
	return read(ctx, s.store.Setting, checkKey, checkRecord{})
}

// CheckNow looks for a release because somebody asked, which is limited.
func (s *Service) CheckNow(ctx context.Context) (Status, error) {
	if err := s.takeCheck(time.Now()); err != nil {
		return Status{}, err
	}

	// The answer is worth keeping, also when nobody waits for it any more.
	if err := s.check(context.WithoutCancel(ctx)); err != nil {
		return Status{}, err
	}

	return s.Status(ctx)
}

func (s *Service) takeCheck(now time.Time) error {
	s.checking.Lock()
	defer s.checking.Unlock()

	for len(s.asked) > 0 && now.Sub(s.asked[0]) >= manualWindow {
		s.asked = s.asked[1:]
	}

	if len(s.asked) >= manualChecks {
		return &domain.RateLimitError{RetryAfter: manualWindow - now.Sub(s.asked[0])}
	}

	s.asked = append(s.asked, now)

	return nil
}

// check asks for the latest release and stores the answer. It returns an error only if that
// cannot be stored.
func (s *Service) check(ctx context.Context) error {
	s.checking.Lock()
	defer s.checking.Unlock()

	before, err := s.lastCheck(ctx)
	if err != nil {
		return err
	}

	next := checkRecord{Latest: before.Latest}
	release, err := s.releases.Latest(ctx)

	switch {
	case err == nil:
		record := releaseRecord(release)
		next.Latest = &record
	case errors.Is(err, domain.ErrNoRelease):
		next.Latest = nil
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		// What was the latest release is still one.
		next.Error = domain.CleanReason(err.Error())
		s.log.Warn(ctx, "cannot look for a new release", logging.Err(err))
	}

	next.CheckedAt = time.Now().UTC()

	if err := write(ctx, s.store, checkKey, next); err != nil {
		return err
	}

	// The check that finds a release is the only one to tell of it, also after a restart.
	if news := next.Latest; news != nil && semver.Newer(news.Version, s.current) && (before.Latest == nil || before.Latest.Tag != news.Tag) {
		s.tell(ctx, domain.ArkUpdateAvailable, "The Ark "+news.Version+" is available", "This installation runs "+s.current)
	}

	s.changed()
	s.poke()

	return nil
}

func (s *Service) tell(ctx context.Context, kind, summary, detail string) {
	if s.ark != nil {
		s.ark.Raise(ctx, domain.ArkEvent{Kind: kind, Summary: summary, Detail: detail, At: time.Now()})
	}
}

func (s *Service) changed() { s.events.Publish(domain.Event{Kind: domain.EventUpdateChanged}) }

// poke has Run look at what there is to do, soon.
func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Apply has the updater install a version, which has to be the latest release. It returns once
// that has begun.
func (s *Service) Apply(
	ctx context.Context, client domain.Client, actor uuid.UUID, version string,
) (domain.UpdateJob, error) {
	if !semver.Stable(version) {
		return domain.UpdateJob{}, domain.Invalid("this is not the version of a release, such as 1.2.3")
	}

	if !s.updater.Configured() {
		return domain.UpdateJob{}, domain.ErrNoUpdater
	}

	check, err := s.lastCheck(ctx)
	if err != nil {
		return domain.UpdateJob{}, err
	}

	if err := s.mayApply(check, version); err != nil {
		return domain.UpdateJob{}, err
	}

	// Once the updater is asked, what comes of it has to be recorded.
	ctx = context.WithoutCancel(ctx)

	job, err := s.start(ctx, version)

	details := map[string]any{"from": s.current, "to": version, "result": "accepted"}
	if err != nil {
		details["result"], details["reason"] = "refused", domain.CleanReason(err.Error())
	}

	s.audit(ctx, domain.AuditFrom(client, &actor, domain.AuditUpdateStarted).
		On(domain.TargetRelease, version).With(details))

	// Also after a failure: without an answer in time, it may have begun all the same.
	s.poke()

	if err != nil {
		return domain.UpdateJob{}, err
	}

	s.changed()

	return job, nil
}

func (s *Service) mayApply(check checkRecord, version string) error {
	if _, ok := semver.Parse(s.current); !ok {
		return domain.Invalid("this is a build of its own (%s), which cannot be updated to a release from here", s.current)
	}

	switch {
	case check.Latest == nil:
		return domain.Invalid("no release is known: check for updates first")
	case check.Latest.Version != version:
		return domain.Invalid("the latest release is %s, and only that can be installed", check.Latest.Version)
	case !semver.Newer(version, s.current):
		return domain.Invalid("%s runs already", s.current)
	default:
		return nil
	}
}

func (s *Service) start(ctx context.Context, version string) (domain.UpdateJob, error) {
	s.job.Lock()
	defer s.job.Unlock()

	job, err := s.updater.Apply(ctx, version)
	if err != nil {
		return domain.UpdateJob{}, err
	}

	// The updater knows only what the env file says, which may be "latest".
	job.PreviousVersion = s.current

	if err := write(ctx, s.store, jobKey, recordOf(job)); err != nil {
		// It has begun, and the updater can say so as well.
		s.log.Error(ctx, "cannot store that an update has begun", "version", version, logging.Err(err))
	}

	return job, nil
}

// audit records what has happened already. If that fails, the log gets the entry instead.
func (s *Service) audit(ctx context.Context, entry domain.AuditEntry) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()

	if err := s.store.AddAudit(ctx, entry); err != nil {
		s.log.Error(ctx, "cannot write the audit log",
			"action", entry.Action, "target", entry.TargetID, "ip", entry.IP, "details", entry.Metadata, logging.Err(err))
	}
}

// NoticesPatch changes what it names and leaves the rest.
type NoticesPatch struct {
	Available *bool
	Result    *bool
}

// SaveNotices changes what the admin gets mail about.
func (s *Service) SaveNotices(
	ctx context.Context, client domain.Client, actor uuid.UUID, patch NoticesPatch,
) (domain.UpdateNotices, error) {
	var saved domain.UpdateNotices

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		var err error

		if saved, err = s.notices(ctx, tx.LockSetting); err != nil {
			return err
		}

		if patch.Available != nil {
			saved.Available = *patch.Available
		}

		if patch.Result != nil {
			saved.Result = *patch.Result
		}

		if err := write(ctx, tx, noticesKey, noticesRecord(saved)); err != nil {
			return err
		}

		if err := tx.AddAudit(ctx, domain.AuditFrom(client, &actor, domain.AuditUpdateNotices).
			On(domain.TargetConfiguration, "updates").
			With(map[string]any{
				"email_notify_available": saved.Available, "email_notify_result": saved.Result,
			})); err != nil {
			return fmt.Errorf("write audit log: %w", err)
		}

		return nil
	})
	if err != nil {
		return domain.UpdateNotices{}, err
	}

	s.changed()

	return saved, nil
}
