package telemetry

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// followUps is how long to wait before each of the polls after an action. The first shows that
// something was done. The others catch the outcome: what was started takes a while, and some systems
// themselves look only every 10 seconds.
var followUps = []time.Duration{0, 4 * time.Second, 8 * time.Second}

// errStopping is for a command that the end of the server has cut off.
var errStopping = fmt.Errorf("%w: the server is stopping, so nobody knows whether it was done", domain.ErrConnectorFailed)

// auditDone records what has happened already. If that fails it must not look as if nothing had
// been done, which would invite another try, so the log gets the entry instead.
func (s *Connectors) auditDone(ctx context.Context, entry domain.AuditEntry) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()

	if err := s.store.AddAudit(ctx, entry); err != nil {
		s.log.Error(ctx, "cannot write the audit log", "action", entry.Action, "actor_id", entry.ActorID.String(),
			"ip", entry.IP, "via_cloudflare", entry.ViaCloudflare, "via_tailnet", entry.ViaTailnet, "details", entry.Metadata, logging.Err(err))
	}
}

// background is work that goes on without anyone waiting for it, until the server ends.
type background struct {
	mu     sync.Mutex
	group  sync.WaitGroup
	closed chan struct{}
	done   bool
}

// enter returns a context that ends with the server, and what to call when the work is done. It
// says no when the server is ending already.
func (b *background) enter(ctx context.Context) (running context.Context, leave func(), ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.done {
		return nil, nil, false
	}

	running, cancel := context.WithCancel(ctx)

	b.group.Add(1)

	go func() {
		select {
		case <-b.closed:
			cancel()
		case <-running.Done():
		}
	}()

	return running, func() {
		cancel()
		b.group.Done()
	}, true
}

func (b *background) stop() {
	b.mu.Lock()

	if !b.done {
		b.done = true
		close(b.closed)
	}

	b.mu.Unlock()
	b.group.Wait()
}

// Close cuts off the actions and the polls that follow them, and waits until the audit log has
// what became of them. They need the database.
func (s *Connectors) Close() { s.background.stop() }

// follow polls a connector in the background, now and again a little later, so that the pages
// that are open see what an action did.
func (s *Connectors) follow(ctx context.Context, id uuid.UUID) {
	ctx, leave, ok := s.background.enter(context.WithoutCancel(ctx))
	if !ok {
		return
	}

	go func() {
		defer leave()

		for _, wait := range followUps {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}

			_, _, err := s.poll(ctx, id)

			switch {
			case err == nil, ctx.Err() != nil:
			case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrChanged):
				return
			default:
				s.log.Error(ctx, "poll after an action failed", "connector_id", id.String(), logging.Err(err))
			}
		}
	}()
}
