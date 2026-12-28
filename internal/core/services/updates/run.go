package updates

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/messages"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/semver"
)

const (
	// followInterval is how often to ask the updater about an update that runs.
	followInterval = 3 * time.Second
	// longestSilence is how long the updater may be away during an update, before how that ended
	// is guessed.
	longestSilence = time.Hour

	// The mail about how an update ended is tried again for a while, as the network may have
	// been part of what was replaced. After that it is old news.
	mailRetry    = time.Minute
	mailLifetime = time.Hour
	mailTimeout  = 30 * time.Second

	// brokenRetry is how soon to try again when the database does not answer.
	brokenRetry = time.Minute
)

// Run looks for releases, follows updates and sends mail until ctx ends.
func (s *Service) Run(ctx context.Context) {
	look := time.NewTimer(0)
	defer look.Stop()

	if s.interval == 0 {
		look.Stop()
	}

	work := time.NewTimer(0)
	defer work.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
			look.Reset(s.lookIfDue(ctx))
		case <-s.wake:
			work.Reset(0)
		case <-work.C:
			if again := s.work(ctx); again > 0 {
				work.Reset(again)
			}
		}
	}
}

// lookIfDue checks for a release, unless that was done lately, as before a restart or when
// somebody asked. It returns how long to wait for the next one.
func (s *Service) lookIfDue(ctx context.Context) time.Duration {
	last, err := s.lastCheck(ctx)
	if err == nil {
		if wait := s.untilDue(last); wait > 0 {
			return wait
		}

		if err = s.check(ctx); err == nil {
			last, err = s.lastCheck(ctx)
		}
	}

	if err != nil {
		if ctx.Err() == nil {
			s.log.Error(ctx, "cannot store what was found out about releases", logging.Err(err))
		}

		return brokenRetry
	}

	return max(s.untilDue(last), time.Second)
}

func (s *Service) untilDue(last checkRecord) time.Duration {
	wait := s.interval
	if last.Error != "" {
		wait = min(wait, retryInterval)
	}

	since := time.Since(last.CheckedAt)
	if since < 0 {
		// The clock was wrong then, or is now.
		return 0
	}

	return wait - since
}

// work follows an update and sends the mail there is to send. It returns when to come back, or 0
// if there is nothing to wait for.
func (s *Service) work(ctx context.Context) time.Duration {
	record, _, err := s.sync(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error(ctx, "cannot follow the update", logging.Err(err))
		}

		return brokenRetry
	}

	if record.State == domain.UpdateRunning {
		return followInterval
	}

	s.announceRelease(ctx)

	switch {
	case record.State.Ended() && !record.Settled && !s.announceResult(ctx):
		return mailRetry
	default:
		return 0
	}
}

// sync brings the record of the latest update up to date with what the updater says, and returns
// it. updaterErr is why the updater did not say anything.
func (s *Service) sync(ctx context.Context) (record jobRecord, updaterErr, err error) {
	// Before the lock, so that nobody waits for more than one answer that does not come.
	asked := time.Now().UTC()
	reported, updaterErr := s.updater.Status(ctx)

	// Whoever asked has left, which says nothing about the updater.
	if ctx.Err() != nil {
		return jobRecord{}, nil, ctx.Err()
	}

	s.job.Lock()
	defer s.job.Unlock()

	known, err := read(ctx, s.store.Setting, jobKey, jobRecord{})
	if err != nil {
		return jobRecord{}, nil, err
	}

	if updaterErr == nil {
		s.silent = time.Time{}
	} else if s.silent.IsZero() {
		s.silent = asked
	}

	next := known
	// One that has begun since is not what the answer is about.
	if known.StartedAt.Before(asked) {
		next = s.reconcile(known, reported, updaterErr)
	}

	if next == known {
		return known, updaterErr, nil
	}

	// From here on it does not matter whether whoever asked is still there.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()

	if err := write(ctx, s.store, jobKey, next); err != nil {
		return jobRecord{}, nil, err
	}

	moved := next.State != known.State || !next.StartedAt.Equal(known.StartedAt)
	if moved {
		s.changed()
	}

	if moved && next.State.Ended() {
		s.audit(ctx, domain.AuditFrom(domain.Client{}, nil, domain.AuditUpdateFinished).
			On(domain.TargetRelease, next.TargetVersion).
			With(map[string]any{
				"from": next.PreviousVersion, "to": next.TargetVersion,
				"result": string(next.State), "reason": domain.CleanReason(next.Message),
			}))

		if next.State != domain.UpdateSucceeded {
			s.tell(ctx, domain.ArkUpdateFailed, "The update to "+next.TargetVersion+" did not work", next.Message)
		}

		s.poke()
	}

	return next, updaterErr, nil
}

