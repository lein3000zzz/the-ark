// Package bookmarks keeps links to services and looks whether those are up.
package bookmarks

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

const (
	// recentProbes is how many probes come with each bookmark, for a small chart.
	recentProbes = 30

	storeTimeout = 5 * time.Second
)

// Options is what the service needs.
type Options struct {
	Store  ports.Store
	Events ports.EventPublisher
	// Watcher hears of every probe. It may be nil.
	Watcher ports.SnapshotWatcher
	// Now is time.Now unless set.
	Now func() time.Time
}

// Service looks after the bookmarks.
type Service struct {
	store   ports.Store
	events  ports.EventPublisher
	watcher ports.SnapshotWatcher
	prober  *Prober
	now     func() time.Time
}

// New returns a Service.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	return &Service{store: opts.Store, events: opts.Events, watcher: opts.Watcher, prober: NewProber(), now: opts.Now}
}

// Entry is a bookmark and how its service has been doing.
type Entry struct {
	domain.Bookmark

	// Last is the latest probe, or nil without one.
	Last *domain.Snapshot
	// Recent are the last few, the oldest first.
	Recent []domain.Snapshot
	// UptimePct is how much of the last day the service was up, or nil when it was not looked at.
	UptimePct *float64
}

// report is what a snapshot of a bookmark has in its payload.
type report struct {
	StatusCode int `json:"status_code,omitempty"`
	// HTTPStatus is what StatusCode was called before.
	HTTPStatus   int        `json:"http_status,omitempty"`
	TLSExpiresAt *time.Time `json:"tls_expires_at,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	// AssertionsPassed is missing when nothing was expected of the answer.
	AssertionsPassed *bool  `json:"assertions_passed,omitempty"`
	AssertionError   string `json:"assertion_error,omitempty"`
}

// ResultOf reads a snapshot of a bookmark.
func ResultOf(snapshot domain.Snapshot) Result {
	var details report

	// What was stored comes from record. Were it damaged, the status would still be right.
	_ = json.Unmarshal(snapshot.Payload, &details)

	return Result{
		Status:       snapshot.Status,
		LatencyMS:    snapshot.LatencyMS,
		HTTPStatus:   cmp.Or(details.StatusCode, details.HTTPStatus),
		TLSExpiresAt: details.TLSExpiresAt,
		Reason:       details.Reason,

		AssertionsPassed: details.AssertionsPassed,
		AssertionError:   details.AssertionError,
	}
}

// List returns the bookmarks in their order.
func (s *Service) List(ctx context.Context) ([]Entry, error) {
	bookmarks, err := s.store.Bookmarks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}

	return s.entries(ctx, bookmarks)
}

func (s *Service) entries(ctx context.Context, bookmarks []domain.Bookmark) ([]Entry, error) {
	var probed []uuid.UUID

	for _, bookmark := range bookmarks {
		if bookmark.Probe.Type != domain.ProbeNone {
			probed = append(probed, bookmark.ID)
		}
	}

	last := map[uuid.UUID]*domain.Snapshot{}
	recent := map[uuid.UUID][]domain.Snapshot{}
	uptime := map[uuid.UUID]float64{}

	if len(probed) > 0 {
		snapshots, err := s.store.LatestSnapshots(ctx, domain.SourceBookmark, probed)
		if err != nil {
			return nil, fmt.Errorf("read latest probes: %w", err)
		}

		for _, snapshot := range snapshots {
			last[snapshot.SourceID] = &snapshot
		}

		if snapshots, err = s.store.RecentSnapshots(ctx, domain.SourceBookmark, probed, recentProbes); err != nil {
			return nil, fmt.Errorf("read recent probes: %w", err)
		}

		for _, snapshot := range snapshots {
			recent[snapshot.SourceID] = append(recent[snapshot.SourceID], snapshot)
		}

		if uptime, err = s.uptime(ctx, probed); err != nil {
			return nil, err
		}
	}

	entries := make([]Entry, len(bookmarks))
	for i, bookmark := range bookmarks {
		entries[i] = Entry{Bookmark: bookmark, Last: last[bookmark.ID], Recent: recent[bookmark.ID]}

		if share, ok := uptime[bookmark.ID]; ok {
			entries[i].UptimePct = &share
		}
	}

	return entries, nil
}

// uptime returns how much of the last day the services were up, in percent, for those that were
// looked at.
func (s *Service) uptime(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]float64, error) {
	shares, err := s.store.RollupMeans(
		ctx, domain.SourceBookmark, ids, domain.MetricUp, s.now().Add(-domain.UptimeWindow))
	if err != nil {
		return nil, fmt.Errorf("read uptime: %w", err)
	}

	for id, share := range shares {
		shares[id] = domain.UptimePct(share)
	}

	return shares, nil
}

// History returns how a bookmark's service has been doing over time.
func (s *Service) History(ctx context.Context, id uuid.UUID, period domain.HistoryRange) (domain.History, error) {
	if _, err := s.store.Bookmark(ctx, id); err != nil {
		return domain.History{}, fmt.Errorf("read bookmark: %w", err)
	}

	return telemetry.ReadHistory(ctx, s.store, domain.SourceBookmark, id, period, s.now())
}

// Create stores a new bookmark, after the others.
func (s *Service) Create(
	ctx context.Context, client domain.Client, actor uuid.UUID, bookmark domain.Bookmark,
) (Entry, error) {
	bookmark, err := bookmark.Normalize()
	if err != nil {
		return Entry{}, err
	}

	bookmark.ID = uuid.New()

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockBookmarks(ctx); err != nil {
			return fmt.Errorf("lock bookmarks: %w", err)
		}

		all, err := tx.Bookmarks(ctx)
		if err != nil {
			return fmt.Errorf("list bookmarks: %w", err)
		}

		if len(all) >= domain.MaxBookmarks {
			return domain.Invalid("there can be at most %d bookmarks", domain.MaxBookmarks)
		}

		if len(all) > 0 {
			bookmark.Position = all[len(all)-1].Position + 1
		}

		if bookmark, err = tx.CreateBookmark(ctx, bookmark); err != nil {
			return fmt.Errorf("store bookmark: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditBookmarkCreated), bookmark)
	})
	if err != nil {
		return Entry{}, err
	}

	s.changed(domain.ActionCreated, bookmark.ID)

	return Entry{Bookmark: bookmark}, nil
}

// Update replaces a bookmark. Its position stays.
func (s *Service) Update(
	ctx context.Context, client domain.Client, actor uuid.UUID, bookmark domain.Bookmark,
) (Entry, error) {
	return s.update(ctx, client, actor, bookmark, false)
}

// UpdateKeepingAssertions is Update for someone who does not say what the probe expects: that stays as
// it is saved, whatever the bookmark has.
func (s *Service) UpdateKeepingAssertions(
	ctx context.Context, client domain.Client, actor uuid.UUID, bookmark domain.Bookmark,
) (Entry, error) {
	bookmark.ProbeAssertions = domain.ProbeAssertions{}

	return s.update(ctx, client, actor, bookmark, true)
}

func (s *Service) update(
	ctx context.Context, client domain.Client, actor uuid.UUID, bookmark domain.Bookmark, keepAssertions bool,
) (Entry, error) {
	bookmark, err := bookmark.Normalize()
	if err != nil {
		return Entry{}, err
	}

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockBookmarks(ctx); err != nil {
			return fmt.Errorf("lock bookmarks: %w", err)
		}

		if keepAssertions {
			saved, err := tx.LockBookmark(ctx, bookmark.ID)
			if err != nil {
				return fmt.Errorf("read bookmark: %w", err)
			}

			bookmark.ProbeAssertions = saved.ProbeAssertions
		}

		if bookmark, err = tx.UpdateBookmark(ctx, bookmark); err != nil {
			return fmt.Errorf("store bookmark: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditBookmarkUpdated), bookmark)
	})
	if err != nil {
		return Entry{}, err
	}

	s.changed(domain.ActionUpdated, bookmark.ID)

	entries, err := s.entries(ctx, []domain.Bookmark{bookmark})
	if err != nil {
		return Entry{}, err
	}

	return entries[0], nil
}

// Delete removes a bookmark and its probes.
func (s *Service) Delete(ctx context.Context, client domain.Client, actor, id uuid.UUID) error {
	var committed func()

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockBookmarks(ctx); err != nil {
			return fmt.Errorf("lock bookmarks: %w", err)
		}

		bookmark, err := tx.LockBookmark(ctx, id)
		if err != nil {
			return fmt.Errorf("read bookmark: %w", err)
		}

		if committed, err = s.remove(ctx, tx, id); err != nil {
			return err
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditBookmarkDeleted), bookmark)
	})
	if err != nil {
		return err
	}

	if committed != nil {
		committed()
	}

	s.changed(domain.ActionDeleted, id)

	return nil
}

// remove deletes a bookmark that is locked, and all that is known of it. What it returns is to be called
// once that is committed, and may be nil.
func (s *Service) remove(ctx context.Context, tx ports.Store, id uuid.UUID) (committed func(), err error) {
	if s.watcher != nil {
		if committed, err = s.watcher.Forget(ctx, tx, domain.SourceBookmark, id); err != nil {
			return nil, fmt.Errorf("forget alerts: %w", err)
		}
	}

	if err := tx.DeleteBookmark(ctx, id); err != nil {
		return nil, fmt.Errorf("delete bookmark: %w", err)
	}

	if err := tx.DeleteTelemetry(ctx, domain.SourceBookmark, id); err != nil {
		return nil, fmt.Errorf("delete probes: %w", err)
	}

	return committed, nil
}

// Reorder puts the bookmarks in another order and into other groups, all of them or none.
func (s *Service) Reorder(ctx context.Context, places []domain.BookmarkPlace) error {
	wanted := make([]uuid.UUID, len(places))
	groups := map[uuid.UUID]string{}

	for i, place := range places {
		wanted[i] = place.ID

		if place.Group != nil {
			group, err := domain.NormalizeGroup(*place.Group)
			if err != nil {
				return err
			}

			groups[place.ID] = group
		}
	}

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockBookmarks(ctx); err != nil {
			return fmt.Errorf("lock bookmarks: %w", err)
		}

		all, err := tx.Bookmarks(ctx)
		if err != nil {
			return fmt.Errorf("list bookmarks: %w", err)
		}

		current := make([]uuid.UUID, len(all))

		for i, bookmark := range all {
			current[i] = bookmark.ID

			if _, moves := groups[bookmark.ID]; !moves {
				groups[bookmark.ID] = bookmark.Group
			}
		}

		order, err := domain.Arrange(current, wanted)
		if err != nil {
			return fmt.Errorf("order bookmarks: %w", err)
		}

		for position, id := range order {
			if err := tx.PlaceBookmark(ctx, id, groups[id], position); err != nil {
				return fmt.Errorf("move bookmark: %w", err)
			}
		}

		return nil
	})
	if err != nil {
		return err
	}

	s.changed(domain.ActionReordered, uuid.Nil)

	return nil
}

// Replace stores the bookmarks of a file in place of those there are, within a transaction.
// One with the ID of a bookmark that is here keeps its probes.
func (s *Service) Replace(ctx context.Context, tx ports.Store, bookmarks []domain.Bookmark) error {
	if len(bookmarks) > domain.MaxBookmarks {
		return domain.Invalid("there can be at most %d bookmarks", domain.MaxBookmarks)
	}

	if err := tx.LockBookmarks(ctx); err != nil {
		return fmt.Errorf("lock bookmarks: %w", err)
	}

	all, err := tx.Bookmarks(ctx)
	if err != nil {
		return fmt.Errorf("list bookmarks: %w", err)
	}

	// What is here and not in the file. The value says whether the file had it.
	here := make(map[uuid.UUID]bool, len(all))
	for _, bookmark := range all {
		here[bookmark.ID] = false
	}

	for position, bookmark := range bookmarks {
		title := bookmark.Title

		if bookmark, err = bookmark.Normalize(); err != nil {
			return domain.InvalidIn(fmt.Sprintf("bookmark %q", title), err)
		}

		bookmark.Position = position

		if err := replace(ctx, tx, here, bookmark); err != nil {
			return err
		}
	}

	return s.removeOthers(ctx, tx, here)
}

// removeOthers deletes the bookmarks that a file did not have.
func (s *Service) removeOthers(ctx context.Context, tx ports.Store, here map[uuid.UUID]bool) error {
	var gone []uuid.UUID

	for id, kept := range here {
		if kept {
			continue
		}

		// All of them before the first is forgotten: a probe that is being stored has its bookmark and
		// waits for the alerts, so whoever has the alerts must not wait for a bookmark.
		if _, err := tx.LockBookmark(ctx, id); err != nil {
			return fmt.Errorf("read bookmark: %w", err)
		}

		gone = append(gone, id)
	}

	for _, id := range gone {
		// What there would be to do afterwards is left out, as Imported tells everyone to look again.
		if _, err := s.remove(ctx, tx, id); err != nil {
			return err
		}
	}

	return nil
}

func replace(ctx context.Context, tx ports.Store, here map[uuid.UUID]bool, bookmark domain.Bookmark) error {
	if bookmark.ID == uuid.Nil {
		bookmark.ID = uuid.New()
	}

	done, known := here[bookmark.ID]
	if done {
		return domain.Invalid("the file has two bookmarks with the ID %s", bookmark.ID)
	}

	here[bookmark.ID] = true

	if !known {
		if _, err := tx.CreateBookmark(ctx, bookmark); err != nil {
			return fmt.Errorf("store bookmark: %w", err)
		}

		return nil
	}

	if _, err := tx.UpdateBookmark(ctx, bookmark); err != nil {
		return fmt.Errorf("store bookmark: %w", err)
	}

	if err := tx.PlaceBookmark(ctx, bookmark.ID, bookmark.Group, bookmark.Position); err != nil {
		return fmt.Errorf("move bookmark: %w", err)
	}

	return nil
}

// Imported says that Replace was committed.
func (s *Service) Imported() { s.changed(domain.ActionImported, uuid.Nil) }

// ProbeNow looks whether a bookmark's service is up and stores the result.
func (s *Service) ProbeNow(ctx context.Context, id uuid.UUID) (domain.Snapshot, error) {
	// Someone who leaves the page does not make the service one that did not answer.
	return s.probe(context.WithoutCancel(ctx), id)
}

func (s *Service) probe(ctx context.Context, id uuid.UUID) (domain.Snapshot, error) {
	bookmark, err := s.store.Bookmark(ctx, id)
	if err != nil {
		return domain.Snapshot{}, fmt.Errorf("read bookmark: %w", err)
	}

	if bookmark.Probe.Type == domain.ProbeNone {
		return domain.Snapshot{}, domain.Invalid("this bookmark has no probe")
	}

	result := s.prober.Probe(ctx, bookmark)

	// The server is stopping, which says nothing about the service.
	if ctx.Err() != nil {
		return domain.Snapshot{}, fmt.Errorf("probe: %w", ctx.Err())
	}

	return s.record(ctx, bookmark, result)
}

// record stores a result, unless the bookmark now leads somewhere else than what was probed, or
// something else is expected there.
func (s *Service) record(ctx context.Context, probed domain.Bookmark, result Result) (domain.Snapshot, error) {
	payload, err := json.Marshal(report{
		StatusCode: result.HTTPStatus, TLSExpiresAt: result.TLSExpiresAt, Reason: result.Reason,
		AssertionsPassed: result.AssertionsPassed, AssertionError: result.AssertionError,
	})
	if err != nil {
		return domain.Snapshot{}, fmt.Errorf("encode probe: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()

	snapshot := domain.Snapshot{
		SourceKind: domain.SourceBookmark,
		SourceID:   probed.ID,
		Status:     result.Status,
		LatencyMS:  result.LatencyMS,
		Payload:    payload,
		RecordedAt: s.now().UTC(),
	}

	var committed func()

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		bookmark, err := tx.LockBookmark(ctx, probed.ID)
		if err != nil {
			return fmt.Errorf("read bookmark: %w", err)
		}

		if bookmark.URL != probed.URL || bookmark.Probe != probed.Probe ||
			!bookmark.ProbeAssertions.Equal(probed.ProbeAssertions) {
			return fmt.Errorf("store probe: %w", domain.ErrChanged)
		}

		seen := domain.Observation{Reason: result.Reason, Bookmark: &bookmark}
		snapshot, err = telemetry.Record(ctx, tx, snapshot, nil, telemetry.Watch(s.watcher, tx, seen, &committed))

		return err
	})
	if err != nil {
		return domain.Snapshot{}, err
	}

	if committed != nil {
		committed()
	}

	event := domain.Event{Kind: domain.EventBookmarkProbe, Snapshot: &snapshot, Reason: result.Reason}

	// The probe is stored and counts, whether or not this can be read. The pages keep what they have.
	if uptime, err := s.uptime(ctx, []uuid.UUID{probed.ID}); err == nil {
		if share, ok := uptime[probed.ID]; ok {
			event.UptimePct = &share
		}
	}

	s.events.Publish(event)

	return snapshot, nil
}

// Targets lists the bookmarks to probe, for the scheduler.
func (s *Service) Targets(ctx context.Context) ([]telemetry.Target, error) {
	bookmarks, err := s.store.Bookmarks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}

	var targets []telemetry.Target

	for _, bookmark := range bookmarks {
		if bookmark.Probe.Type == domain.ProbeNone {
			continue
		}

		// As JSON, which has the value of a pointer in it rather than where that is.
		assertions, err := json.Marshal(bookmark.ProbeAssertions)
		if err != nil {
			return nil, fmt.Errorf("encode assertions: %w", err)
		}

		targets = append(targets, telemetry.Target{
			ID:       bookmark.ID,
			Source:   string(domain.SourceBookmark),
			Interval: time.Duration(bookmark.Probe.IntervalSec) * time.Second,
			// Another title is no reason to probe again.
			Version: fmt.Sprintf("%s %+v %s", bookmark.URL, bookmark.Probe, assertions),
		})
	}

	return targets, nil
}

// Poll probes one bookmark, for the scheduler.
func (s *Service) Poll(ctx context.Context, id uuid.UUID) (domain.Status, error) {
	snapshot, err := s.probe(ctx, id)

	return snapshot.Status, err
}

func (s *Service) changed(action domain.ChangeAction, id uuid.UUID) {
	s.events.Publish(domain.Event{Kind: domain.EventBookmarkChanged, Change: &domain.Change{Action: action, ID: id}})
}

func audit(ctx context.Context, tx ports.AuditStore, entry domain.AuditEntry, bookmark domain.Bookmark) error {
	err := tx.AddAudit(ctx, entry.On(domain.TargetBookmark, bookmark.ID.String()).With(map[string]any{
		"title": bookmark.Title,
		"url":   bookmark.URL,
	}))
	if err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}

	return nil
}
