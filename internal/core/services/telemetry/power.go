package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// followUps is how long to wait before each of the polls after a power action. The first shows
// that something was done. The others catch the outcome: a task takes a while, and Proxmox
// itself looks at its guests only every 10 seconds.
var followUps = []time.Duration{0, 4 * time.Second, 8 * time.Second}

// errStopping is for a command that the end of the server has cut off.
var errStopping = fmt.Errorf("%w: the server is stopping, so nobody knows whether it was done", domain.ErrConnectorFailed)

// Power carries out a command on a guest of a connector and returns the ID of the task that
// does it. Whatever comes of a command that makes sense, refusals included, goes into the audit
// log.
func (s *Connectors) Power(
	ctx context.Context, client domain.Client, actor, id uuid.UUID, command domain.PowerCommand,
) (string, error) {
	if err := command.Validate(); err != nil {
		return "", err
	}

	// Someone who leaves the page takes nothing back, and what was done has to be recorded. The
	// server waits for that too before it ends.
	ctx = context.WithoutCancel(ctx)

	running, leave, ok := s.background.enter(ctx)
	if !ok {
		return "", errStopping
	}
	defer leave()

	attempt := attempt{command: command}
	err := s.power(running, id, &attempt)

	s.auditPower(ctx, domain.AuditFrom(client, &actor, domain.AuditProxmoxPower+string(command.Action)).
		On(domain.TargetConnector, id.String()).
		With(attempt.details(id, err)))

	if err != nil {
		return "", err
	}

	return attempt.upid, nil
}

// attempt is what is known of a command so far.
type attempt struct {
	command   domain.PowerCommand
	connector string
	guest     string
	// sent says whether the command went out.
	sent bool
	upid string
}

func (s *Connectors) power(ctx context.Context, id uuid.UUID, attempt *attempt) error {
	connector, snapshot, err := s.Get(ctx, id)
	if err != nil {
		return err
	}

	attempt.connector = connector.Name
	driver, _ := s.registry.Driver(connector.Kind)

	controller, ok := driver.(ports.ProxmoxPowerController)
	if !ok {
		return domain.Invalid("there is nothing to start or stop on this connector")
	}

	if attempt.guest, err = mayPower(controller, connector, snapshot, attempt.command); err != nil {
		return err
	}

	attempt.sent = true
	attempt.upid, err = call(ctx, s, connector, func(
		ctx context.Context, _ ports.ConnectorDriver, cfg, secret json.RawMessage,
	) (string, error) {
		return controller.Power(ctx, cfg, secret, attempt.command)
	})

	if err != nil && ctx.Err() != nil {
		return errStopping
	}

	// Also after a failure: without an answer in time, it may have been done all the same.
	s.follow(ctx, id)

	return err
}

// mayPower returns the name of the guest, or why the command must not be carried out.
func mayPower(
	controller ports.ProxmoxPowerController, connector domain.Connector, snapshot *domain.Snapshot,
	command domain.PowerCommand,
) (guest string, err error) {
	// What was read before a change may be about another system, whose guests have the same
	// numbers and other names.
	current := snapshot != nil && !snapshot.RecordedAt.Before(connector.UpdatedAt)
	known := false

	if current {
		guest, known = controller.GuestName(snapshot.Payload, command)
	}

	switch {
	case !connector.Enabled:
		return guest, domain.ErrConnectorOff
	case !controller.PowerAllowed(connector.Config):
		return guest, domain.ErrPowerOff
	case !current:
		return guest, domain.ErrNotRead
	case !known:
		return guest, domain.Invalid("there was no such guest when this connector was last read")
	default:
		return guest, command.Confirmed(guest)
	}
}

func (a *attempt) details(id uuid.UUID, err error) map[string]any {
	details := map[string]any{
		"connector_id":   id.String(),
		"connector_name": a.connector,
		"node":           a.command.Node,
		"kind":           string(a.command.Kind),
		"vmid":           a.command.VMID,
		"guest":          a.guest,
		"result":         "accepted",
	}

	switch {
	case err == nil:
		details["upid"] = a.upid
	case a.sent:
		details["result"], details["reason"] = "failed", reasonOf(err)
	default:
		details["result"], details["reason"] = "refused", domain.CleanReason(err.Error())
	}

	return details
}

// auditPower records what has happened already. If that fails it must not look as if nothing had
// been done, which would invite another try, so the log gets the entry instead.
func (s *Connectors) auditPower(ctx context.Context, entry domain.AuditEntry) {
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

// Close cuts off power actions and the polls that follow them, and waits until the audit log has
// what became of them. They need the database.
func (s *Connectors) Close() { s.background.stop() }

// follow polls a connector in the background, now and again a little later, so that the pages
// that are open see what a power action did.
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
				s.log.Error(ctx, "poll after a power action failed", "connector_id", id.String(), logging.Err(err))
			}
		}
	}()
}