// reconcile returns what is to be believed of the latest update.
func (s *Service) reconcile(known jobRecord, reported domain.UpdateJob, updaterErr error) jobRecord {
	now := time.Now().UTC()
	running := known.State == domain.UpdateRunning

	switch {
	case updaterErr != nil:
		// It is replaced along with the rest, so it may well be away for a while.
		if running && now.Sub(s.silent) > longestSilence {
			return s.guess(known, now, "The updater never said how this ended")
		}

		return known
	case reported.State != domain.UpdateIdle && reported.StartedAt.Equal(known.StartedAt):
		if known.State.Ended() && !known.Assumed {
			return known
		}

		next := recordOf(reported)
		// Who was told the same already does not have to hear it again.
		next.Settled = known.Settled && next.State == known.State

		if known.PreviousVersion != "" {
			next.PreviousVersion = known.PreviousVersion
		}

		return next
	case reported.State != domain.UpdateIdle && reported.StartedAt.After(known.StartedAt):
		// One that began without this process hearing of it.
		next := recordOf(reported)
		next.Settled = next.State.Ended() && now.Sub(next.FinishedAt) > mailLifetime

		return next
	case running:
		return s.guess(known, now, "The updater does not know of this any more")
	default:
		return known
	}
}

// guess ends an update that the updater has lost, by what runs now.
func (s *Service) guess(record jobRecord, now time.Time, reason string) jobRecord {
	record.State, record.Message = domain.UpdateFailed, reason+". Look at the containers on the machine"
	if s.current == record.TargetVersion {
		record.State, record.Message = domain.UpdateSucceeded, reason+", but "+s.current+" runs"
	}

	record.FinishedAt, record.Assumed = now, true

	return record
}

func (s *Service) notices(
	ctx context.Context, get func(context.Context, string) (json.RawMessage, error),
) (domain.UpdateNotices, error) {
	record, err := read(ctx, get, noticesKey, noticesRecord(domain.DefaultUpdateNotices()))

	return domain.UpdateNotices(record), err
}

// announceRelease mails about a release that is newer than this version, once. That is recorded
// before the mail goes out: better none than one with every restart.
func (s *Service) announceRelease(ctx context.Context) {
	check, err := s.lastCheck(ctx)
	if err != nil || check.Latest == nil || !semver.Newer(check.Latest.Version, s.current) {
		return
	}

	if wanted, err := s.wantsMail(ctx, func(n domain.UpdateNotices) bool { return n.Available }); err != nil || !wanted {
		return
	}

	release := domain.Release(*check.Latest)

	first, err := s.setAnnounced(ctx, release.Tag, true)
	if err != nil {
		s.log.Error(ctx, "cannot record that a release is announced", "version", release.Version, logging.Err(err))

		return
	}

	if !first {
		return
	}

	s.log.Info(ctx, "a new release is available", "version", release.Version, "current", s.current)

	if s.mailAdmins(ctx, func(to string) (ports.Mail, error) {
		return messages.UpdateAvailable(to, s.publicURL, s.current, release)
	}) {
		return
	}

	// Nobody got it, so the next check may try again.
	if _, err := s.setAnnounced(context.WithoutCancel(ctx), release.Tag, false); err != nil {
		s.log.Error(ctx, "cannot record that a release is not announced", "version", release.Version, logging.Err(err))
	}
}

// setAnnounced adds a tag to those that there was mail about, or removes it. It says whether
// that changed anything.
func (s *Service) setAnnounced(ctx context.Context, tag string, announced bool) (changed bool, err error) {
	err = s.store.InTx(ctx, func(tx ports.Store) error {
		record, err := read(ctx, tx.LockSetting, announcedKey, announcedRecord{})
		if err != nil {
			return err
		}

		if changed = slices.Contains(record.Tags, tag) != announced; !changed {
			return nil
		}

		if announced {
			record.Tags = append(record.Tags, tag)
			record.Tags = record.Tags[max(0, len(record.Tags)-maxAnnounced):]
		} else {
			record.Tags = slices.DeleteFunc(record.Tags, func(other string) bool { return other == tag })
		}

		return write(ctx, tx, announcedKey, record)
	})

	return changed, err
}

// announceResult mails about how the latest update ended, once, and says whether that is
// settled.
func (s *Service) announceResult(ctx context.Context) bool {
	record, changed, err := s.settle(ctx, true)
	if err != nil {
		s.log.Error(ctx, "cannot record that the end of an update is announced", logging.Err(err))

		return false
	}

	if !changed {
		// Another update has begun since, which Run was told of.
		return true
	}

	wanted, err := s.wantsMail(ctx, func(n domain.UpdateNotices) bool { return n.Result })
	if err == nil && (!wanted || time.Since(record.FinishedAt) > mailLifetime) {
		return true
	}

	if err == nil && s.mailAdmins(ctx, func(to string) (ports.Mail, error) {
		return messages.UpdateResult(to, s.publicURL, s.current, record.job())
	}) {
		return true
	}

	if _, _, err := s.settle(context.WithoutCancel(ctx), false); err != nil {
		s.log.Error(ctx, "cannot record that the end of an update is not announced", logging.Err(err))
	}

	return false
}

// settle records whether the end of the latest update still has to be announced. An update that
// has not ended stays as it is.
func (s *Service) settle(ctx context.Context, settled bool) (record jobRecord, changed bool, err error) {
	s.job.Lock()
	defer s.job.Unlock()

	record, err = read(ctx, s.store.Setting, jobKey, jobRecord{})
	if err != nil || !record.State.Ended() || record.Settled == settled {
		return record, false, err
	}

	record.Settled = settled

	return record, true, write(ctx, s.store, jobKey, record)
}

// wantsMail says whether a kind of mail is turned on, and can be sent. An error is not a no.
func (s *Service) wantsMail(ctx context.Context, kind func(domain.UpdateNotices) bool) (bool, error) {
	notices, err := s.notices(ctx, s.store.Setting)
	if err != nil || !kind(notices) {
		return false, err
	}

	ready, err := s.mailer.SetUp(ctx)
	if err != nil && ctx.Err() == nil {
		s.log.Error(ctx, "cannot tell whether mail is set up", logging.Err(err))
	}

	return ready, err
}

// mailAdmins says whether at least one admin got the message.
func (s *Service) mailAdmins(ctx context.Context, message func(to string) (ports.Mail, error)) bool {
	admins, err := s.store.Admins(ctx)
	if err != nil {
		s.log.Error(ctx, "cannot tell whom to mail about updates", logging.Err(err))

		return false
	}

	sent := false

	for _, admin := range admins {
		mail, err := message(admin.Email)
		if err == nil {
			err = s.send(ctx, mail)
		}

		if err != nil {
			s.log.Warn(ctx, "cannot mail about updates", logging.Err(err))

			continue
		}

		sent = true
	}

	return sent
}

func (s *Service) send(ctx context.Context, mail ports.Mail) error {
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()

	return s.mailer.Send(ctx, mail)
}
